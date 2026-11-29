package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/script"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// Notice is an upload that just turned red, for the tray.
type Notice struct {
	ID, Name string
	Reason   Reason
	Sentence string
}

// redNotice is a Notice with what its script needs, taken under checkMu.
type redNotice struct {
	Notice
	env script.Env
}

// SetOnRed sets the hook that hears of uploads turning red: once per event
// with every upload that turned red in it. It is never called under a lock.
func (d *Service) SetOnRed(f func([]Notice)) {
	d.mu.Lock()
	d.onRed = f
	d.mu.Unlock()
}

// noticeLang is the language of script, log and tray: the pages' setting,
// otherwise the service's own.
func noticeLang(cfg config.Config) string {
	if cfg.Web.Language != "" {
		return cfg.Web.Language
	}
	return i18n.Lang()
}

// settle compares a job's colour before and after a finding and reports a
// turn to red; it is called under checkMu, after the save.
//
// A turn is red now and either not red before or not yet notified: a setting
// that made the job red without a check sent nothing, so its next finding
// does (docs/pumpwerk-aftercare-design.md §4). Grey sends nothing and keeps
// the flag; leaving red for good arms the next notice. RedNotified is set
// only once the notice went out (markNotified), so a quit in between costs a
// second notice, never the only one (§9); NoticePending keeps the due notice
// across that quit for the first round after the restart (leftoverRed).
// A job whose notice still waits is not collected twice.
func (d *Service) settle(before Colour, a *state.Job, cfg config.Config) *Notice {
	after, r := ColourOf(a, cfg, d.clock())
	switch {
	case after == Red && (before != Red || !a.RedNotified) && !d.unannounced[a.ID]:
		if !a.NoticePending {
			a.NoticePending = true
			if err := d.save(a); err != nil {
				d.log.Error("aftercare: red notice not writable", "id", a.ID, "error", err)
			}
		}
		return d.redNotice(a, r, cfg)
	case after != Red && after != Grey && (a.RedNotified || a.NoticePending):
		a.RedNotified, a.NoticePending = false, false
		if err := d.save(a); err != nil {
			d.log.Error("aftercare: red notice not writable", "id", a.ID, "error", err)
		}
	}
	return nil
}

func (d *Service) redNotice(a *state.Job, r Reason, cfg config.Config) *Notice {
	n := &Notice{ID: a.ID, Name: filepath.Base(a.Source), Reason: r,
		Sentence: ReasonText(noticeLang(cfg), r)}
	d.log.Warn("aftercare_red", "id", n.ID, "name", n.Name, "kind", r.Kind, "reason", n.Sentence)
	return n
}

// settleLocked runs settle and keeps a notice for announce. Under checkMu.
func (d *Service) settleLocked(before Colour, a *state.Job) {
	n := d.settle(before, a, d.Config())
	if n == nil {
		return
	}
	d.collectLocked(a, n)
}

// collectLocked keeps n for announce. Under checkMu.
func (d *Service) collectLocked(a *state.Job, n *Notice) {
	env := d.env(a, "red")
	env.Reason = n.Sentence
	d.pendingRed = append(d.pendingRed, redNotice{*n, env})
	if d.unannounced == nil {
		d.unannounced = map[string]bool{}
	}
	d.unannounced[a.ID] = true
}

// takeRed hands over the notices settled so far. Under checkMu.
func (d *Service) takeRed() []redNotice {
	ns := d.pendingRed
	d.pendingRed = nil
	return ns
}

// announce runs Script.Notice once per upload, tells the hook about all of
// them and then marks them notified. Outside every lock: the script may take
// its whole timeout, and the hook reaches the tray. Like the post-script, the
// script gets a context of its own, and its failure only goes into the log.
func (d *Service) announce(ns []redNotice) {
	if len(ns) == 0 {
		return
	}
	cfg := d.Config()
	out := make([]Notice, 0, len(ns))
	for _, n := range ns {
		if err := script.Run(context.Background(), cfg.Script.Notice, n.env,
			time.Duration(cfg.Script.Timeout)*time.Second, d.log, cfg.SecretEnv()...); err != nil {
			d.log.Error("notice script", "id", n.ID, "error", err)
		}
		out = append(out, n.Notice)
	}
	d.mu.Lock()
	f := d.onRed
	d.mu.Unlock()
	if f != nil {
		f(out)
	}
	d.markNotified(ns)
}

// markNotified stores RedNotified for the announced jobs that are still red,
// read afresh under checkMu: a check or an acknowledgement may have changed
// them while the notice went out. Either way their notice is no longer
// pending.
func (d *Service) markNotified(ns []redNotice) {
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	cfg, now := d.Config(), d.clock()
	for _, n := range ns {
		delete(d.unannounced, n.ID)
		a, err := d.store.Read(n.ID)
		if err != nil {
			d.log.Error("aftercare: job not readable", "id", n.ID, "error", err)
			continue
		}
		c, _ := ColourOf(a, cfg, now)
		mark := c == Red && !a.RedNotified
		if !mark && !a.NoticePending {
			continue
		}
		a.RedNotified = a.RedNotified || mark
		a.NoticePending = false
		if err := d.save(a); err != nil {
			d.log.Error("aftercare: red notice not writable", "id", a.ID, "error", err)
		}
	}
}

// leftoverRed collects the notices a quit cut short, the jobs with
// NoticePending set, for the first round after the restart to announce;
// a job no longer red just loses the flag. Only a finding sets it, so a red
// from a setting stays quiet here too (docs/pumpwerk-aftercare-design.md §4, §9).
func (d *Service) leftoverRed() []redNotice {
	all, err := d.store.All()
	if err != nil {
		d.log.Error("aftercare: jobs not readable", "error", err)
		return nil
	}
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	cfg, now := d.Config(), d.clock()
	for _, listed := range all {
		if !listed.NoticePending || d.unannounced[listed.ID] {
			continue
		}
		a, err := d.store.Read(listed.ID)
		if err != nil {
			d.log.Error("aftercare: job not readable", "id", listed.ID, "error", err)
			continue
		}
		if !a.NoticePending {
			continue
		}
		if c, r := ColourOf(a, cfg, now); c == Red {
			d.collectLocked(a, d.redNotice(a, r, cfg))
			continue
		}
		a.NoticePending = false
		if err := d.save(a); err != nil {
			d.log.Error("aftercare: red notice not writable", "id", a.ID, "error", err)
		}
	}
	return d.takeRed()
}

// noticeEvery is how long a round holds its notices at most: a round over a
// thousand uploads takes hours, and its first red must not wait for its end
// (docs/pumpwerk-aftercare-design.md §9).
const noticeEvery = 15 * time.Minute

// noticeBatch collects a round's notices for one tray call at the end, and
// one more every noticeEvery while the round runs.
type noticeBatch struct {
	d     *Service
	ns    []redNotice
	since time.Time
}

func (d *Service) newBatch() *noticeBatch { return &noticeBatch{d: d, since: d.clock()} }

func (b *noticeBatch) add(ns []redNotice) {
	b.ns = append(b.ns, ns...)
	if len(b.ns) > 0 && b.d.clock().Sub(b.since) >= noticeEvery {
		b.flush()
	}
}

func (b *noticeBatch) flush() {
	b.d.announce(b.ns)
	b.ns, b.since = nil, b.d.clock()
}

// noticesPath marks a state directory whose red uploads were notified under
// this version's rules.
func (d *Service) noticesPath() string { return filepath.Join(d.store.Dir(), "notices") }

// markOldReds counts the uploads already red at the first start of this
// version as notified, so an upgrade sends nothing
// (docs/pumpwerk-aftercare-design.md §4). The marker goes last: a crash in
// between marks again, which sends nothing either.
func (d *Service) markOldReds(all []*state.Job) error {
	_, err := os.Stat(d.noticesPath())
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg, now := d.Config(), d.clock()
	for _, a := range all {
		if c, _ := ColourOf(a, cfg, now); c != Red || a.RedNotified {
			continue
		}
		a.RedNotified = true
		if err := d.save(a); err != nil {
			return err
		}
	}
	return os.WriteFile(d.noticesPath(), []byte("red uploads up to here count as notified\n"), 0o600)
}

// ReasonText is the sentence for r in lang, one per Kind; "" for a kind it
// does not know.
func ReasonText(lang string, r Reason) string {
	switch r.Kind {
	case "unchecked":
		return i18n.TIn(lang, "Not checked yet.")
	case "repost_due":
		return i18n.TIn(lang, "A repost is due and runs as soon as nothing else is posting.")
	case "lost":
		if r.N == 1 {
			return i18n.TfIn(lang, "One segment missing at %s; the source is gone and PAR2 can no longer repair it.", r.Host)
		}
		return i18n.TfIn(lang, "%d segments missing at %s; the source is gone and PAR2 can no longer repair them.", r.N, r.Host)
	case "repost_failed":
		return i18n.TfIn(lang, "The repost failed: %s", r.Err)
	case "repairing":
		return i18n.TfIn(lang, "Missing at %s — segments: %d, PAR2 parts: %d. pmpwrk reposts them from the source.", r.Host, r.N, r.M)
	case "repost_off":
		return i18n.TfIn(lang, "Missing at %s — segments: %d, PAR2 parts: %d. The source is there, but automatic repost is off.", r.Host, r.N, r.M)
	case "cap":
		return i18n.TfIn(lang, "Something is still missing, and the cap is reached: %d of %d reposts made.", r.N, r.M)
	case "rescuing":
		if r.N == 1 {
			return i18n.TfIn(lang, "One segment missing at %s; the source is gone, pmpwrk rescues it from PAR2.", r.Host)
		}
		return i18n.TfIn(lang, "%d segments missing at %s; the source is gone, pmpwrk rescues them from PAR2.", r.N, r.Host)
	case "rescue":
		if r.N == 1 {
			return i18n.TfIn(lang, "One segment missing at %s; the source is gone, PAR2 can still repair it.", r.Host)
		}
		return i18n.TfIn(lang, "%d segments missing at %s; the source is gone, PAR2 can still repair them.", r.N, r.Host)
	case "par2_only":
		if r.N == 1 {
			return i18n.TIn(lang, "One PAR2 part missing; the film itself is complete, but its repair cushion is thinner and cannot be restored without the source.")
		}
		return i18n.TfIn(lang, "%d PAR2 parts missing; the film itself is complete, but its repair cushion is thinner and cannot be restored without the source.", r.N)
	case "second_problem":
		if r.N == 1 {
			return i18n.TfIn(lang, "One article missing at the second provider %s.", r.Host)
		}
		return i18n.TfIn(lang, "%d articles missing at the second provider %s.", r.N, r.Host)
	case "second_unchecked":
		if r.Err != "" {
			return i18n.TfIn(lang, "The second provider %s could not be reached to confirm the upload: %s", r.Host, r.Err)
		}
		return i18n.TfIn(lang, "The second provider %s could not be reached to confirm the upload.", r.Host)
	case "confirming":
		return i18n.TfIn(lang, "Waiting for the second provider %s to confirm the upload.", r.Host)
	case "complete":
		return i18n.TIn(lang, "Complete.")
	}
	return ""
}

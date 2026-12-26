package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/rescue"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// Reader establishes a read connection at the server it is handed.
// Separate from the Poster, because some providers split the roles: the
// reading host answers POST with 440.
type Reader func(config.ServerConfig) (*nntp.Conn, error)

// Aftercare checks at intervals whether completed uploads are still
// complete in Usenet.
//
// Without this, a loss only surfaces once someone fetches the file — and by
// then the retention may already have run out and nothing can be saved.
//
// Switch and read connection are looked at every round, so turning it on
// takes effect without a restart (docs/pumpwerk-ui-design.md §3).
func (d *Service) Aftercare(ctx context.Context) {
	if d.Config().Aftercare.IntervalHours <= 0 {
		d.log.Info("aftercare is turned off for now")
	}
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		d.aftercareRound(ctx)
	}
}

// aftercareRound checks every due job, oldest check first, and announces
// the uploads that turned red in it together, a long round every 15 minutes
// (docs/pumpwerk-aftercare-design.md §4, §5, §9). It stops once an upload runs — the connection count is computed for
// one operation — and the next tick picks up the rest.
func (d *Service) aftercareRound(ctx context.Context) {
	red := d.newBatch()
	defer red.flush()
	// Ahead of every return below: a notice a quit cut short needs no
	// connection, and the tray's hook is set by the first tick, unlike at
	// Resume.
	red.add(d.leftoverRed())
	cfg := d.Config()
	if d.readConn(cfg) == nil {
		return
	}
	// With the aftercare off a round only takes a button's deferred repost:
	// the page said it would follow the pause (docs/pumpwerk-aftercare-design.md §3, §9).
	off := cfg.Aftercare.IntervalHours <= 0
	interval := time.Duration(cfg.Aftercare.IntervalHours) * time.Hour
	if d.Status().Current != nil {
		return
	}
	all, err := d.store.All()
	if err != nil {
		d.log.Error("aftercare: jobs not readable", "error", err)
		return
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].LastCheck.Before(all[j].LastCheck) })
	for _, a := range all {
		if ctx.Err() != nil || d.Status().Current != nil {
			return
		}
		if a.Status != state.Done || a.Token == "" {
			continue
		}
		if off && (!a.RepostDue || a.RepostBy == "") {
			continue
		}
		if !d.dueForAftercare(a, time.Now(), interval, cfg) {
			continue
		}
		if d.beforeCheckLock != nil {
			d.beforeCheckLock()
		}
		red.add(d.checkUnder(ctx, a.ID, checkOpts{}))
	}
}

// checkLocked runs CheckJob under checkMu on the job as it is on disk now:
// a confirmation may have saved it since the round listed the jobs
// (docs/pumpwerk-second-provider-design.md §10). A turn to red is announced
// after the lock is let go.
func (d *Service) checkLocked(ctx context.Context, id string) {
	d.announce(d.checkUnder(ctx, id, checkOpts{}))
}

func (d *Service) checkUnder(ctx context.Context, id string, o checkOpts) []redNotice {
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	a, err := d.store.Read(id)
	if err != nil {
		d.log.Error("aftercare: job not readable", "id", id, "error", err)
		return nil
	}
	if a.Status != state.Done || a.Token == "" {
		return nil
	}
	if err := d.checkJob(ctx, a, o); err != nil {
		d.log.Error("aftercare failed", "id", a.ID, "error", err)
	}
	return d.takeRed()
}

// checkOpts are a button's rules for a check (docs/pumpwerk-aftercare-design.md
// §3); the zero value is the aftercare's.
type checkOpts struct {
	// manual reposts with AutoRepost off and without the 24 hours' wait; the
	// cap stays.
	manual bool
	// rescue repairs from PAR2 with AutoRescue off, and only from PAR2.
	rescue bool
	// confirm checks a second provider whose confirmation still waits, as an
	// attempt with its grace.
	confirm bool
	// widen lets the first provider's check fetch every body once its sample
	// misses one, even with AutoRepost off: someone asked for this check.
	widen bool
}

// by is who a deferred repost under o belongs to (state.Job.RepostBy).
func (o checkOpts) by() string {
	switch {
	case o.rescue:
		return state.RepostByRescue
	case o.manual:
		return state.RepostByHand
	}
	return ""
}

// dueForAftercare: a deferred repost comes up in the next round once the
// pause is over; a repost is checked again once its 24 hours are over
// (docs/pumpwerk-aftercare-design.md §1, waiting for the 24 hours);
// everything else waits for its interval.
func (d *Service) dueForAftercare(a *state.Job, now time.Time, interval time.Duration, cfg config.Config) bool {
	if a.RepostDue {
		p, _ := d.Paused()
		return !p
	}
	if after := a.LastRepost.Add(24 * time.Hour); !a.LastRepost.IsZero() &&
		(a.SegmentsMissing > 0 || a.PAR2Missing > 0) && a.Repairable == "source" &&
		cfg.Aftercare.AutoRepost &&
		(cfg.Aftercare.MaxReposts <= 0 || a.Reposts < cfg.Aftercare.MaxReposts) &&
		!after.After(now) && a.LastCheck.Before(after) {
		return true
	}
	return now.Sub(a.LastCheck) >= interval
}

// CheckJob takes stock and, if allowed, reposts what's missing; with the
// second check on, it then checks the second provider as well
// (docs/pumpwerk-second-provider-design.md §3). Callers hold d.checkMu, as
// checkLocked does, and pass the job as read under it: a confirmation saving
// meanwhile would otherwise be overwritten (§10).
//
// A turn to red is kept in d.pendingRed, not announced: the caller takes it
// with takeRed before letting go of checkMu and announces it afterwards, as
// checkUnder and checkLocked do. A caller that skips this leaves the notice
// to be announced with some later, unrelated event.
func (d *Service) CheckJob(ctx context.Context, a *state.Job) error {
	return d.checkJob(ctx, a, checkOpts{})
}

// checkJob is CheckJob by o's rules. A button's repost deferred earlier keeps
// its rules for a check that brings none of its own.
func (d *Service) checkJob(ctx context.Context, a *state.Job, o checkOpts) error {
	if !o.manual && a.RepostDue {
		switch a.RepostBy {
		case state.RepostByRescue:
			o.manual, o.rescue = true, true
		case state.RepostByHand:
			o.manual = true
		}
	}
	if a.Token == "" {
		return errors.New(i18n.Tf("job %s has no token", a.ID))
	}
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("token"), err)
	}
	cfg := d.Config()
	before, _ := ColourOf(a, cfg, d.clock())
	checked, reposts := a.LastCheck, a.Reposts
	err = d.checkFirst(ctx, a, tok, cfg, o)
	if err == nil {
		err = d.checkSecond(ctx, a, tok, cfg, o, a.Reposts > reposts)
	}
	// Only a finding can turn a job red; a check that did not go through
	// is none (docs/pumpwerk-aftercare-design.md §4).
	if !a.LastCheck.Equal(checked) {
		d.settleLocked(before, a)
	}
	return err
}

// checkFirst checks the first provider and decides the repost: only the
// first provider's finding counts for that (§3).
func (d *Service) checkFirst(ctx context.Context, a *state.Job, tok token.Token, cfg config.Config, o checkOpts) error {
	// Without a repost to follow, widening a missed sample only downloads a
	// known loss's whole upload again every round.
	narrow := !o.widen && !o.manual && !cfg.Aftercare.AutoRepost
	rep, err := d.check(ctx, health.Options{
		Token: tok, Workers: cfg.Server.Connections,
		Dial: d.readConn(cfg), Sample: d.bodySample, NoEscalate: narrow,
	})
	// `err` MUST be checked before any access to `rep`: on abort or error,
	// Check returns a zero report, and `Report{}.Complete()` then reports
	// `true` — "everything's there". An aborted check would otherwise
	// swallow a real loss. The cleaner fix would be a `Checked bool` field
	// or `Complete() (bool, error)`; that belongs in this plan, not in a
	// review fix, and is deliberately not done here yet.
	if err != nil {
		return err
	}

	// A sample that may not widen hits a random part of a known loss, or
	// misses a lost body altogether: taken as the finding, it would change
	// the fingerprint every round and void an acknowledgement. It only adds
	// what the job does not know yet; a widened check or a repost clears.
	known := false
	if narrow && a.FindingsKnown {
		rep, err = rep.With(tok, a.LostSegments.Indexes(), a.LostPAR2.Indexes())
		if err != nil {
			return err
		}
		known = len(rep.SegmentsLost) == a.LostSegments.Count() && len(rep.PAR2Lost) == a.LostPAR2.Count()
	}

	a.LastCheck = time.Now().UTC()
	// Repairable too stays as it was: it is part of the fingerprint.
	if !known {
		a.SegmentsMissing = len(rep.SegmentsLost)
		a.PAR2Missing = len(rep.PAR2Lost)
		a.Repairable = d.repairState(a, rep)
		a.LostSegments, a.LostPAR2 = state.RangesOf(rep.SegmentsLost), state.RangesOf(rep.PAR2Lost)
		a.CushionLost, a.CushionLeft = rep.LostBlocks, rep.RecoveryBlocks-rep.LostRecoveryBlocks
		a.FindingsKnown = true
	}
	// A thin directory segment with no generation left for a copy is
	// nothing the round can do; it is only reported.
	plan := rep.Repost()
	copies := len(plan.Copies) > 0
	a.DirThin = len(rep.DirThin)
	if len(plan.CopiesStuck) > 0 {
		d.log.Warn("aftercare: directory segments with no generation left for a copy", "id", a.ID,
			"segments", len(plan.CopiesStuck), "generation", source.MaxGen)
	}
	whole := rep.Complete() && !copies
	if whole {
		// Nothing left that a failed repost would have had to post.
		a.RepostDue, a.RepostBy, a.RepostError = false, "", ""
	}
	if err := d.save(a); err != nil {
		return err
	}
	if rep.Incomplete {
		d.log.Info("aftercare: sample found missing bodies; not widened", "id", a.ID)
	}

	if whole {
		d.log.Info("aftercare: complete", "id", a.ID)
		return nil
	}
	if !rep.Complete() {
		d.log.Warn("aftercare: something is missing", "id", a.ID,
			"segments", a.SegmentsMissing, "par2", a.PAR2Missing,
			"repairable", a.Repairable)
	}
	if copies {
		d.log.Warn("aftercare: directory segments down to one copy", "id", a.ID,
			"segments", len(plan.Copies))
	}

	if !cfg.Aftercare.AutoRepost && !o.manual {
		return d.clearRepostDue(a)
	}
	held, err := d.mayRepostFor(a, cfg, o, copies)
	if err != nil {
		if o.manual {
			d.log.Warn("no repost by hand", "id", a.ID, "reason", err)
		} else {
			d.log.Warn("no automatic repost", "id", a.ID, "reason", err)
		}
		return d.clearRepostDue(a)
	}
	if held != nil {
		d.log.Warn("lost articles stay; only directory copies go out", "id", a.ID, "reason", held)
	}
	// The round looked before the check, which can take long: a Continue or
	// an Enqueue meanwhile may have started a job (docs/daemon-analysis.md §8).
	if why := d.claimRepost(a, rep, held == nil); why != "" {
		a.RepostDue, a.RepostBy = true, o.by()
		d.log.Info("repost deferred while "+why, "id", a.ID, "by", a.RepostBy)
		return d.save(a)
	}
	defer d.releaseRepost()
	if err := d.clearRepostDue(a); err != nil {
		return err
	}
	err = d.repost(ctx, a, tok, rep, cfg, held == nil)
	// A shutdown mid-repost is no failure of the repost.
	if err != nil && ctx.Err() == nil {
		a.RepostError = redactServer(err.Error(), cfg.Server)
		if serr := d.save(a); serr != nil {
			d.log.Error("aftercare: repost error not writable", "id", a.ID, "error", serr)
		}
	}
	return err
}

// checkSecond records the second provider's finding beside the first's. A
// waiting job is the confirmation's, and a repost has just put the job back to
// waiting; a check that does not go through changes nothing (§3).
func (d *Service) checkSecond(ctx context.Context, a *state.Job, tok token.Token,
	cfg config.Config, o checkOpts, reposted bool) error {

	dial := d.secondConn(cfg)
	if !cfg.Second.On() || dial == nil || reposted {
		return nil
	}
	if a.SecondState == state.SecondWaiting {
		if !o.confirm {
			return nil
		}
		if recorded, _ := d.secondAttempt(ctx, a, tok, cfg, dial, d.clock()); !recorded {
			return nil
		}
		if err := d.save(a); err != nil {
			return err
		}
		d.logSecond(a)
		return nil
	}
	host := cfg.Second.Host
	began := time.Now()
	rep, err := d.checkSecondProvider(ctx, a, tok, cfg, dial)
	if ctx.Err() != nil {
		return nil // shut down mid-check: no finding
	}
	if err != nil {
		d.log.Warn("second_unreachable", "id", a.ID, "host", host,
			"error", redact(err.Error(), cfg.Second))
		return nil
	}
	missing := len(rep.SegmentsLost) + len(rep.PAR2Lost)
	d.log.Info("second_check", "id", a.ID, "host", host, "missing", missing,
		"duration", time.Since(began))
	was := a.SecondState
	secondAftercare(a, d.clock(), host, missing)
	secondLost(a, rep)
	if err := d.save(a); err != nil {
		return err
	}
	if a.SecondState != was {
		switch a.SecondState {
		case state.SecondOK:
			d.log.Info("second_confirmed", "id", a.ID, "host", host)
		case state.SecondProblem:
			d.log.Warn("second_problem", "id", a.ID, "host", host, "missing", a.SecondMissing)
		}
	}
	return nil
}

// checkSecondProvider checks the second provider without widening a missed
// sample: its finding never triggers a repost, so a full download would buy
// nothing (docs/pumpwerk-second-provider-design.md §3).
func (d *Service) checkSecondProvider(ctx context.Context, a *state.Job, tok token.Token,
	cfg config.Config, dial func() (*nntp.Conn, error)) (health.Report, error) {

	rep, err := d.check(ctx, health.Options{
		Token: tok, Workers: cfg.Second.Connections, Dial: dial, Sample: d.bodySample,
		NoEscalate: true,
	})
	if err != nil {
		return rep, err
	}
	if rep.Incomplete {
		d.log.Info("second_check: sample found missing bodies; not widened",
			"id", a.ID, "host", cfg.Second.Host)
	}
	return d.knownSecond(a, tok, rep)
}

// knownSecond merges a second-provider finding into the loss the job
// already knows there, as checkFirst does for a sample that may not widen:
// the second provider never widens, so a sample alone would make
// SecondMissing, and with it the fingerprint, change every round. A
// confirmation is left alone: while the job waits, articles still arrive
// and an earlier miss must be able to clear.
func (d *Service) knownSecond(a *state.Job, tok token.Token, rep health.Report) (health.Report, error) {
	if !a.SecondFindingsKnown || a.SecondState == state.SecondWaiting {
		return rep, nil
	}
	return rep.With(tok, a.SecondLostSegments.Indexes(), a.SecondLostPAR2.Indexes())
}

// claimRepost marks the repost as running under the lock next takes, so a
// repost and an upload never post side by side; it says why not otherwise.
func (d *Service) claimRepost(a *state.Job, rep health.Report, lostToo bool) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.paused:
		return "paused"
	case d.current != nil:
		return "an upload runs"
	case d.reposting != nil:
		return "another repost runs"
	}
	total := len(rep.Repost().Copies)
	if lostToo {
		total += len(rep.SegmentsLost)
		if a.Repairable == "source" { // a rescue posts no PAR2
			total += len(rep.PAR2Lost)
		}
	}
	d.reposting = &Repost{ID: a.ID, Name: filepath.Base(a.Source), Total: total}
	d.notifyLocked()
	return ""
}

// releaseRepost lets the queue go on: next refused while the repost ran.
func (d *Service) releaseRepost() {
	d.mu.Lock()
	d.reposting = nil
	d.notifyLocked()
	d.mu.Unlock()
	d.wakeUp()
}

func (d *Service) clearRepostDue(a *state.Job) error {
	if !a.RepostDue {
		return nil
	}
	a.RepostDue, a.RepostBy = false, ""
	return d.save(a)
}

func (d *Service) repostPosted() {
	d.mu.Lock()
	if d.reposting != nil {
		d.reposting.Posted++
	}
	d.mu.Unlock()
}

// repairState says what the upload still hangs on in an emergency.
//
// The source only counts if it's unchanged: from source and token, the ZIP
// stream is byte-identically reproducible (Spec §6), from a changed file it
// isn't — and posting a segment with different content under a new
// generation is expressly forbidden. A version 2 source counts when a fresh
// scan makes the stream the token names (Spec §13.5).
//
// Whether PAR2 still carries is health.Report's question, not one to answer a
// second time here: a lost segment is not one lost block, and a PAR2 article
// is not one recovery block. Counting articles against articles would give an
// answer in the wrong unit — and it's the answer someone relies on when their
// source is gone.
func (d *Service) repairState(a *state.Job, rep health.Report) string {
	if d.unchanged(a) {
		return "source"
	}
	if a.NPar2 == 0 {
		return "none" // no recovery data was ever posted
	}
	if rep.Repairable() {
		return "par2"
	}
	return "none"
}

func (d *Service) unchanged(a *state.Job) bool {
	if a.Version() != 2 {
		st, err := os.Stat(a.Source)
		return err == nil && st.Size() == a.Size
	}
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		return false
	}
	_, tree, err := d.sourceOf(a)
	return err == nil && sameSource(a, tok, tree) == nil
}

// mayRepost checks the guardrails. Posted articles are not retrievable, so
// one too many "no"s here beats one too few.
func (d *Service) mayRepost(a *state.Job, cfg config.Config) error {
	return d.mayRepostAs(a, cfg, checkOpts{})
}

// mayRepostAs is mayRepost by o's rules: a button is a person's decision and
// skips the switches and the 24 hours, never the cap; each button repairs
// only its own way (docs/pumpwerk-aftercare-design.md §3).
func (d *Service) mayRepostAs(a *state.Job, cfg config.Config, o checkOpts) error {
	_, err := d.mayRepostFor(a, cfg, o, false)
	return err
}

// mayRepostFor is mayRepostAs for a finding that may also hold thin
// directory segments. A copy of one needs neither the source nor PAR2 (Spec
// §13.7), so the rule on lost articles does not hold the copies back: held
// is why the lost articles stay where the copies go out alone.
func (d *Service) mayRepostFor(a *state.Job, cfg config.Config, o checkOpts, copies bool) (held, err error) {
	lost := a.SegmentsMissing > 0 || a.PAR2Missing > 0
	if !lost && !copies {
		return nil, errors.New(i18n.T("nothing is missing"))
	}
	if lost {
		held = mayRepairLost(a, cfg, o)
		if held != nil && !copies {
			return nil, held
		}
	}
	max := cfg.Aftercare.MaxReposts
	if max > 0 && a.Reposts >= max {
		return nil, &CapError{Reposts: a.Reposts, Max: max}
	}
	// Not again until tomorrow after a fresh repost: something just posted
	// may not have reached every peer yet and would otherwise look like a
	// new loss.
	if !o.manual && time.Since(a.LastRepost) < 24*time.Hour && !a.LastRepost.IsZero() {
		return nil, errors.New(i18n.T("the last repost was less than 24 hours ago"))
	}
	return held, nil
}

// mayRepairLost is the guardrail on how lost articles come back.
func mayRepairLost(a *state.Job, cfg config.Config, o checkOpts) error {
	if a.Repairable != "source" {
		// Without the source the PAR2 set has to carry it, and that is only
		// allowed when the operator asked for it: a rescue fetches
		// practically the whole upload back out of Usenet.
		if a.Repairable != "par2" {
			return errors.New(i18n.Tf("the source %s is gone or has changed", a.Source))
		}
		if o.manual && !o.rescue {
			return ErrNoSource
		}
		if !o.rescue && !cfg.Aftercare.AutoRescue {
			return errors.New(i18n.T("the source is gone and Aftercare.AutoRescue is off"))
		}
	} else if o.rescue {
		return ErrSourceThere
	}
	return nil
}

// repost replaces what rep found lost, unless lostToo is false, and then
// copies the directory segments it found down to one copy, in the same round;
// either counts as one repost.
func (d *Service) repost(ctx context.Context, a *state.Job, tok token.Token,
	rep health.Report, cfg config.Config, lostToo bool) error {

	plan := rep.Repost()
	var lostErr error
	counted := false
	if !rep.Complete() && lostToo {
		counted, lostErr = d.repostLost(ctx, a, tok, rep, plan, cfg)
		// Articles stuck in the last generation must not cost the directory
		// its last copy: without it the whole upload is unreadable.
		var stuck stuckError
		if lostErr != nil && !errors.As(lostErr, &stuck) {
			return lostErr
		}
	}
	if len(plan.Copies) == 0 {
		return lostErr
	}
	if err := d.copyThin(ctx, a, tok, plan, cfg, !counted); err != nil {
		return errors.Join(lostErr, err)
	}
	return lostErr
}

// stuckError is a repost with nothing to post: every lost article is in the
// last generation already.
type stuckError struct{ msg string }

func (e stuckError) Error() string { return e.msg }

// repostLost reposts the lost articles and reports whether that counted as
// the round's repost.
func (d *Service) repostLost(ctx context.Context, a *state.Job, tok token.Token,
	rep health.Report, plan health.RepostPlan, cfg config.Config) (bool, error) {

	before := a.Reposts
	err := d.repostLostArticles(ctx, a, tok, rep, plan, cfg)
	return a.Reposts > before, err
}

func (d *Service) repostLostArticles(ctx context.Context, a *state.Job, tok token.Token,
	rep health.Report, plan health.RepostPlan, cfg config.Config) error {

	segs, pars := plan.Segments, plan.PAR2
	if len(plan.Stuck) > 0 {
		d.log.Warn("repost: articles lost in the last generation", "id", a.ID,
			"articles", len(plan.Stuck), "generation", source.MaxGen)
	}
	rescue := a.Repairable != "source"
	if rescue {
		pars = nil // a rescue posts no PAR2
	}
	stuck := 0
	for _, it := range plan.Stuck {
		if !rescue || it.Kind == source.Segment {
			stuck++
		}
	}
	if stuck > 0 && len(segs) == 0 && len(pars) == 0 {
		return stuckError{i18n.Tf("Every lost article is already in generation %d, so none can be reposted.",
			source.MaxGen)}
	}
	if rescue {
		return d.rescueAndRepost(ctx, a, tok, segs, cfg)
	}

	src, tree, err := d.sourceOf(a)
	if err != nil {
		return err
	}
	if src != nil {
		defer src.Close()
	}
	// The check found the source unchanged, but it may have changed since:
	// a segment must never go out with other content (Spec §6).
	if tree != nil {
		if err := sameSource(a, tok, tree); err != nil {
			return err
		}
	}

	d.log.Info("automatic repost", "id", a.ID,
		"segments", len(segs), "par2", len(pars))

	res, err := upload.Run(ctx, src, upload.Options{
		OnPosted: func(source.Kind, int, uint8) { d.repostPosted() },
		Token:    tok, Group: a.Group, From: senderOf(a, cfg),
		Workers: cfg.Server.Connections, Retries: cfg.Upload.Retries,
		Poster:       d.dial(ctx, cfg),
		OnlySegments: segs, OnlyPAR2: pars,
		PAR2Budget: upload.MemoryBudget(int64(cfg.Upload.MaxRecoveryMB) * 1024 * 1024),
		Reopen:     reopen(a, tree),
		Tree:       tree,
	})
	if err != nil {
		return err
	}

	a.Reposts++
	a.LastRepost = time.Now().UTC()
	a.SegmentsMissing, a.PAR2Missing = 0, 0
	a.LostSegments, a.LostPAR2, a.RepostError = nil, nil, ""
	a.CushionLost, a.CushionLeft, a.FindingsKnown = 0, rep.RecoveryBlocks, true
	// Reposted articles are new to the network: the confirmation starts over
	// (docs/pumpwerk-second-provider-design.md §2).
	if cfg.Second.On() {
		secondWait(a, cfg.Second.Host, a.LastRepost)
	}
	d.log.Info("repost done", "id", a.ID,
		"segments", res.Segments, "par2", res.PAR2Parts)
	return d.save(a)
}

// SetReader records how a read connection is created. Separate from the
// Poster, because some providers split the roles: the reading host answers
// POST with 440.
func (d *Service) SetReader(r Reader) {
	d.mu.Lock()
	d.reader = r
	d.mu.Unlock()
}

// readConn dials the read host of cfg; nil without a Reader.
func (d *Service) readConn(cfg config.Config) func() (*nntp.Conn, error) {
	d.mu.Lock()
	r := d.reader
	d.mu.Unlock()
	if r == nil {
		return nil
	}
	return func() (*nntp.Conn, error) { return r(cfg.Server) }
}

// rescueAndRepost is the path without a source: the lost segments are
// recomputed from the PAR2 set and posted one generation higher.
//
// What it does not do is replace lost PAR2 parts. Those are not data
// blocks — they would have to be recomputed from the complete stream, which
// means holding or replaying all of it. The upload comes back whole either
// way; only its cushion against the next loss stays thinner, and the
// aftercare keeps reporting that.
func (d *Service) rescueAndRepost(ctx context.Context, a *state.Job, tok token.Token,
	segs map[int]uint8, cfg config.Config) error {

	if len(segs) == 0 {
		return nil
	}
	dial := d.readConn(cfg)
	if dial == nil {
		return errors.New(i18n.T("no read connection for the rescue"))
	}
	conn, err := dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	missing := make([]int, 0, len(segs))
	for i := range segs {
		missing = append(missing, i)
	}
	sort.Ints(missing)

	d.log.Info("rescue from PAR2", "id", a.ID, "segments", len(missing),
		"note", "fetches the whole upload back")

	data, err := rescue.Segments(ctx, source.New(tok, conn), tok, missing)
	if err != nil {
		return err
	}

	res, err := upload.PostSegments(ctx, upload.Options{
		OnPosted: func(source.Kind, int, uint8) { d.repostPosted() },
		Token:    tok, Group: a.Group, From: senderOf(a, cfg),
		Workers: cfg.Server.Connections, Retries: cfg.Upload.Retries,
		Poster: d.dial(ctx, cfg),
	}, data, segs)
	if err != nil {
		return err
	}

	a.Reposts++
	a.LastRepost = time.Now().UTC()
	a.SegmentsMissing = 0
	// The lost PAR2 parts stay lost: a rescue rebuilds segments only.
	a.LostSegments, a.CushionLost, a.RepostError = nil, 0, ""
	if cfg.Second.On() {
		secondWait(a, cfg.Second.Host, a.LastRepost)
	}
	d.log.Info("rescue done", "id", a.ID, "segments", res.Segments,
		"par2_still_missing", a.PAR2Missing)
	return d.save(a)
}

// copyThin posts a second copy of every directory segment rep found
// readable in one generation only, from the copy still there (Spec §13.7).
// counts says no repost was counted before it in this round, so the copies
// count as the round's repost: they are held to the cap and the 24 hours.
func (d *Service) copyThin(ctx context.Context, a *state.Job, tok token.Token,
	plan health.RepostPlan, cfg config.Config, counts bool) error {

	dial := d.readConn(cfg)
	if dial == nil {
		return errors.New(i18n.T("There is no read connection to copy the directory segments from."))
	}
	conn, err := dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	d.log.Info("copying directory segments", "id", a.ID, "segments", len(plan.Copies))
	res, err := health.CopyThin(ctx, source.New(tok, conn), upload.Options{
		OnPosted: func(source.Kind, int, uint8) { d.repostPosted() },
		Token:    tok, Group: a.Group, From: senderOf(a, cfg),
		Workers: cfg.Server.Connections, Retries: cfg.Upload.Retries,
		Poster: d.dial(ctx, cfg),
	}, plan)
	if err != nil {
		return err
	}
	if counts {
		a.Reposts++
		a.LastRepost = time.Now().UTC()
		a.RepostError = ""
		if cfg.Second.On() {
			secondWait(a, cfg.Second.Host, a.LastRepost)
		}
	}
	a.DirThin = len(plan.CopiesStuck)
	d.log.Info("directory segments copied", "id", a.ID, "segments", res.Segments)
	return d.save(a)
}

package daemon

import (
	"context"
	"errors"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// What a button gets back at once, for the page
// (docs/pumpwerk-aftercare-design.md §3).
var (
	ErrBusy           = errors.New(i18n.T("An action for this upload is already running."))
	ErrNotDone        = errors.New(i18n.T("The upload has not finished yet."))
	ErrNotRed         = errors.New(i18n.T("Only an upload that needs attention can be acknowledged."))
	ErrNothingMissing = errors.New(i18n.T("The last check found nothing missing."))
	ErrNoSource       = errors.New(i18n.T("The source is gone or has changed, so the missing articles cannot be reposted from it."))
	ErrSourceThere    = errors.New(i18n.T("The source is there; repost the missing articles from it instead of a rescue from PAR2."))
	ErrBeyondPAR2     = errors.New(i18n.T("PAR2 can no longer repair the upload."))
	ErrUploading      = errors.New(i18n.T("An upload is running; try again when it has finished."))
)

// CapError refuses a repost once Aftercare.MaxReposts are made, by hand or
// automatically.
type CapError struct{ Reposts, Max int }

func (e *CapError) Error() string {
	return i18n.Tf("The cap is reached: %d of %d reposts made.", e.Reposts, e.Max)
}

// What Busy reports while a button's action runs.
const (
	BusyChecking  = "checking"
	BusyReposting = "reposting"
	BusyRescuing  = "rescuing"

	// BusyAcknowledging is an acknowledgement still waiting to be written.
	// check, repost and rescue are refused as ErrBusy meanwhile: it is quick.
	BusyAcknowledging = "acknowledging"
)

// CheckNow checks the upload at both providers without waiting for its turn
// in the aftercare; a second provider still confirming counts it as an
// attempt with its grace, so a check an hour after the upload cannot make it
// red. Everything else is as the aftercare checks, a repost included. It
// returns at once; the work runs in the background under checkMu.
func (d *Service) CheckNow(id string) error {
	return d.act(id, BusyChecking, checkOpts{confirm: true, widen: true})
}

// RepostNow checks afresh and reposts from the source what that check finds
// missing: with AutoRepost off and without the 24 hours' wait, but within
// Aftercare.MaxReposts; deferred while paused, as the automatic repost is. It
// never rescues from PAR2. It returns at once.
func (d *Service) RepostNow(id string) error {
	return d.act(id, BusyReposting, checkOpts{manual: true})
}

// RescueNow checks afresh and rebuilds from PAR2 the segments that check
// finds missing, with AutoRescue off as well; the cap and the pause hold as
// for RepostNow. It returns at once.
func (d *Service) RescueNow(id string) error {
	return d.act(id, BusyRescuing, checkOpts{manual: true, rescue: true})
}

// Busy is the button action running on the job, "" when none is.
func (d *Service) Busy(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.busy[id]
}

// act runs a button's check in the background, one per job at a time. The
// job is read again under checkMu and the notices go out after it, as in
// checkUnder. It runs under Run's context, so a shutdown stops it; before Run
// started there is none to take, and it runs to its end.
func (d *Service) act(id, busy string, o checkOpts) error {
	d.mu.Lock()
	if d.busy[id] != "" {
		d.mu.Unlock()
		return ErrBusy
	}
	if d.busy == nil {
		d.busy = map[string]string{}
	}
	d.busy[id] = busy
	ctx := d.life
	d.notifyLocked()
	d.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := d.mayAct(id, o); err != nil {
		d.idle(id)
		return err
	}
	d.actions.Add(1)
	go func() {
		defer d.actions.Done()
		ns := d.checkUnder(ctx, id, o)
		d.idle(id)
		d.announce(ns)
	}()
	return nil
}

// WaitActions waits for the button actions still running, so a check that
// finished during a shutdown gets its notice out and marked.
func (d *Service) WaitActions() { d.actions.Wait() }

func (d *Service) idle(id string) {
	d.mu.Lock()
	delete(d.busy, id)
	d.notifyLocked()
	d.mu.Unlock()
}

// mayAct refuses at once what the last finding already rules out, so the page
// can say why. The fresh check under checkMu decides again.
func (d *Service) mayAct(id string, o checkOpts) error {
	a, err := d.store.Read(id)
	if err != nil {
		return err
	}
	if a.Status != state.Done || a.Token == "" {
		return ErrNotDone
	}
	// The connection count is computed for one operation, and a paused
	// upload still holds its connections (docs/pumpwerk-aftercare-design.md §3, §9).
	if d.Status().Current != nil {
		return ErrUploading
	}
	if !o.manual || a.LastCheck.IsZero() {
		return nil
	}
	lost := a.SegmentsMissing > 0 || a.PAR2Missing > 0
	if !lost && (a.DirThin == 0 || o.rescue) {
		return ErrNothingMissing
	}
	// A copy of a thin directory segment needs neither the source nor PAR2
	// (Spec §13.7): only the cap holds it back.
	if !o.rescue && a.DirThin > 0 {
		return refuseCap(a, d.Config())
	}
	return refuseRepair(a, d.Config(), o)
}

// refuseRepair is a button's own rule, beside the aftercare's guardrails:
// each button repairs only its own way, and the cap holds for both.
func refuseRepair(a *state.Job, cfg config.Config, o checkOpts) error {
	switch {
	case o.rescue && a.Repairable == "source":
		return ErrSourceThere
	case o.rescue && a.Repairable != "par2":
		return ErrBeyondPAR2
	case !o.rescue && a.Repairable != "source":
		return ErrNoSource
	}
	return refuseCap(a, cfg)
}

func refuseCap(a *state.Job, cfg config.Config) error {
	if max := cfg.Aftercare.MaxReposts; max > 0 && a.Reposts >= max {
		return &CapError{Reposts: a.Reposts, Max: max}
	}
	return nil
}

// Acknowledge holds the upload's current red finding as seen: grey until the
// finding changes (docs/pumpwerk-aftercare-design.md §1). It refuses at once
// an upload that is not red; the write waits for checkMu in the background,
// since a repost may hold it for long, and holds the finding the person saw —
// if a check changed it meanwhile, there is nothing left to acknowledge.
func (d *Service) Acknowledge(id string) error {
	a, err := d.store.Read(id)
	if err != nil {
		return err
	}
	if a.Status != state.Done {
		return ErrNotDone
	}
	if c, _ := ColourOf(a, d.Config(), d.clock()); c != Red {
		return ErrNotRed
	}
	seen := Fingerprint(a)
	d.mu.Lock()
	// A check or repost already running keeps its own slot: the write still
	// queues behind it on checkMu, as before.
	owns := d.busy[id] == ""
	if d.busy[id] == BusyAcknowledging {
		d.mu.Unlock()
		return nil // a second click is quiet
	}
	if owns {
		if d.busy == nil {
			d.busy = map[string]string{}
		}
		d.busy[id] = BusyAcknowledging
		d.notifyLocked()
	}
	d.mu.Unlock()
	d.actions.Add(1)
	go func() {
		defer d.actions.Done()
		ns := d.acknowledgeUnder(id, seen)
		if owns {
			d.idle(id)
		}
		d.announce(ns)
	}()
	return nil
}

func (d *Service) acknowledgeUnder(id, seen string) []redNotice {
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	a, err := d.store.Read(id)
	if err != nil {
		d.log.Error("acknowledge: job not readable", "id", id, "error", err)
		return nil
	}
	now := d.clock()
	before, _ := ColourOf(a, d.Config(), now)
	if a.AckOf == seen {
		return nil // a second click
	}
	if before != Red || Fingerprint(a) != seen {
		d.log.Info("acknowledge: the finding changed meanwhile", "id", id)
		return nil
	}
	a.AckAt, a.AckOf = now.UTC(), seen
	if err := d.save(a); err != nil {
		d.log.Error("acknowledge: not writable", "id", id, "error", err)
		return nil
	}
	d.log.Info("aftercare_acknowledged", "id", id, "finding", seen)
	d.settleLocked(before, a)
	return d.takeRed()
}

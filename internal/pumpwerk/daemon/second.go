package daemon

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/token"
)

// secondSteps is the confirmation schedule, counted from SecondSince: 15
// minutes, 1, 3, 6, 12 and 24 hours, then every 24 hours; only the steps
// before the grace remain, and the grace itself is the last one
// (docs/pumpwerk-second-provider-design.md §2).
func secondSteps(grace time.Duration) []time.Duration {
	steps := []time.Duration{}
	for _, s := range []time.Duration{15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour} {
		if s < grace {
			steps = append(steps, s)
		}
	}
	for s := 24 * time.Hour; s < grace; s += 24 * time.Hour {
		steps = append(steps, s)
	}
	return append(steps, grace)
}

// SecondNext is when a waiting job's next check is due: the first step that
// lies after SecondTried. Zero for a job not waiting. A step missed while
// pmpwrk was down is due once, not once per missed step (§2). With no step
// left — the grace was lowered below a check already made — the end of the
// grace is due, so the next round decides (§10).
func SecondNext(j *state.Job, grace time.Duration) time.Time {
	if j.SecondState != state.SecondWaiting {
		return time.Time{}
	}
	for _, s := range secondSteps(grace) {
		if at := j.SecondSince.Add(s); at.After(j.SecondTried) {
			return at
		}
	}
	return j.SecondSince.Add(grace)
}

// secondWait puts j back to waiting from since: after an upload or a repost.
func secondWait(j *state.Job, host string, since time.Time) {
	j.SecondState = state.SecondWaiting
	j.SecondHost = host
	j.SecondSince = since
	j.SecondTried = time.Time{}
	j.SecondLastCheck = time.Time{}
	j.SecondConfirmed = time.Time{}
	j.SecondMissing = 0
	j.SecondError = ""
	j.SecondLostSegments, j.SecondLostPAR2 = nil, nil
}

// secondLost keeps where a check at the second provider that went through
// found articles missing, for the page's strip.
func secondLost(j *state.Job, rep health.Report) {
	j.SecondLostSegments, j.SecondLostPAR2 = state.RangesOf(rep.SegmentsLost), state.RangesOf(rep.PAR2Lost)
	j.SecondFindingsKnown = true
}

// secondAfter records a confirmation attempt at now; missing counts only when
// err is nil. An attempt that did not go through is never a finding (§2); at
// the end of the grace it decides: problem if an earlier check went through,
// unchecked if none did.
func secondAfter(j *state.Job, now time.Time, grace time.Duration, host string, missing int, err error) {
	j.SecondTried = now
	j.SecondHost = host
	final := !now.Before(j.SecondSince.Add(grace))
	if err != nil {
		j.SecondError = err.Error()
		if final {
			if j.SecondLastCheck.IsZero() {
				j.SecondState = state.SecondUnchecked
			} else {
				j.SecondState = state.SecondProblem
			}
		}
		return
	}
	j.SecondError = ""
	j.SecondLastCheck = now
	j.SecondMissing = missing
	switch {
	case missing == 0:
		j.SecondState = state.SecondOK
		j.SecondConfirmed = now
	case final:
		j.SecondState = state.SecondProblem
	default:
		j.SecondState = state.SecondWaiting
	}
}

// secondAftercare records the aftercare's check of the second provider at now.
// No grace applies: the job already had its time (§3).
func secondAftercare(j *state.Job, now time.Time, host string, missing int) {
	if j.SecondSince.IsZero() {
		j.SecondSince = j.Finished
	}
	j.SecondHost = host
	j.SecondLastCheck = now
	j.SecondMissing = missing
	j.SecondError = ""
	switch {
	case missing > 0:
		j.SecondState = state.SecondProblem
	case j.SecondState != state.SecondOK:
		j.SecondState = state.SecondOK
		j.SecondConfirmed = now
	}
}

// Confirm checks every waiting job at the second provider when its step is
// due. It only reads, on its own connections, so it runs beside an upload
// and during a pause (docs/pumpwerk-second-provider-design.md §2).
func (d *Service) Confirm(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		d.confirmRound(ctx)
	}
}

// confirmRound checks every due waiting job, one after another, and
// announces the uploads that turned red in it together: an outage at the
// second provider can turn many red at the end of their grace, and the tray
// must not get one notification per upload (docs/pumpwerk-aftercare-design.md §4).
func (d *Service) confirmRound(ctx context.Context) {
	cfg := d.Config()
	if !cfg.Second.On() || d.secondConn(cfg) == nil {
		return
	}
	all, err := d.store.All()
	if err != nil {
		d.log.Error("confirmation: jobs not readable", "error", err)
		return
	}
	red := d.newBatch()
	defer red.flush()
	for _, a := range all {
		if ctx.Err() != nil {
			return
		}
		if a.SecondState == state.SecondWaiting {
			red.add(d.confirmUnder(ctx, a.ID))
		}
	}
}

// confirm checks one job if it is still waiting and due. The job is read
// again under checkMu: the aftercare may have changed it meanwhile. A turn to
// red is announced after the lock is let go.
func (d *Service) confirm(ctx context.Context, id string) {
	d.announce(d.confirmUnder(ctx, id))
}

func (d *Service) confirmUnder(ctx context.Context, id string) []redNotice {
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	d.confirmLocked(ctx, id)
	return d.takeRed()
}

func (d *Service) confirmLocked(ctx context.Context, id string) {
	cfg := d.Config()
	dial := d.secondConn(cfg)
	if !cfg.Second.On() || dial == nil {
		return
	}
	a, err := d.store.Read(id)
	if err != nil {
		d.log.Error("confirmation: job not readable", "id", id, "error", err)
		return
	}
	now := d.clock()
	grace := cfg.Second.Grace()
	next := SecondNext(a, grace)
	if next.IsZero() || now.Before(next) {
		return
	}
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		d.log.Error("confirmation: token not readable", "id", id, "error", err)
		return
	}
	before, _ := ColourOf(a, cfg, now)
	recorded, finding := d.secondAttempt(ctx, a, tok, cfg, dial, now)
	if !recorded {
		return
	}
	if err := d.save(a); err != nil {
		d.log.Error("confirmation not writable", "id", id, "error", err)
		return
	}
	if finding {
		d.settleLocked(before, a)
	}
	d.logSecond(a)
}

// secondAttempt checks a waiting job at the second provider as a
// confirmation attempt at now and records it in a, unsaved. Nothing is
// recorded when a shutdown cut the check short. A finding is an attempt that
// went through, or the one at the end of the grace, which decides even
// without getting through (§2).
func (d *Service) secondAttempt(ctx context.Context, a *state.Job, tok token.Token, cfg config.Config,
	dial func() (*nntp.Conn, error), now time.Time) (recorded, finding bool) {

	grace := cfg.Second.Grace()
	host := cfg.Second.Host
	began := time.Now()
	rep, err := health.Check(ctx, health.Options{
		Token: tok, Workers: cfg.Second.Connections, Dial: dial,
	})
	if ctx.Err() != nil {
		return false, false // shut down mid-check: not an attempt
	}
	missing := 0
	if err != nil {
		err = errors.New(redact(err.Error(), cfg.Second))
		d.log.Warn("second_unreachable", "id", a.ID, "host", host, "error", err)
	} else {
		missing = len(rep.SegmentsLost) + len(rep.PAR2Lost)
		d.log.Info("second_check", "id", a.ID, "host", host, "missing", missing,
			"duration", time.Since(began))
	}
	final := !now.Before(a.SecondSince.Add(grace))
	secondAfter(a, now, grace, host, missing, err)
	if err == nil {
		secondLost(a, rep)
	}
	return true, err == nil || final
}

// logSecond logs where a confirmation attempt left the job.
func (d *Service) logSecond(a *state.Job) {
	switch a.SecondState {
	case state.SecondOK:
		d.log.Info("second_confirmed", "id", a.ID, "host", a.SecondHost)
	case state.SecondProblem:
		d.log.Warn("second_problem", "id", a.ID, "host", a.SecondHost, "missing", a.SecondMissing)
	}
}

// secondConn dials the second provider of cfg; nil without a Reader.
func (d *Service) secondConn(cfg config.Config) func() (*nntp.Conn, error) {
	d.mu.Lock()
	r := d.reader
	d.mu.Unlock()
	if r == nil {
		return nil
	}
	srv := cfg.Second.Server()
	return func() (*nntp.Conn, error) { return r(srv) }
}

// redact hides the second account's credentials in an error text before it
// goes into the job or the log: a server may repeat them in its answer. The
// password goes always; a user name only from 3 characters on, since a
// shorter one would star out its letters all over the text (§10).
func redact(text string, s config.SecondConfig) string {
	return redactServer(text, s.Server())
}

// redactServer is redact for any account, the upload server's as well: a
// repost's error goes onto the page and into the notice script.
func redactServer(text string, s config.ServerConfig) string {
	user, pass := s.Credentials()
	if pass != "" {
		text = strings.ReplaceAll(text, pass, "********")
	}
	if len([]rune(user)) >= 3 {
		text = strings.ReplaceAll(text, user, "********")
	}
	return text
}

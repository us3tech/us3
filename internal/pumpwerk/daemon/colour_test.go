package daemon

import (
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

func colourCfg(second bool, mut func(*config.Config)) config.Config {
	var c config.Config
	if second {
		c.Second.Check = true
		c.Second.Host = "second.example"
	}
	if mut != nil {
		mut(&c)
	}
	return c
}

func checkedJob(mut func(*state.Job)) *state.Job {
	j := &state.Job{Status: state.Done, LastCheck: time.Unix(1000, 0), Repairable: "source"}
	if mut != nil {
		mut(j)
	}
	return j
}

func TestColourPerRow(t *testing.T) {
	autoRepost := func(c *config.Config) { c.Aftercare.AutoRepost = true; c.Aftercare.MaxReposts = 3 }
	cases := []struct {
		name   string
		job    *state.Job
		cfg    config.Config
		colour Colour
		kind   string
	}{
		{"1 not done", &state.Job{Status: state.Running}, colourCfg(false, nil), None, ""},
		{"2 never checked", &state.Job{Status: state.Done}, colourCfg(false, nil), Yellow, "unchecked"},
		{"2 never checked, second waiting", &state.Job{Status: state.Done, SecondState: state.SecondWaiting}, colourCfg(true, nil), Yellow, "unchecked"},
		{"2 never checked, second problem, second off", &state.Job{Status: state.Done, SecondState: state.SecondProblem}, colourCfg(false, nil), Yellow, "unchecked"},
		{"9 second problem before any check", &state.Job{Status: state.Done, SecondState: state.SecondProblem, SecondMissing: 3}, colourCfg(true, nil), Red, "second_problem"},
		{"9 second unchecked before any check", &state.Job{Status: state.Done, SecondState: state.SecondUnchecked}, colourCfg(true, nil), Red, "second_unchecked"},
		{"4 repost due", checkedJob(func(j *state.Job) { j.RepostDue = true; j.SegmentsMissing = 2 }), colourCfg(false, nil), Yellow, "repost_due"},
		{"5 lost", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Repairable = "none" }), colourCfg(false, nil), Red, "lost"},
		{"6 repost failed", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.RepostError = "boom" }), colourCfg(false, autoRepost), Red, "repost_failed"},
		{"7 repairing", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Reposts = 1 }), colourCfg(false, autoRepost), Yellow, "repairing"},
		{"7 repairing par2 only, no cap", checkedJob(func(j *state.Job) { j.PAR2Missing = 1; j.Reposts = 9 }), colourCfg(false, func(c *config.Config) { c.Aftercare.AutoRepost = true }), Yellow, "repairing"},
		{"7a repost off", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4 }), colourCfg(false, nil), Red, "repost_off"},
		{"7a cap", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Reposts = 3 }), colourCfg(false, autoRepost), Red, "cap"},
		{"8 rescuing", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Repairable = "par2" }), colourCfg(false, func(c *config.Config) { c.Aftercare.AutoRescue = true }), Yellow, "rescuing"},
		{"8 rescue", checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Repairable = "par2" }), colourCfg(false, nil), Red, "rescue"},
		{"8a par2 only", checkedJob(func(j *state.Job) { j.PAR2Missing = 2; j.Repairable = "par2" }), colourCfg(false, nil), Red, "par2_only"},
		{"9 second problem", checkedJob(func(j *state.Job) { j.SecondState = state.SecondProblem; j.SecondMissing = 9 }), colourCfg(true, nil), Red, "second_problem"},
		{"9 second unchecked", checkedJob(func(j *state.Job) { j.SecondState = state.SecondUnchecked; j.SecondError = "dial" }), colourCfg(true, nil), Red, "second_unchecked"},
		{"10 confirming waiting", checkedJob(func(j *state.Job) { j.SecondState = state.SecondWaiting }), colourCfg(true, nil), Yellow, "confirming"},
		{"10 confirming empty", checkedJob(nil), colourCfg(true, nil), Yellow, "confirming"},
		{"11 complete second ok", checkedJob(func(j *state.Job) { j.SecondState = state.SecondOK }), colourCfg(true, nil), Green, "complete"},
		{"11 complete second off", checkedJob(func(j *state.Job) { j.SecondState = state.SecondProblem }), colourCfg(false, nil), Green, "complete"},
	}
	for _, c := range cases {
		got, r := ColourOf(c.job, c.cfg, time.Unix(2000, 0))
		if got != c.colour || r.Kind != c.kind {
			t.Errorf("%s: got %q/%q, want %q/%q", c.name, got, r.Kind, c.colour, c.kind)
		}
	}
}

func TestColourReasonCarriesWhatTheSentenceNeeds(t *testing.T) {
	j := checkedJob(func(j *state.Job) { j.SecondState = state.SecondProblem; j.SecondMissing = 9 })
	_, r := ColourOf(j, colourCfg(true, nil), time.Time{})
	if r.N != 9 || r.Host != "second.example" {
		t.Errorf("second_problem reason = %+v", r)
	}
	j = checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Reposts = 3 })
	_, r = ColourOf(j, colourCfg(false, func(c *config.Config) { c.Aftercare.AutoRepost = true; c.Aftercare.MaxReposts = 3 }), time.Time{})
	if r.Kind != "cap" || r.N != 3 || r.M != 3 {
		t.Errorf("cap reason = %+v", r)
	}
	// The sentences for the upload server name it and, where both can be
	// missing, both counts.
	withHost := func(mut func(*config.Config)) config.Config {
		return colourCfg(false, func(c *config.Config) {
			c.Server.ReadHost = "news.example"
			if mut != nil {
				mut(c)
			}
		})
	}
	j = checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.PAR2Missing = 2 })
	_, r = ColourOf(j, withHost(nil), time.Time{})
	if r.Kind != "repost_off" || r.N != 4 || r.M != 2 || r.Host != "news.example" {
		t.Errorf("repost_off reason = %+v", r)
	}
	_, r = ColourOf(j, withHost(func(c *config.Config) { c.Aftercare.AutoRepost = true }), time.Time{})
	if r.Kind != "repairing" || r.N != 4 || r.M != 2 || r.Host != "news.example" {
		t.Errorf("repairing reason = %+v", r)
	}
	for _, rep := range []string{"none", "par2"} {
		j = checkedJob(func(j *state.Job) { j.SegmentsMissing = 4; j.Repairable = rep })
		_, r = ColourOf(j, withHost(nil), time.Time{})
		if r.N != 4 || r.Host != "news.example" {
			t.Errorf("%s reason = %+v", r.Kind, r)
		}
	}
}

func TestAnAcknowledgementHoldsUntilTheFindingChanges(t *testing.T) {
	cfg := colourCfg(true, nil)
	base := func() *state.Job {
		return checkedJob(func(j *state.Job) {
			j.SegmentsMissing = 3
			j.Repairable = "none"
			j.SecondState = state.SecondProblem
			j.SecondMissing = 9
		})
	}
	j := base()
	j.AckOf = Fingerprint(j)
	if c, r := ColourOf(j, cfg, time.Time{}); c != Grey || r.Kind != "lost" {
		t.Fatalf("acknowledged = %q/%q, want grey/lost", c, r.Kind)
	}
	changes := map[string]func(*state.Job){
		"segments": func(j *state.Job) { j.SegmentsMissing = 4 },
		"par2":     func(j *state.Job) { j.PAR2Missing = 1 },
		"source":   func(j *state.Job) { j.Repairable = "par2" },
		"second":   func(j *state.Job) { j.SecondState = state.SecondUnchecked },
		"secondN":  func(j *state.Job) { j.SecondMissing = 10 },
	}
	for name, mut := range changes {
		k := base()
		k.AckOf = Fingerprint(k)
		mut(k)
		if c, _ := ColourOf(k, cfg, time.Time{}); c != Red {
			t.Errorf("after %s changed: %q, want red", name, c)
		}
	}
	// A yellow or green finding is never turned grey.
	g := checkedJob(nil)
	g.AckOf = Fingerprint(g)
	if c, _ := ColourOf(g, colourCfg(false, nil), time.Time{}); c != Green {
		t.Errorf("green acknowledged = %q", c)
	}
}

func TestFailedJobsHaveNoColour(t *testing.T) {
	for _, s := range []state.Status{state.Failed, state.Rejected, state.Stopped, state.Pending, state.Running} {
		j := checkedJob(func(j *state.Job) { j.Status = s; j.SegmentsMissing = 5; j.Repairable = "none" })
		if c, r := ColourOf(j, colourCfg(false, nil), time.Time{}); c != None || r.Kind != "" {
			t.Errorf("%s: %q/%q", s, c, r.Kind)
		}
	}
}

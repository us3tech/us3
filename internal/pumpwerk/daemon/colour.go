package daemon

import (
	"fmt"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

// Colour is a finished upload's traffic light.
type Colour string

const (
	None   Colour = ""
	Green  Colour = "green"
	Yellow Colour = "yellow"
	Red    Colour = "red"
	Grey   Colour = "grey" // red, acknowledged
)

// Reason is why an upload has its colour, as a value; pages, tray, script and
// log turn it into a sentence in their own language (ReasonText). N is the
// count missing — segments, PAR2 parts or articles, by Kind; repairing and
// repost_off carry segments in N and PAR2 parts in M, cap the reposts made in
// N and the cap in M. Host is where it was found.
type Reason struct {
	Kind string
	N, M int
	Host string
	Err  string
}

// ColourOf is a finished job's light (docs/pumpwerk-aftercare-design.md §1).
// It reads Job.Repairable from the last check instead of looking at the disk.
func ColourOf(j *state.Job, cfg config.Config, now time.Time) (Colour, Reason) {
	if j.Status != state.Done {
		return None, Reason{}
	}
	var c Colour
	var r Reason
	switch {
	case j.LastCheck.IsZero():
		// The second provider's red wins over "unchecked": with the aftercare
		// off the job never leaves it, and the problem would never show.
		if c, r = secondColour(j, cfg); c != Red {
			return Yellow, Reason{Kind: "unchecked"}
		}
	case j.RepostDue:
		return Yellow, Reason{Kind: "repost_due"}
	default:
		c, r = rawColour(j, cfg)
	}
	if c == Red && j.AckOf != "" && j.AckOf == Fingerprint(j) {
		return Grey, r
	}
	return c, r
}

func rawColour(j *state.Job, cfg config.Config) (Colour, Reason) {
	seg, par2 := j.SegmentsMissing > 0, j.PAR2Missing > 0
	ac := cfg.Aftercare
	at := cfg.Server.ReadHost // where the check looked
	if seg && j.Repairable != "source" && j.Repairable != "par2" {
		return Red, Reason{Kind: "lost", N: j.SegmentsMissing, Host: at}
	}
	if j.RepostError != "" {
		return Red, Reason{Kind: "repost_failed", Err: j.RepostError}
	}
	if (seg || par2) && j.Repairable == "source" {
		switch {
		case !ac.AutoRepost:
			return Red, Reason{Kind: "repost_off", N: j.SegmentsMissing, M: j.PAR2Missing, Host: at}
		case ac.MaxReposts > 0 && j.Reposts >= ac.MaxReposts:
			return Red, Reason{Kind: "cap", N: j.Reposts, M: ac.MaxReposts}
		}
		return Yellow, Reason{Kind: "repairing", N: j.SegmentsMissing, M: j.PAR2Missing, Host: at}
	}
	if seg && j.Repairable == "par2" {
		if ac.AutoRescue {
			return Yellow, Reason{Kind: "rescuing", N: j.SegmentsMissing, Host: at}
		}
		return Red, Reason{Kind: "rescue", N: j.SegmentsMissing, Host: at}
	}
	if par2 {
		return Red, Reason{Kind: "par2_only", N: j.PAR2Missing}
	}
	return secondColour(j, cfg)
}

// secondColour is the second provider's part of the light, green when it is
// off (docs/pumpwerk-second-provider-design.md §2).
func secondColour(j *state.Job, cfg config.Config) (Colour, Reason) {
	if cfg.Second.On() {
		host := cfg.Second.Host
		switch j.SecondState {
		case state.SecondProblem:
			return Red, Reason{Kind: "second_problem", N: j.SecondMissing, Host: host}
		case state.SecondUnchecked:
			return Red, Reason{Kind: "second_unchecked", Err: j.SecondError, Host: host}
		case state.SecondOK:
		default:
			return Yellow, Reason{Kind: "confirming", Host: host}
		}
	}
	return Green, Reason{Kind: "complete"}
}

// Fingerprint is the finding an acknowledgement holds; any change gives the
// upload its colour back (docs/pumpwerk-aftercare-design.md §1, decided while writing; §9 item 15).
func Fingerprint(j *state.Job) string {
	return fmt.Sprintf("s=%d p=%d r=%s 2=%s/%d", j.SegmentsMissing, j.PAR2Missing, j.Repairable, j.SecondState, j.SecondMissing)
}

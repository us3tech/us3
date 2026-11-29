package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

// The Prometheus text format is a dozen lines of code. Taking on a dependency
// for that would be disproportionate in a project that has so far gotten by
// with two third-party packages.
//
// What deliberately does NOT show up here: tokens and filenames. A label
// lands in every scrape response and in every time series — the token is the
// key to the file (Spec §2), and the filename reveals what was uploaded.
func (s *server) metrics(w http.ResponseWriter, r *http.Request) {
	snapshot := s.d.Status()
	all, err := s.store.All()
	if err != nil {
		s.respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	byStatus := map[state.Status]int{
		state.Pending: 0, state.Running: 0, state.Done: 0,
		state.Failed: 0, state.Stopped: 0, state.Rejected: 0,
	}
	var totalBytes, totalArticles int64
	for _, a := range all {
		byStatus[a.Status]++
		if a.Status == state.Done {
			totalBytes += a.Size
			totalArticles += int64(a.NSeg + a.NPar2)
		}
	}

	var b strings.Builder
	help := func(name, typ, text string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, text, name, typ)
	}

	// No _total suffix on a gauge: Prometheus reserves it for counters, and
	// promtool rejects the mix.
	help("us3_jobs", "gauge", "Jobs by status.")
	for _, st := range []state.Status{state.Pending, state.Running, state.Done,
		state.Failed, state.Stopped, state.Rejected} {
		fmt.Fprintf(&b, "us3_jobs{status=%q} %d\n", string(st), byStatus[st])
	}

	help("us3_upload_running", "gauge", "1 while an upload is running.")
	running := 0
	if snapshot.Current != nil {
		running = 1
	}
	fmt.Fprintf(&b, "us3_upload_running %d\n", running)

	help("us3_paused", "gauge", "1 while the service is paused.")
	paused := 0
	if snapshot.Paused {
		paused = 1
	}
	fmt.Fprintf(&b, "us3_paused %d\n", paused)

	help("us3_queue", "gauge", "Jobs waiting for their turn.")
	fmt.Fprintf(&b, "us3_queue %d\n", snapshot.Pending)

	help("us3_upload_articles_done", "gauge",
		"Articles already sent in the running upload.")
	fmt.Fprintf(&b, "us3_upload_articles_done %d\n", snapshot.Posted)

	help("us3_upload_articles_total", "gauge",
		"Articles the running upload has to send in total.")
	fmt.Fprintf(&b, "us3_upload_articles_total %d\n", snapshot.Total)

	help("us3_articles_posted_total", "counter",
		"Articles from completed uploads, since the state directory exists.")
	fmt.Fprintf(&b, "us3_articles_posted_total %d\n", totalArticles)

	help("us3_bytes_uploaded_total", "counter",
		"Source bytes of completed uploads.")
	fmt.Fprintf(&b, "us3_bytes_uploaded_total %d\n", totalBytes)

	help("us3_bytes_posted_total", "counter",
		"Article bytes sent by uploads and reposts since the service started.")
	fmt.Fprintf(&b, "us3_bytes_posted_total %d\n", s.d.BytesPosted())

	s.extraMetrics(&b, all)

	// Always all four, so an alert on red sees 0 rather than a missing series
	// (docs/pumpwerk-aftercare-design.md §4).
	byColour := map[daemon.Colour]int{daemon.Green: 0, daemon.Yellow: 0, daemon.Red: 0, daemon.Grey: 0}
	cfg, now := s.d.Config(), time.Now()
	for _, a := range all {
		if c, _ := daemon.ColourOf(a, cfg, now); c != daemon.None {
			byColour[c]++
		}
	}
	help("us3_uploads", "gauge", "Completed uploads by aftercare colour.")
	for _, c := range []daemon.Colour{daemon.Green, daemon.Yellow, daemon.Red, daemon.Grey} {
		fmt.Fprintf(&b, "us3_uploads{colour=%q} %d\n", string(c), byColour[c])
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, b.String())
}

// extraMetrics adds in what the aftercare knows. Here too, without tokens or
// filenames — just numbers.
func (s *server) extraMetrics(b *strings.Builder, all []*state.Job) {
	byState := map[string]int{"source": 0, "par2": 0, "none": 0, "unchecked": 0}
	var segMissing, parMissing, reposts int
	var oldestCheck float64
	for _, a := range all {
		if a.Status != state.Done {
			continue
		}
		key := a.Repairable
		if key == "" {
			key = "unchecked"
		}
		byState[key]++
		segMissing += a.SegmentsMissing
		parMissing += a.PAR2Missing
		reposts += a.Reposts
		if !a.LastCheck.IsZero() {
			age := time.Since(a.LastCheck).Seconds()
			if age > oldestCheck {
				oldestCheck = age
			}
		}
	}

	fmt.Fprintf(b, "# HELP us3_repairable Completed uploads by repair state.\n"+
		"# TYPE us3_repairable gauge\n")
	for _, k := range []string{"source", "par2", "none", "unchecked"} {
		fmt.Fprintf(b, "us3_repairable{state=%q} %d\n", k, byState[k])
	}
	fmt.Fprintf(b, "# HELP us3_articles_missing Articles missing at the last check.\n"+
		"# TYPE us3_articles_missing gauge\n")
	fmt.Fprintf(b, "us3_articles_missing{kind=\"segment\"} %d\n", segMissing)
	fmt.Fprintf(b, "us3_articles_missing{kind=\"par2\"} %d\n", parMissing)
	fmt.Fprintf(b, "# HELP us3_reposts_total Automatic reposts in total.\n"+
		"# TYPE us3_reposts_total counter\n")
	fmt.Fprintf(b, "us3_reposts_total %d\n", reposts)
	fmt.Fprintf(b, "# HELP us3_last_check_age_seconds Age of the oldest check.\n"+
		"# TYPE us3_last_check_age_seconds gauge\n")
	fmt.Fprintf(b, "us3_last_check_age_seconds %.0f\n", oldestCheck)
}

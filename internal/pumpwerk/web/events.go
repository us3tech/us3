package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/shared/webui"
)

// events tells an open page what changed (docs/pumpwerk-ui-design.md §1):
// "changed" when a list did — the page fetches it again, rendered here —
// and "progress" once a second while a job runs, its line already in the
// page's language. While a job runs, reposts or is paused, and until the
// lanes and the rate have come to rest, "strip" brings the header strip's
// texts and lanes once a second; "sample" brings each new throughput value
// for the curve (docs/pumpwerk-header-design.md §4). It asks Admitted at
// every tick: a stream outlives a logout or a new password otherwise. It
// ends with the request's context, which carries the server's base
// context: Shutdown alone would wait for a stream forever, it never turns
// idle.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	s.streams.Add(1)
	defer s.streams.Add(-1)
	lang := s.newPage(r, "").Lang
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")

	send := func(event, data string) bool {
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
		return err == nil
	}
	progress := func() bool {
		st := s.d.Status()
		if st.Current == nil {
			return true
		}
		// JSON escapes every line break, so the data stays one SSE line.
		// The job's token stays out: the id names the row.
		b, err := json.Marshal(struct {
			ID      string `json:"id"`
			Percent int    `json:"percent"`
			Line    string `json:"line"`
		}{st.Current.ID, percent(st.Posted, st.Total), progressLine(lang, st)})
		return err == nil && send("progress", string(b))
	}

	lastSample := s.d.ThroughputSeq() // the page was rendered with this one
	// One strip more once all rests: no swapped part holds the bars, the
	// connection count and the rate, so this one lays them flat. A stream
	// starts as moving, since the page may be older than the stream — a
	// reconnect after the job ended meanwhile, say.
	moving := true
	stripTick := func() bool {
		st, ls := s.d.Status(), s.d.Lanes()
		was := moving
		moving = st.Current != nil || st.Repost != nil || st.Paused || st.Rate > 0 ||
			slices.ContainsFunc(ls, func(l daemon.Lane) bool { return l.Busy })
		if !moving && !was {
			return true
		}
		v := stripOf(lang, st, ls, nil, s.d.Since(st.RunningSince), s.o.Location, "")
		lanes := make([]map[string]any, len(v.Lanes))
		for i, l := range v.Lanes {
			lanes[i] = map[string]any{"busy": l.Busy, "full": l.Full, "elapsedMs": l.ElapsedMS, "expectedMs": l.ExpectedMS}
		}
		b, err := json.Marshal(map[string]any{"line": v.Line, "rate": v.Rate, "file": v.File,
			"queue": v.Queue, "running": v.Running, "conn": v.Conn, "lanes": lanes})
		return err == nil && send("strip", string(b))
	}
	sampleTick := func() bool {
		if !newSample(&lastSample, s.d.ThroughputSeq()) {
			return true
		}
		return send("sample", webui.Curve(s.d.Throughput(), 5000).Samples)
	}

	changed := s.d.Changed() // before the first progress, or a change in between goes unseen
	// A comment line, which EventSource ignores: the headers go out at
	// once, not with the first event.
	if _, err := fmt.Fprint(w, ": ready\n\n"); err != nil {
		return
	}
	flusher.Flush()
	if !progress() {
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-changed:
			changed = s.d.Changed()
			if !send("changed", "") {
				return
			}
		case <-tick.C:
			if !s.auth.Admitted(r) || !progress() || !stripTick() || !sampleTick() {
				return
			}
		}
	}
}

// newSample reports a sample the stream has not sent yet.
func newSample(last *int64, seq int64) bool {
	if seq == *last {
		return false
	}
	*last = seq
	return true
}

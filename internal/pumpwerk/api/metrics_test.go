package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

func TestMetricsBasicShape(t *testing.T) {
	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := store.Create(source, 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Done
	a.NSeg, a.NPar2 = 40, 4
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}

	w := call(t, h, "GET", "/metrics", "", testToken)
	if w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	text := w.Body.String()

	for _, want := range []string{
		"# HELP us3_jobs",
		"# TYPE us3_jobs gauge",
		`us3_jobs{status="done"} 1`,
		"us3_upload_running 0",
		"us3_articles_posted_total",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, text)
		}
	}
}

// The token must never show up in the metrics: it would sit in every scrape
// response and blow up the cardinality (Spec §2).
func TestMetricsCarryNoToken(t *testing.T) {
	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := store.Create(source, 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.Token = "us3SECRETTOKEN12345"
	a.Status = state.Done
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}

	w := call(t, h, "GET", "/metrics", "", testToken)
	if strings.Contains(w.Body.String(), "SECRETTOKEN") {
		t.Fatalf("the token is in the metrics:\n%s", w.Body.String())
	}
	// Nor is the filename — it reveals what was uploaded.
	if strings.Contains(w.Body.String(), "film.mkv") {
		t.Errorf("the filename is in the metrics:\n%s", w.Body.String())
	}
}

func TestMetricsNeedTheApiToken(t *testing.T) {
	h, _, _ := setup(t)
	if w := call(t, h, "GET", "/metrics", "", ""); w.Code != 401 {
		t.Errorf("code %d, expected 401 — the endpoint reveals the operating state", w.Code)
	}
}

// The project's rule: check against a foreign reference, not against a second
// calculation of our own. promtool is Prometheus's own parser —
// it catches a type/suffix mismatch or a malformed line that a string
// comparison here would happily accept.
func TestMetricsParseWithPromtool(t *testing.T) {
	if testing.Short() {
		t.Skip("needs an external tool")
	}
	tool, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("promtool not installed")
	}

	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, st := range []state.Status{state.Done, state.Failed, state.Pending} {
		a, err := store.Create(source, 1000)
		if err != nil {
			t.Fatal(err)
		}
		a.Status, a.NSeg, a.NPar2 = st, 40, 4
		if err := store.Write(a); err != nil {
			t.Fatal(err)
		}
	}

	w := call(t, h, "GET", "/metrics", "", testToken)
	if w.Code != 200 {
		t.Fatalf("code %d", w.Code)
	}

	cmd := exec.Command(tool, "check", "metrics")
	cmd.Stdin = strings.NewReader(w.Body.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("promtool rejects the output: %v\n%s\n--- metrics ---\n%s",
			err, out, w.Body.String())
	}
}

// What the aftercare found has to show up in the metrics — that's what an
// alert hangs on: "a completed upload whose source is gone and whose PAR2 no
// longer carries".
func TestMetricsCarryTheAftercareNumbers(t *testing.T) {
	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, repairable := range []string{"source", "none", ""} {
		a, err := store.Create(source, 1000)
		if err != nil {
			t.Fatal(err)
		}
		a.Status, a.Repairable = state.Done, repairable
		a.SegmentsMissing, a.PAR2Missing, a.Reposts = 2, 1, 1
		if repairable != "" {
			a.LastCheck = time.Now().Add(-48 * time.Hour)
		}
		if err := store.Write(a); err != nil {
			t.Fatal(err)
		}
	}

	text := call(t, h, "GET", "/metrics", "", testToken).Body.String()
	for _, want := range []string{
		`us3_repairable{state="source"} 1`,
		`us3_repairable{state="none"} 1`,
		`us3_repairable{state="unchecked"} 1`,
		`us3_articles_missing{kind="segment"} 6`,
		`us3_articles_missing{kind="par2"} 3`,
		"us3_reposts_total 3",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, text)
		}
	}
	// The age of the oldest check, roughly 48 hours.
	if !strings.Contains(text, "us3_last_check_age_seconds 172") {
		t.Errorf("the age of the oldest check is wrong:\n%s", text)
	}
}

func TestMetricsTellThePauseAndTheBytesPosted(t *testing.T) {
	h, d, _, _ := setupWithService(t)
	if err := d.Pause(); err != nil {
		t.Fatal(err)
	}
	body := call(t, h, "GET", "/metrics", "", testToken).Body.String()
	for _, want := range []string{"us3_paused 1\n", "# TYPE us3_bytes_posted_total counter\n", "us3_bytes_posted_total 0\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
}

func TestMetricsCountUploadsByColour(t *testing.T) {
	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	add := func(shape func(*state.Job)) {
		a, err := store.Create(source, 1000)
		if err != nil {
			t.Fatal(err)
		}
		a.Status = state.Done
		shape(a)
		if err := store.Write(a); err != nil {
			t.Fatal(err)
		}
	}
	checked := func(a *state.Job) { a.LastCheck = time.Now().Add(-time.Hour) }
	lost := func(a *state.Job) { checked(a); a.SegmentsMissing, a.Repairable = 5, "none" }
	add(checked)                                                         // green
	add(func(*state.Job) {})                                             // yellow: not checked yet
	add(lost)                                                            // red
	add(lost)                                                            // red
	add(func(a *state.Job) { lost(a); a.AckOf = daemon.Fingerprint(a) }) // grey

	text := call(t, h, "GET", "/metrics", "", testToken).Body.String()
	for _, want := range []string{
		"# HELP us3_uploads ", "# TYPE us3_uploads gauge",
		`us3_uploads{colour="green"} 1`, `us3_uploads{colour="yellow"} 1`,
		`us3_uploads{colour="red"} 2`, `us3_uploads{colour="grey"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, text)
		}
	}

	empty, _, _ := setup(t)
	text = call(t, empty, "GET", "/metrics", "", testToken).Body.String()
	for _, c := range []string{"green", "yellow", "red", "grey"} {
		if !strings.Contains(text, `us3_uploads{colour="`+c+`"} 0`) {
			t.Errorf("colour %s is not 0 without uploads", c)
		}
	}
}

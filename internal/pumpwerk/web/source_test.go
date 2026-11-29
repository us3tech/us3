package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
)

func fileRow(t *testing.T, page, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<li class="file" data-name="` + regexp.QuoteMeta(name) + `".*?</li>`).FindString(page)
	if m == "" {
		t.Fatalf("no row for %s", name)
	}
	return m
}

func TestTheSourcePageListsEveryState(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	f.settled(7)
	page := body(t, call(t, f.h, "GET", "/source", nil, en...))
	for name, want := range map[string]string{
		"Tears of Steel (2012).mkv":    "Uploading",
		"Spring (2019).mkv":            "In the queue · position 1",
		"Hero (2018).mkv":              "In the queue · position 2",
		"Cosmos Laundromat (2015).mkv": "Failed",
		"Agent 327 (2017).mkv":         "Stopped",
		"Coffee Run (2020).mkv":        "New",
		"Sprite Fright.ts":             "Cannot be uploaded:",
	} {
		r := fileRow(t, page, name)
		if !strings.Contains(r, want) {
			t.Errorf("%s: %s, want %q", name, r, want)
		}
		addable := name == "Coffee Run (2020).mkv"
		if got := strings.Contains(r, `name="one"`); got != addable {
			t.Errorf("%s: an add button %v", name, got)
		}
	}
	if !strings.Contains(fileRow(t, page, "Agent 327 (2017).mkv"), `formaction="/jobs/`+idAgent+`/retry"`) {
		t.Error("a stopped file offers no Retry")
	}
	if !strings.Contains(page, "Switching to automatic enqueues the new file at once.") {
		t.Error("the page does not say what switching would do")
	}
	if !strings.Contains(page, "Nothing is ever deleted") {
		t.Error("the sentence about the done directory is missing")
	}
}

func TestAddingAFilePutsItInTheQueueOnce(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	f.settled(7)
	resp := call(t, f.h, "POST", "/source/add", url.Values{"one": {"Coffee Run (2020).mkv"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/source" {
		t.Fatalf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if q := f.d.Queue(); len(q) != 3 {
		t.Errorf("queue %v, want the file at its end", q)
	}
	resp = call(t, f.h, "POST", "/source/add", url.Values{"one": {"Coffee Run (2020).mkv"}})
	loc := resp.Header.Get("Location")
	if loc != "/source?file="+url.QueryEscape("Coffee Run (2020).mkv")+"&notice=taken" {
		t.Fatalf("adding it again: %q", loc)
	}
	if r := fileRow(t, body(t, call(t, f.h, "GET", loc, nil, en...)), "Coffee Run (2020).mkv"); !strings.Contains(r, "This file already has a job.") {
		t.Errorf("no notice at the row: %s", r)
	}
}

func TestAddingTheChosenFiles(t *testing.T) {
	f := newFixture(t, scene{files: map[string]int{"a.mkv": 1000, "b.mkv": 1000, "c.mkv": 1000}, hold: 1})
	f.settled(3)
	call(t, f.h, "POST", "/source/add", url.Values{"file": {"a.mkv", "c.mkv"}})
	var names []string
	for _, s := range f.d.Sources() {
		if s.State == daemon.FileQueued || s.State == daemon.FileUploading {
			names = append(names, s.Name)
		}
	}
	if strings.Join(names, ",") != "a.mkv,c.mkv" {
		t.Errorf("added %v", names)
	}
}

func TestANameFromOutsideIsRefused(t *testing.T) {
	f := newFixture(t, busy(t))
	f.settled(7)
	for _, name := range []string{"../pmpwrk.conf", "state/queue.json", "", "..", "sub/x.mkv", "Nowhere (2030).mkv"} {
		resp := call(t, f.h, "POST", "/source/add", url.Values{"one": {name}})
		if loc := resp.Header.Get("Location"); !strings.HasSuffix(loc, "&notice=gone") && loc != "/source" {
			t.Errorf("%q: %q", name, loc)
		}
	}
	if all, _ := f.store.All(); len(all) != len(busy(t).jobs) {
		t.Errorf("%d jobs, want none added", len(all))
	}
}

// docs/pumpwerk-ui-design.md §4: "+" exists in manual mode only; a file
// posted anyway in automatic mode gets a notice at its row, not an error.
func TestAddingInAutomaticModeIsANotice(t *testing.T) {
	f := newFixture(t, scene{conf: strings.Replace(baseConf, "Watch.Mode          = manual", "Watch.Mode          = auto", 1),
		files: map[string]int{"a.mkv": 1000}, hold: 1})
	f.settled(1)
	page := body(t, call(t, f.h, "GET", "/source", nil, en...))
	if strings.Contains(page, `name="one"`) || strings.Contains(page, `name="file"`) {
		t.Error("the automatic mode offers to add by hand")
	}
	resp := call(t, f.h, "POST", "/source/add", url.Values{"one": {"a.mkv"}})
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || loc != "/source?file=a.mkv&notice=auto" {
		t.Fatalf("%d to %q", resp.StatusCode, loc)
	}
	if r := fileRow(t, body(t, call(t, f.h, "GET", loc, nil, en...)), "a.mkv"); !strings.Contains(r, "Files are not added by hand while the source is automatic.") {
		t.Errorf("no notice at the row: %s", r)
	}
}

// docs/pumpwerk-ui-design.md §7: Retry from the source page answers at the
// file's row there.
func TestARetryFromTheSourcePageIsANoticeAtTheFile(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	f.settled(7)
	resp := call(t, f.h, "POST", "/jobs/"+idTears+"/retry", url.Values{"from": {"source"}})
	loc := resp.Header.Get("Location")
	if loc != "/source?file="+url.QueryEscape("Tears of Steel (2012).mkv")+"&notice=queued" {
		t.Fatalf("to %q", loc)
	}
	if r := fileRow(t, body(t, call(t, f.h, "GET", loc, nil, en...)), "Tears of Steel (2012).mkv"); !strings.Contains(r, "This job is already in the queue or running.") {
		t.Errorf("no notice at the row: %s", r)
	}
	resp = call(t, f.h, "POST", "/jobs/nothing/retry", url.Values{"from": {"source"}})
	if loc := resp.Header.Get("Location"); loc != "/source?notice=jobgone" {
		t.Fatalf("a vanished job: %q", loc)
	}
	if page := body(t, call(t, f.h, "GET", "/source?notice=jobgone", nil, en...)); !strings.Contains(page, "This job no longer exists.") {
		t.Error("the vanished job is not named")
	}
}

// docs/pumpwerk-ui-design.md §4: the switch enqueues every new file at
// once, and the file keeps its shape.
func TestSwitchingToAutomaticWritesTheLineAndEnqueues(t *testing.T) {
	f := newFixture(t, scene{files: map[string]int{"a.mkv": 1000}, hold: 1})
	f.settled(1)
	before, _ := os.ReadFile(filepath.Join(f.dir, "pmpwrk.conf"))
	resp := call(t, f.h, "POST", "/source/mode", url.Values{"mode": {"auto"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d: %s", resp.StatusCode, body(t, resp))
	}
	after, _ := os.ReadFile(filepath.Join(f.dir, "pmpwrk.conf"))
	if want := strings.Replace(string(before), "Watch.Mode          = manual", "Watch.Mode          = auto", 1); string(after) != want {
		t.Errorf("pmpwrk.conf:\n%s\nwant\n%s", after, want)
	}
	if st := f.d.Status(); st.Current == nil && len(f.d.Queue()) == 0 {
		t.Error("the new file was not enqueued")
	}
}

func TestALockedModeIsOnlyChangedInTheFile(t *testing.T) {
	t.Setenv("PMPWRK_MODE", "manual")
	f := newFixture(t, scene{conf: strings.Replace(baseConf, "Watch.Mode          = manual", "Watch.Mode = ${PMPWRK_MODE}", 1)})
	page := body(t, call(t, f.h, "GET", "/source", nil, en...))
	if strings.Contains(page, `action="/source/mode"`) {
		t.Error("a locked mode can be switched on the page")
	}
	resp := call(t, f.h, "POST", "/source/mode", url.Values{"mode": {"auto"}}, en...)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, resp), "is set in pmpwrk.conf") {
		t.Errorf("posting anyway: %d", resp.StatusCode)
	}
}

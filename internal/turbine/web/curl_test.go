package web

import (
	"os/exec"
	"strings"
	"testing"
)

func needCurl(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("runs curl")
	}
	p, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl not found")
	}
	return p
}

func TestCurlSendsBasicAuthTheWayWeReadIt(t *testing.T) {
	curl := needCurl(t)
	f := protectedFixture(t, "pw", "Film")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-u", "plex:pw"}, "207"},
		{[]string{"-u", "plex:wrong"}, "401"},
		{nil, "401"},
	} {
		args := append([]string{"-s", "-o", "/dev/null", "-w", "%{http_code}", "-X", "PROPFIND", "-H", "Depth: 1"}, tc.args...)
		out, err := exec.Command(curl, append(args, f.srv.URL+"/dav/")...).Output()
		if err != nil {
			t.Fatalf("curl %v: %v", tc.args, err)
		}
		if string(out) != tc.want {
			t.Errorf("curl %v: %s, want %s", tc.args, out, tc.want)
		}
	}
}

// The wire format as a client other than our own reads it: blocks of
// "event:" and "data:" lines, each ended by a blank line.
func TestCurlReadsTheEventStream(t *testing.T) {
	curl := needCurl(t)
	f := newFixture(t)
	// curl ends with 28 after --max-time; what it read until then counts.
	out, _ := exec.Command(curl, "-sN", "--max-time", "2.5", f.srv.URL+"/status/events").Output()
	blocks := strings.Split(strings.TrimRight(string(out), "\n"), "\n\n")
	if len(blocks) < 3 {
		t.Fatalf("%d blocks in:\n%s", len(blocks), out)
	}
	names := map[string]int{}
	for _, b := range blocks {
		lines := strings.Split(b, "\n")
		if !strings.HasPrefix(lines[0], "event: ") || len(lines) < 2 {
			t.Fatalf("malformed block:\n%s", b)
		}
		for _, l := range lines[1:] {
			if !strings.HasPrefix(l, "data: ") {
				t.Fatalf("line outside data: %q", l)
			}
		}
		names[strings.TrimPrefix(lines[0], "event: ")]++
	}
	if names["tiles"] < 2 || names["notices"] < 1 {
		t.Errorf("events %v, want at least two tiles and one notices", names)
	}
}

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/turbine/settings"
)

// dsmLess compares two versions the way DSM does: the parts between dots
// and dashes as numbers.
func dsmLess(a, b string) bool {
	split := func(s string) []int {
		var out []int
		for _, p := range regexp.MustCompile(`[.-]`).Split(s, -1) {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(split(a), split(b)) < 0
}

func TestDSMVersion(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0.1.0-beta.1", "0.1.0-1001"},
		{"0.1.0-beta.12", "0.1.0-1012"},
		{"0.1.0-rc.2", "0.1.0-5002"},
		{"0.1.0", "0.1.0-9000"},
	}
	var got []string
	for _, c := range cases {
		v, err := dsmVersion(c.in)
		if err != nil || v != c.want {
			t.Errorf("dsmVersion(%q) = %q, %v; want %q", c.in, v, err, c.want)
		}
		got = append(got, v)
	}
	for i := 1; i < len(got); i++ {
		if !dsmLess(got[i-1], got[i]) {
			t.Errorf("%s does not sort before %s", got[i-1], got[i])
		}
	}
	for _, bad := range []string{"0.1.0-alpha.1", "0.1.0-beta.1000", "0.1.0-beta", "0.1.0-3-gabc123-dirty", "0.1", "v0.1.0"} {
		if v, err := dsmVersion(bad); err == nil {
			t.Errorf("dsmVersion(%q) = %q, want an error", bad, v)
		}
	}
}

type tarEntry struct {
	hdr  *tar.Header
	data []byte
}

func readTar(t *testing.T, r io.Reader) []tarEntry {
	t.Helper()
	tr := tar.NewReader(r)
	var out []tarEntry
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tarEntry{h, b})
	}
}

func entryNames(es []tarEntry) []string {
	var names []string
	for _, e := range es {
		names = append(names, e.hdr.Name)
	}
	return names
}

func entry(t *testing.T, es []tarEntry, name string) tarEntry {
	t.Helper()
	for _, e := range es {
		if e.hdr.Name == name {
			return e
		}
	}
	t.Fatalf("no entry %s in %v", name, entryNames(es))
	return tarEntry{}
}

// checkHygiene holds every entry to what DSM's tar takes without warnings.
func checkHygiene(t *testing.T, where string, es []tarEntry) {
	t.Helper()
	names := entryNames(es)
	if !slices.IsSorted(names) {
		t.Errorf("%s: entries not sorted: %v", where, names)
	}
	for _, e := range es {
		h := e.hdr
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: %s owned by %d/%d %q/%q", where, h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if !h.ModTime.Equal(spkTime) {
			t.Errorf("%s: %s has time %v", where, h.Name, h.ModTime)
		}
		if len(h.PAXRecords) != 0 || h.Format == tar.FormatPAX || h.Format == tar.FormatGNU {
			t.Errorf("%s: %s has format %v, records %v", where, h.Name, h.Format, h.PAXRecords)
		}
	}
}

func buildTestSPK(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	bins := map[string]string{}
	content := map[string][]byte{}
	for _, arch := range linuxArches {
		p := filepath.Join(dir, "turbine-"+arch)
		content[arch] = []byte("placeholder binary " + arch)
		if err := os.WriteFile(p, content[arch], 0o755); err != nil {
			t.Fatal(err)
		}
		bins[arch] = p
	}
	out := filepath.Join(dir, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeSPK(filepath.Join("..", ".."), out, "0.1.0-beta.2", bins); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(out, "turbine-0.1.0-beta.2-synology-noarch.spk"), content
}

func TestSynologyPackageLayout(t *testing.T) {
	spk, bins := buildTestSPK(t)
	raw, err := os.ReadFile(spk)
	if err != nil {
		t.Fatal(err)
	}
	outer := readTar(t, bytes.NewReader(raw))
	checkHygiene(t, "spk", outer)
	want := []string{
		"INFO", "PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG",
		"WIZARD_UIFILES/", "WIZARD_UIFILES/uninstall_uifile", "WIZARD_UIFILES/uninstall_uifile_ger",
		"conf/", "conf/privilege", "conf/resource",
		"package.tgz",
		"scripts/", "scripts/postinst", "scripts/postuninst", "scripts/postupgrade",
		"scripts/preinst", "scripts/preuninst", "scripts/preupgrade", "scripts/start-stop-status",
	}
	if got := entryNames(outer); !slices.Equal(got, want) {
		t.Errorf("spk entries %v,\nwant %v", got, want)
	}
	for _, e := range outer {
		wantMode := int64(0o644)
		if strings.HasPrefix(e.hdr.Name, "scripts/") || strings.HasSuffix(e.hdr.Name, "/") {
			wantMode = 0o755
		}
		if e.hdr.Mode&0o777 != wantMode {
			t.Errorf("%s mode %o, want %o", e.hdr.Name, e.hdr.Mode&0o777, wantMode)
		}
	}

	info := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(entry(t, outer, "INFO").data)), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(v, `"`) || !strings.HasSuffix(v, `"`) {
			t.Errorf("INFO line %q is not key=\"value\"", line)
			continue
		}
		info[k] = strings.Trim(v, `"`)
	}
	for k, v := range map[string]string{
		"package": "turbine", "version": "0.1.0-1002", "arch": "noarch",
		"os_min_ver": "7.0-40000", "displayname": "turbine",
		"maintainer": "The US3 Authors", "dsmuidir": "ui", "dsmappname": "turbine",
		"thirdparty": "yes", "startable": "yes", "ctl_stop": "yes",
	} {
		if info[k] != v {
			t.Errorf("INFO %s = %q, want %q", k, info[k], v)
		}
	}
	if info["description"] == "" || info["description_ger"] == "" || info["description"] == info["description_ger"] {
		t.Errorf("descriptions %q / %q", info["description"], info["description_ger"])
	}

	for name, size := range map[string]int{"PACKAGE_ICON.PNG": 64, "PACKAGE_ICON_256.PNG": 256} {
		cfg, err := png.DecodeConfig(bytes.NewReader(entry(t, outer, name).data))
		if err != nil || cfg.Width != size || cfg.Height != size {
			t.Errorf("%s: %dx%d, %v; want %d px", name, cfg.Width, cfg.Height, err, size)
		}
	}

	var priv struct {
		Defaults struct {
			RunAs string `json:"run-as"`
		} `json:"defaults"`
	}
	if err := json.Unmarshal(entry(t, outer, "conf/privilege").data, &priv); err != nil || priv.Defaults.RunAs != "package" {
		t.Errorf("conf/privilege: %+v, %v", priv, err)
	}
	var res struct {
		DataShare struct {
			Shares []struct {
				Name       string `json:"name"`
				Permission struct {
					RW []string `json:"rw"`
					RO []string `json:"ro"`
				} `json:"permission"`
			} `json:"shares"`
		} `json:"data-share"`
		PortConfig struct {
			ProtocolFile string `json:"protocol-file"`
		} `json:"port-config"`
	}
	if err := json.Unmarshal(entry(t, outer, "conf/resource").data, &res); err != nil {
		t.Fatalf("conf/resource: %v", err)
	}
	if s := res.DataShare.Shares; len(s) != 1 || s[0].Name != "US3" ||
		!slices.Equal(s[0].Permission.RW, []string{"turbine"}) ||
		!slices.Equal(s[0].Permission.RO, []string{"PlexMediaServer"}) {
		t.Errorf("data-share %+v", res.DataShare)
	}
	if res.PortConfig.ProtocolFile != "app/turbine.sc" {
		t.Errorf("port-config %+v", res.PortConfig)
	}

	gz, err := gzip.NewReader(bytes.NewReader(entry(t, outer, "package.tgz").data))
	if err != nil {
		t.Fatal(err)
	}
	inner := readTar(t, gz)
	checkHygiene(t, "package.tgz", inner)
	wantInner := []string{
		"app/", "app/turbine.sc",
		"bin/", "bin/turbine-amd64", "bin/turbine-arm64",
		"ui/", "ui/config", "ui/images/",
		"ui/images/icon_16.png", "ui/images/icon_24.png", "ui/images/icon_256.png", "ui/images/icon_32.png",
		"ui/images/icon_48.png", "ui/images/icon_64.png", "ui/images/icon_72.png",
	}
	if got := entryNames(inner); !slices.Equal(got, wantInner) {
		t.Errorf("package.tgz entries %v,\nwant %v", got, wantInner)
	}
	for _, arch := range linuxArches {
		e := entry(t, inner, "bin/turbine-"+arch)
		if !bytes.Equal(e.data, bins[arch]) || e.hdr.Mode&0o777 != 0o755 {
			t.Errorf("bin/turbine-%s: mode %o, %q", arch, e.hdr.Mode&0o777, e.data)
		}
	}
	if sc := string(entry(t, inner, "app/turbine.sc").data); !strings.Contains(sc, `dst.ports="8765/tcp"`) || !strings.Contains(sc, `port_forward="no"`) {
		t.Errorf("turbine.sc lacks the port or forwards it:\n%s", sc)
	}
	tile := tileOf(t, entry(t, inner, "ui/config").data)
	if tile.URL != "/" || tile.AllUsers || tile.Port != "8765" || tile.Type != "url" || tile.Protocol != "http" {
		t.Errorf("ui/config tile %+v", tile)
	}

	en := uninstallWizard(t, entry(t, outer, "WIZARD_UIFILES/uninstall_uifile").data)
	de := uninstallWizard(t, entry(t, outer, "WIZARD_UIFILES/uninstall_uifile_ger").data)
	if en == de {
		t.Errorf("the German wizard reads like the English one: %q", en)
	}

	again, _ := buildTestSPK(t)
	if b, _ := os.ReadFile(again); !bytes.Equal(b, raw) {
		t.Error("a second build gives other bytes")
	}
}

// uninstallWizard checks DSM 7's wizard format for the one question the
// uninstall asks (docs/synology-package-design.md §5.1) and returns its
// wording.
func uninstallWizard(t *testing.T, b []byte) string {
	t.Helper()
	var steps []struct {
		StepTitle string `json:"step_title"`
		Items     []struct {
			Type     string `json:"type"`
			Desc     string `json:"desc"`
			Subitems []struct {
				Key          string `json:"key"`
				Desc         string `json:"desc"`
				DefaultValue bool   `json:"defaultValue"`
			} `json:"subitems"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &steps); err != nil {
		t.Fatalf("wizard is no JSON: %v\n%s", err, b)
	}
	if len(steps) != 1 || steps[0].StepTitle == "" || len(steps[0].Items) != 1 {
		t.Fatalf("wizard %+v, want one step with one item", steps)
	}
	it := steps[0].Items[0]
	if it.Type != "multiselect" || len(it.Subitems) != 1 || it.Subitems[0].Key != "pkgwizard_keep_settings" || !it.Subitems[0].DefaultValue || it.Subitems[0].Desc == "" {
		t.Fatalf("wizard item %+v, want one checked pkgwizard_keep_settings box", it)
	}
	return steps[0].StepTitle + "|" + it.Desc + "|" + it.Subitems[0].Desc
}

type tileConfig struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Port     string `json:"port"`
	URL      string `json:"url"`
	AllUsers bool   `json:"allUsers"`
	Icon     string `json:"icon"`
}

func tileOf(t *testing.T, b []byte) tileConfig {
	t.Helper()
	var cfg map[string]map[string]tileConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("ui/config is no JSON: %v\n%s", err, b)
	}
	tile, ok := cfg[".url"]["turbine"]
	if !ok {
		t.Fatalf("ui/config has no .url turbine:\n%s", b)
	}
	return tile
}

// scriptEnv mimics what DSM hands a package script, with uname,
// fusermount and the binary replaced by shell stubs. stubMode makes the
// binary "die" at once or "ignore-term"; mounts stands in for /proc/mounts.
type scriptEnv struct {
	t                     *testing.T
	dest, pkgvar, share   string
	logfile, stubOut, cfg string
	mounts, fuserLog      string
	proc                  string // stands in for /proc; empty dir: no cmdline check
	uname, status, keep   string
	stubMode              string
}

func newScriptEnv(t *testing.T) *scriptEnv {
	if runtime.GOOS == "windows" {
		t.Skip("the package scripts are POSIX sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	e := &scriptEnv{
		t:        t,
		dest:     filepath.Join(dir, "target"),
		pkgvar:   filepath.Join(dir, "var"),
		share:    filepath.Join(dir, "shares", "US3"),
		logfile:  filepath.Join(dir, "install.log"),
		stubOut:  filepath.Join(dir, "stub.out"),
		mounts:   filepath.Join(dir, "mounts"),
		fuserLog: filepath.Join(dir, "fusermount.log"),
		proc:     filepath.Join(dir, "proc"),
		uname:    "x86_64",
		status:   "INSTALL",
	}
	for _, d := range []string{filepath.Join(e.dest, "bin"), filepath.Join(e.dest, "ui"), e.pkgvar, e.share, filepath.Join(dir, "fakebin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub := `#!/bin/sh
{ echo "args=$*"; echo "US3_CONFIG_DIR=$US3_CONFIG_DIR"; echo "US3_TRUST_ANY_NAME=$US3_TRUST_ANY_NAME"; } > "$STUB_OUT.tmp"
mv "$STUB_OUT.tmp" "$STUB_OUT"
case "$STUB_MODE" in
die) echo "turbine starting"; echo "listen tcp :8765: bind: address already in use"; exit 1 ;;
die-silent) exit 1 ;;
ignore-term) trap '' TERM ;;
esac
exec sleep 60
`
	for _, arch := range linuxArches {
		os.WriteFile(filepath.Join(e.dest, "bin", "turbine-"+arch), []byte(stub), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "fakebin", "uname"), []byte("#!/bin/sh\necho \"$FAKE_UNAME\"\n"), 0o755)
	for _, f := range []string{"fusermount", "fusermount3"} {
		os.WriteFile(filepath.Join(dir, "fakebin", f), []byte("#!/bin/sh\necho \""+f+" $*\" >> \"$FUSER_LOG\"\n"), 0o755)
	}
	os.WriteFile(e.mounts, nil, 0o644)
	e.cfg = filepath.Join(e.dest, "ui", "config")
	e.resetUIConfig()
	return e
}

// resetUIConfig puts back the template, as an upgrade does.
func (e *scriptEnv) resetUIConfig() {
	b, err := synologyUIConfig(filepath.Join("..", ".."))
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg, b, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *scriptEnv) run(script string, args ...string) (int, string) {
	e.t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "synology", "scripts", script)}, args...)...)
	cmd.Env = append(os.Environ(),
		"PATH="+filepath.Join(filepath.Dir(e.dest), "fakebin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_UNAME="+e.uname,
		"SYNOPKG_PKGNAME=turbine",
		"SYNOPKG_PKGDEST="+e.dest,
		"SYNOPKG_PKGVAR="+e.pkgvar,
		"SYNOPKG_TEMP_LOGFILE="+e.logfile,
		"US3_SHARE_DIR="+e.share,
		"STUB_OUT="+e.stubOut,
		"STUB_MODE="+e.stubMode,
		"SYNOPKG_PKG_STATUS="+e.status,
		"pkgwizard_keep_settings="+e.keep,
		"US3_MOUNTS="+e.mounts,
		"US3_START_WAIT=1",
		"US3_STOP_WAIT=2",
		"FUSER_LOG="+e.fuserLog,
		"US3_PROC="+e.proc,
	)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		e.t.Fatalf("%s: %v", script, err)
	}
	return code, out.String()
}

func alive(pid string) bool {
	return exec.Command("sh", "-c", "kill -0 "+pid+" 2>/dev/null").Run() == nil
}

// gone waits a moment for pid to end: a killed process may linger until it
// is reaped.
func gone(pid string) bool {
	for range 50 {
		if !alive(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// start runs start and returns what the stub saw and the pid it runs as.
func (e *scriptEnv) start() (stub, pid string) {
	e.t.Helper()
	os.Remove(e.stubOut)
	if code, out := e.run("start-stop-status", "start"); code != 0 {
		e.t.Fatalf("start exit %d: %s", code, out)
	}
	pid = strings.TrimSpace(string(mustRead(e.t, filepath.Join(e.pkgvar, "turbine.pid"))))
	e.t.Cleanup(func() { exec.Command("kill", "-9", pid).Run() })
	return string(mustRead(e.t, e.stubOut)), pid
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestSynologyScriptsRun(t *testing.T) {
	e := newScriptEnv(t)

	if code, out := e.run("postinst"); code != 0 {
		t.Fatalf("postinst exit %d: %s", code, out)
	}
	if fi, err := os.Stat(filepath.Join(e.share, "library")); err != nil || !fi.IsDir() {
		t.Errorf("library folder: %v", err)
	}
	settingsPath := filepath.Join(e.pkgvar, "settings")
	set, err := settings.Load(settingsPath)
	if err != nil {
		t.Fatalf("settings as written: %v", err)
	}
	if want := filepath.Join(e.share, "library"); set.Mount != want || set.Port != 8765 {
		t.Errorf("settings %+v, want Mount %s and the default port", set, want)
	}

	changed := append(mustRead(t, settingsPath), []byte("Port = 9000\n")...)
	os.WriteFile(settingsPath, changed, 0o600)
	if code, out := e.run("postinst"); code != 0 {
		t.Fatalf("second postinst exit %d: %s", code, out)
	}
	if got := mustRead(t, settingsPath); !bytes.Equal(got, changed) {
		t.Errorf("second postinst rewrote settings:\n%s", got)
	}

	e.resetUIConfig()
	stub, pid := e.start()
	// The package trusts the home network (docs/synology-package-design.md
	// §5.2): turbine answers the owner's own domain without a password.
	for _, w := range []string{"args=serve -no-browser -no-tray", "US3_CONFIG_DIR=" + e.pkgvar, "US3_TRUST_ANY_NAME=1"} {
		if !strings.Contains(stub, w) {
			t.Errorf("stub saw\n%s\nlacking %q", stub, w)
		}
	}
	tile := tileOf(t, mustRead(t, e.cfg))
	if tile.URL != "/" || tile.AllUsers || tile.Port != "9000" {
		t.Errorf("tile after start %+v, want url /, admins only and the port from settings", tile)
	}
	if _, err := os.Stat(filepath.Join(e.pkgvar, "tilekey")); err == nil {
		t.Error("start wrote a tile key")
	}
	if code, _ := e.run("start-stop-status", "status"); code != 0 {
		t.Errorf("status while running: %d, want 0", code)
	}
	if !alive(pid) {
		t.Fatalf("pid %s not alive", pid)
	}

	if code, out := e.run("start-stop-status", "stop"); code != 0 {
		t.Errorf("stop exit %d: %s", code, out)
	}
	if !gone(pid) {
		t.Error("stop left the stub running")
	}
	if code, _ := e.run("start-stop-status", "status"); code != 3 {
		t.Errorf("status after stop: %d, want 3", code)
	}

	// The port follows the settings back to the default.
	os.WriteFile(settingsPath, []byte("Mount = "+filepath.Join(e.share, "library")+"\n"), 0o600)
	e.start()
	if tile := tileOf(t, mustRead(t, e.cfg)); tile.URL != "/" || tile.Port != "8765" {
		t.Errorf("tile after the second start %+v, want url / and the default port", tile)
	}
	e.run("start-stop-status", "stop")

	for _, s := range []string{"preuninst", "postuninst", "preupgrade", "postupgrade"} {
		if code, out := e.run(s); code != 0 {
			t.Errorf("%s exit %d: %s", s, code, out)
		}
	}
}

func TestSynologyStartFailsWhenTurbineDies(t *testing.T) {
	e := newScriptEnv(t)
	e.run("postinst")
	outPath := filepath.Join(e.pkgvar, "turbine.out")
	os.WriteFile(outPath, []byte("an old line from an earlier run\n"), 0o644)
	e.stubMode = "die-silent"
	if code, _ := e.run("start-stop-status", "start"); code != 1 {
		t.Fatalf("start with a silently dying turbine: exit %d, want 1", code)
	}
	if b, _ := os.ReadFile(e.logfile); strings.Contains(string(b), "old line") {
		t.Errorf("Package Center log %q repeats output from before this start", b)
	}
	os.Remove(e.logfile)
	e.stubMode = "die"
	code, out := e.run("start-stop-status", "start")
	if code != 1 {
		t.Fatalf("start with a dying turbine: exit %d, want 1: %s", code, out)
	}
	if log := strings.TrimSpace(string(mustRead(t, e.logfile))); log != "listen tcp :8765: bind: address already in use" {
		t.Errorf("Package Center log %q, want turbine.out's last line", log)
	}
	if _, err := os.Stat(filepath.Join(e.pkgvar, "turbine.pid")); err == nil {
		t.Error("a failed start left the pid file")
	}
	if code, _ := e.run("start-stop-status", "status"); code != 3 {
		t.Errorf("status after a failed start: %d, want 3", code)
	}
}

// Stop does not wait forever on a turbine that ignores SIGTERM, and a killed
// FUSE mount must not stay behind for the media server to stumble over.
func TestSynologyStopKillsAndUnmounts(t *testing.T) {
	e := newScriptEnv(t)
	e.run("postinst")
	e.stubMode = "ignore-term"
	_, pid := e.start()
	real, err := filepath.EvalSymlinks(e.share)
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(real, "library")
	os.WriteFile(e.mounts, []byte("/dev/md0 / ext4 rw 0 0\nturbine "+lib+" fuse.turbine rw,nosuid,nodev 0 0\n"), 0o644)

	began := time.Now()
	if code, out := e.run("start-stop-status", "stop"); code != 0 {
		t.Errorf("stop exit %d: %s", code, out)
	}
	if !gone(pid) {
		t.Error("stop left a turbine that ignores SIGTERM running")
	}
	if d := time.Since(began); d < 2*time.Second {
		t.Errorf("stop took %v: it did not wait for SIGTERM first", d)
	}
	if got := strings.TrimSpace(string(mustRead(t, e.fuserLog))); got != "fusermount -uz "+lib {
		t.Errorf("fusermount calls %q, want one lazy unmount of %s", got, lib)
	}
	if _, err := os.Stat(filepath.Join(e.pkgvar, "turbine.pid")); err == nil {
		t.Error("stop left the pid file")
	}

	// No process, the mount still listed: unmounted all the same.
	os.Remove(e.fuserLog)
	if code, _ := e.run("start-stop-status", "stop"); code != 0 {
		t.Errorf("stop without a process: exit %d", code)
	}
	if b, _ := os.ReadFile(e.fuserLog); !strings.Contains(string(b), "-uz "+lib) {
		t.Errorf("stop without a process did not unmount: %q", b)
	}

	// Not a mountpoint: fusermount stays out of it.
	os.WriteFile(e.mounts, []byte("/dev/md0 / ext4 rw 0 0\n"), 0o644)
	os.Remove(e.fuserLog)
	e.run("start-stop-status", "stop")
	if _, err := os.Stat(e.fuserLog); err == nil {
		t.Error("stop called fusermount on a folder that is no mountpoint")
	}
}

// DSM keeps the package's var folder across an uninstall (measured on DSM
// 7.4), so a checked box needs nothing; an unchecked one empties it. An
// upgrade never deletes, and the share with the library is never touched
// (docs/synology-package-design.md §5.1).
func TestSynologyUninstallDeletesSettingsOnlyWhenAsked(t *testing.T) {
	e := newScriptEnv(t)
	e.run("postinst")
	e.run("start-stop-status", "start")
	e.run("start-stop-status", "stop")
	data := map[string]string{"settings": "Port = 9000\n", "access": "Host = news.example.invalid\n", "library": "[Film]\n", ".hidden": "x"}
	fill := func() {
		for name, content := range data {
			os.WriteFile(filepath.Join(e.pkgvar, name), []byte(content), 0o600)
		}
	}
	fill()
	film := filepath.Join(e.share, "library", "Film.mkv")
	os.WriteFile(film, []byte("film"), 0o644)
	untouched := func(when string) {
		t.Helper()
		for name, content := range data {
			if b, err := os.ReadFile(filepath.Join(e.pkgvar, name)); err != nil || string(b) != content {
				t.Errorf("%s: %s is %q, %v; want it kept", when, name, b, err)
			}
		}
	}
	both := func() {
		t.Helper()
		for _, s := range []string{"preuninst", "postuninst"} {
			if code, out := e.run(s); code != 0 {
				t.Fatalf("%s exit %d: %s", s, code, out)
			}
		}
	}

	e.status, e.keep = "UPGRADE", "false"
	both()
	untouched("upgrade with the box unchecked")

	e.status, e.keep = "UNINSTALL", "true"
	both()
	untouched("uninstall with the box checked")

	e.keep = "false"
	both()
	if entries, _ := os.ReadDir(e.pkgvar); len(entries) != 0 {
		t.Errorf("uninstall with the box unchecked left %v in the var folder", entries)
	}
	if fi, err := os.Stat(e.pkgvar); err != nil || !fi.IsDir() {
		t.Errorf("uninstall removed the var folder itself: %v", err)
	}
	if b, err := os.ReadFile(film); err != nil || string(b) != "film" {
		t.Errorf("uninstall touched the share: %q, %v", b, err)
	}
}

// Earlier test builds left a keep folder in the share and a tile key in the
// var folder; postinst clears both.
func TestSynologyPostinstClearsLegacyFiles(t *testing.T) {
	e := newScriptEnv(t)
	keep := filepath.Join(e.share, ".turbine-keep")
	os.MkdirAll(keep, 0o700)
	os.WriteFile(filepath.Join(keep, "settings"), []byte("Port = 9000\n"), 0o600)
	os.WriteFile(filepath.Join(e.pkgvar, "tilekey"), []byte("0123456789abcdef0123456789abcdef\n"), 0o600)
	os.WriteFile(filepath.Join(e.pkgvar, "settings"), []byte("Port = 9100\n"), 0o600)
	if code, out := e.run("postinst"); code != 0 {
		t.Fatalf("postinst exit %d: %s", code, out)
	}
	for _, p := range []string{keep, filepath.Join(e.pkgvar, "tilekey")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("postinst left %s", p)
		}
	}
	if got := string(mustRead(t, filepath.Join(e.pkgvar, "settings"))); got != "Port = 9100\n" {
		t.Errorf("postinst changed the settings: %q", got)
	}
}

// A pid from before a reboot may belong to another process by now: status
// counts it only while /proc names a turbine binary for it.
func TestSynologyStatusChecksThePidIsTurbine(t *testing.T) {
	e := newScriptEnv(t)
	e.run("postinst")
	_, pid := e.start()
	cmdline := filepath.Join(e.proc, pid, "cmdline")
	os.MkdirAll(filepath.Dir(cmdline), 0o755)
	os.WriteFile(cmdline, []byte("/usr/bin/other\x00--flag\x00"), 0o644)
	if code, _ := e.run("start-stop-status", "status"); code != 3 {
		t.Errorf("status for a pid that is no turbine: %d, want 3", code)
	}
	os.WriteFile(cmdline, []byte(filepath.Join(e.dest, "bin", "turbine-amd64")+"\x00serve\x00"), 0o644)
	if code, _ := e.run("start-stop-status", "status"); code != 0 {
		t.Errorf("status for the turbine pid: %d, want 0", code)
	}
	e.run("start-stop-status", "stop")
	if !gone(pid) {
		t.Error("stop left turbine running")
	}
}

func TestSynologyPreinstRefusesOtherMachines(t *testing.T) {
	e := newScriptEnv(t)
	for _, m := range []string{"x86_64", "aarch64"} {
		e.uname = m
		if code, out := e.run("preinst"); code != 0 {
			t.Errorf("preinst on %s: exit %d: %s", m, code, out)
		}
	}
	e.uname = "armv7l"
	if code, _ := e.run("preinst"); code != 1 {
		t.Errorf("preinst on armv7l: exit %d, want 1", code)
	}
	if log := string(mustRead(t, e.logfile)); strings.Count(strings.TrimSpace(log), "\n") != 0 || !strings.Contains(log, "armv7l") {
		t.Errorf("install log %q, want one line naming armv7l", log)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestManifestKnowsNoarchAndMD5(t *testing.T) {
	name := "turbine-0.1.0-beta.2-synology-noarch.spk"
	p, pl, a, k, ok := classify(name)
	if !ok || p != "turbine" || pl != "synology" || a != "noarch" || k != "spk" {
		t.Errorf("classify(%q) = %q %q %q %q %v", name, p, pl, a, k, ok)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, name), []byte("abc"), 0o644)
	if err := writeManifest(dir, "0.1.0-beta.2", "2026-12-05"); err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(mustRead(t, filepath.Join(dir, "release.json")), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].MD5 != "900150983cd24fb0d6963f7d28e17f72" || m.Files[0].Arch != "noarch" {
		t.Errorf("files %+v", m.Files)
	}
	if !strings.Contains(string(mustRead(t, filepath.Join(dir, "release.json"))), `"md5": "900150983cd24fb0d6963f7d28e17f72"`) {
		t.Error("release.json lacks the md5 field")
	}
}

func TestParseOnlyKnowsSynology(t *testing.T) {
	got, err := parseOnly("synology")
	if err != nil || !slices.Equal(got, []string{"synology"}) {
		t.Errorf("got %v %v", got, err)
	}
}

func TestSynologyStepSkipsOnlyAVersionDSMCannotTake(t *testing.T) {
	broken := errors.New("nas-64.png missing")
	calls := 0
	build := func() error { calls++; return broken }

	if err := synologyStep(nil, "0.1.0-beta.2", build); !errors.Is(err, broken) {
		t.Errorf("default run with a DSM version: %v, want the build error", err)
	}
	calls = 0
	if err := synologyStep(nil, "0.1.0-3-gabc123-dirty", build); err != nil || calls != 0 {
		t.Errorf("default run without a DSM version: %v after %d builds, want a skip", err, calls)
	}
	if err := synologyStep([]string{"synology"}, "0.1.0-3-gabc123-dirty", build); err == nil || calls != 0 {
		t.Errorf("-only synology without a DSM version: %v after %d builds, want an error", err, calls)
	}
	if err := synologyStep([]string{"linux"}, "0.1.0", build); err != nil || calls != 0 {
		t.Errorf("-only linux: %v after %d builds", err, calls)
	}
}

// A real broken input: a root without icons fails a default run.
func TestDefaultRunFailsOnABrokenSynologyInput(t *testing.T) {
	root := t.TempDir()
	bins := map[string]string{}
	for _, arch := range linuxArches {
		bins[arch] = filepath.Join(root, "turbine-"+arch)
		os.WriteFile(bins[arch], []byte("x"), 0o755)
	}
	err := synologyStep(nil, "0.1.0", func() error { return writeSPK(root, t.TempDir(), "0.1.0", bins) })
	if err == nil {
		t.Error("a root without the package files built")
	}
}

func TestSynologyScriptsKeepTheTileConfig(t *testing.T) {
	e := newScriptEnv(t)
	os.Remove(e.cfg)
	if code, out := e.run("postinst"); code != 0 {
		t.Fatalf("postinst without ui/config: exit %d: %s", code, out)
	}
	if _, err := os.Stat(e.cfg); err == nil {
		t.Error("postinst made up a ui/config")
	}

	// A directory is no regular file, so the scripts' -f test leaves it
	// alone instead of replacing it.
	os.Mkdir(e.cfg, 0o755)
	code, out := e.run("start-stop-status", "start")
	pidFile := filepath.Join(e.pkgvar, "turbine.pid")
	if b, err := os.ReadFile(pidFile); err == nil {
		pid := strings.TrimSpace(string(b))
		t.Cleanup(func() { exec.Command("kill", "-9", pid).Run() })
	}
	if code != 0 {
		t.Fatalf("start with a broken ui/config: exit %d: %s", code, out)
	}
	if fi, err := os.Stat(e.cfg); err != nil || !fi.IsDir() {
		t.Errorf("start replaced the broken ui/config: %v", err)
	}
	if _, err := os.Stat(e.cfg + ".new"); err == nil {
		t.Error("start left ui/config.new behind")
	}
	if outLog := string(mustRead(t, filepath.Join(e.pkgvar, "turbine.out"))); !strings.Contains(outLog, "ui/config") {
		t.Errorf("turbine.out %q, want a line about ui/config", outLog)
	}
	e.run("start-stop-status", "stop")
}

func TestSynologyStartRefusesAnUnknownMachine(t *testing.T) {
	e := newScriptEnv(t)
	e.uname = "armv7l"
	if code, _ := e.run("start-stop-status", "start"); code != 1 {
		t.Errorf("start on armv7l: exit %d, want 1", code)
	}
	if out := string(mustRead(t, filepath.Join(e.pkgvar, "turbine.out"))); strings.Count(strings.TrimSpace(out), "\n") != 0 || !strings.Contains(out, "armv7l") {
		t.Errorf("turbine.out %q, want one line naming armv7l", out)
	}
}

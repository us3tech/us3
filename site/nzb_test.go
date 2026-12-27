package site_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/browsertest"
	"github.com/us3tech/us3/internal/shared/nzb"
	"github.com/us3tech/us3/internal/shared/token"
)

// The NZB page computes in the browser what pmpwrk nzb writes. This runs
// assets/js/nzb.js under node against internal/shared/nzb, the reference,
// and wants the same bytes.

type jsCase struct {
	Input        string `json:"input"`
	Group        string `json:"group"`
	WithPassword bool   `json:"withPassword"`
	Name         string `json:"name"`
}

type jsResult struct {
	XML      string `json:"xml"`
	Error    string `json:"error"`
	FileName string `json:"fileName"`
}

const jsDriver = `
let raw = '';
process.stdin.on('data', (c) => { raw += c; });
process.stdin.on('end', async () => {
  const out = [];
  for (const c of JSON.parse(raw)) {
    try {
      const link = US3NZB.parseInput(c.input);
      const t = US3NZB.parseToken(link.token);
      const r = await US3NZB.build(t, { group: c.group, withPassword: c.withPassword });
      out.push({ xml: r.xml, fileName: US3NZB.fileName(c.name || link.title, r.name.replace(/\.[^.]+$/, '')) });
    } catch (e) {
      out.push({ error: e.code || String(e) });
    }
  }
  process.stdout.write(JSON.stringify(out));
});
`

func runJS(t *testing.T, cases []jsCase) []jsResult {
	t.Helper()
	if testing.Short() {
		t.Skip("site tests do not run under -short")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	src, err := os.ReadFile(filepath.Join("assets", "js", "nzb.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "nzb-test.mjs")
	if err := os.WriteFile(script, append(src, jsDriver...), 0o644); err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(cases)
	cmd := exec.Command(node, script)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	var res []jsResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	if len(res) != len(cases) {
		t.Fatalf("%d results for %d cases", len(res), len(cases))
	}
	return res
}

func goNZB(t *testing.T, tok token.Token, group string, withPassword bool) string {
	t.Helper()
	var b bytes.Buffer
	err := nzb.Write(&b, tok, nzb.Options{Group: group, Poster: "us3 <us3@example.invalid>",
		Name: tok.ArticleName(), WithPassword: withPassword})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestNZBPageWritesWhatPmpwrkWrites(t *testing.T) {
	var toks []token.Token
	add := func(tok token.Token, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		toks = append(toks, tok)
	}
	// Edges of the segment count, a last segment of every kind, M > 1 in the
	// PAR2 geometry (above 4096 blocks), recovery 0 (no PAR2 at all) to 100.
	for _, c := range []struct {
		size     uint64
		block    uint16
		recovery uint8
	}{
		{1, 375, 10}, {383_716, 375, 10}, {383_717, 375, 10}, {383_999, 375, 0},
		{3_000_000, 375, 10}, {3_000_000, 128, 100}, {50_000_000, 1000, 1},
		{2_000_000_000, 375, 10}, {5_000_000_000, 990, 3}, {123_456_789, 700, 0},
	} {
		add(token.New(c.size, c.block, "mkv", c.recovery))
		add(token.NewV2(c.size+284, c.block, c.recovery))
	}
	add(token.New(10_000, 200, "mp4", 37))

	var cases []jsCase
	var want []string
	for i, tok := range toks {
		for _, g := range []string{"alt.binaries.test", `a&b<c>"d'e`, "tab\tand\nline", "ümlaut€😀", "ctl\x01x"} {
			pw := i%2 == 0
			if g != "alt.binaries.test" {
				pw = !pw
			}
			cases = append(cases, jsCase{Input: tok.String(), Group: g, WithPassword: pw})
			want = append(want, goNZB(t, tok, g, pw))
		}
	}
	for i, r := range runJS(t, cases) {
		if r.Error != "" {
			t.Errorf("case %d (%s): JS refused: %s", i, cases[i].Input, r.Error)
			continue
		}
		if r.XML != want[i] {
			t.Errorf("case %d (%s, group %q): NZB differs\n%s", i, cases[i].Input, cases[i].Group, firstDiff(want[i], r.XML))
		}
	}
}

func firstDiff(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return "line " + itoa(i+1) + "\nwant: " + w + "\ngot:  " + g
		}
	}
	return "(no line differs)"
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// reblob rebuilds a token from an edited blob with a correct CRC, so the
// check under test is the one that fires, not the CRC.
func reblob(b []byte) string {
	binary.LittleEndian.PutUint32(b[51:55], crc32.ChecksumIEEE(b[:51]))
	return "us3" + base64.RawURLEncoding.EncodeToString(b)
}

func TestNZBPageRefusesWhatTheTokenParserRefuses(t *testing.T) {
	good, err := token.New(3_000_000, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := token.NewV2(3_000_000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	s := good.String()
	edit := func(tok token.Token, f func(b []byte)) string {
		b := append([]byte(nil), tok.Blob...)
		f(b)
		return reblob(b)
	}
	last := s[len(s)-1]
	other := byte('A')
	if last == 'A' {
		other = 'Q'
	}
	bad := map[string]string{
		"prefix":         "US3" + s[3:],
		"base64":         s[:20] + "!" + s[21:],
		"length":         s[:len(s)-4],
		"canonical":      s[:len(s)-1] + string(rune(last^1)),
		"crc":            s[:10] + string(other) + s[11:],
		"version 3":      edit(good, func(b []byte) { b[0] = 3 }),
		"reserved":       edit(g2, func(b []byte) { b[48] = 1 }),
		"block 127":      edit(good, func(b []byte) { binary.LittleEndian.PutUint16(b[45:47], 127) }),
		"block 1001":     edit(good, func(b []byte) { binary.LittleEndian.PutUint16(b[45:47], 1001) }),
		"recovery 101":   edit(good, func(b []byte) { b[50] = 101 }),
		"extension MKV":  edit(good, func(b []byte) { copy(b[47:50], "MKV") }),
		"extension a/b":  edit(good, func(b []byte) { copy(b[47:50], "a/b") }),
		"v2 stream zero": edit(g2, func(b []byte) { binary.LittleEndian.PutUint64(b[33:41], 0) }),
	}
	var cases []jsCase
	var names []string
	for name, in := range bad {
		if name != "v2 stream zero" && name != "crc" && name != "canonical" {
			if _, err := token.ParseToken(in); err == nil {
				t.Fatalf("%s: the Go parser accepts it, the case is wrong", name)
			}
		}
		names = append(names, name)
		cases = append(cases, jsCase{Input: in, Group: "alt.binaries.test"})
	}
	for i, r := range runJS(t, cases) {
		if r.Error == "" {
			t.Errorf("%s: JS built an NZB for a token the parser refuses", names[i])
		}
	}
}

func TestNZBPageReadsLinksAndNamesTheFile(t *testing.T) {
	tok, err := token.NewV2(62_309_677, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	s := tok.String()
	derived := tok.DerivedName()
	for _, c := range []struct{ in, name, want string }{
		{"nzblnk:?t=Testordner+gro%C3%9F&h=" + s, "", "Testordner_groß.nzb"},
		{"  NZBLNK:?h=" + s + "&t=Ferien  2026", "", "Ferien_2026.nzb"},
		{"nzblnk:?t=Reisen/Berg:Tal&h=" + s + "&t=second", "", "Berg_Tal.nzb"},
		{"nzblnk:?t=100%&h=" + s, "", "100%.nzb"},
		{s, "", derived + ".nzb"},
		{s, "Mein Film", "Mein_Film.nzb"},
	} {
		r := runJS(t, []jsCase{{Input: c.in, Group: "alt.binaries.test", Name: c.name}})[0]
		if r.Error != "" || r.FileName != c.want {
			t.Errorf("%q: file name %q (error %q), want %q", c.in, r.FileName, r.Error, c.want)
		}
	}
	r := runJS(t, []jsCase{{Input: "nzblnk:?t=Film&h=ABCDEF", Group: "alt.binaries.test"}})[0]
	if r.Error != "foreign" {
		t.Errorf("classic nzblnk link: error %q, want foreign", r.Error)
	}
}

// The built page in a real browser: paste a link, get pmpwrk's NZB, no
// connection allowed, every text readable.
func TestNZBPageInTheBrowser(t *testing.T) {
	pub := buildSite(t, nil)
	if browsertest.Binary() == "" {
		t.Skip("no Chrome")
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(pub)))
	defer srv.Close()
	tok, err := token.NewV2(62_309_677, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	b := browsertest.Start(t)
	b.Open(srv.URL + "/de/nzb/")
	if !b.Truth(`document.getElementById("nzb-result").hidden`) {
		t.Error("a result shows before anything was pasted")
	}

	b.Fill("#nzb-input", "nzblnk:?t=Testordner+gro%C3%9F&h="+tok.String())
	b.WaitFor(`!document.querySelector(".nz-done").hidden`)
	if got := b.Text(`document.getElementById("nzb-xml").textContent`); got != goNZB(t, tok, "alt.binaries.test", true) {
		t.Errorf("the page's NZB is not pmpwrk's\n%s", firstDiff(goNZB(t, tok, "alt.binaries.test", true), got))
	}
	if got := b.Text(`document.getElementById("nzb-file").textContent`); got != "Testordner_groß.nzb" {
		t.Errorf("file name %q", got)
	}
	if got := b.Text(`document.getElementById("nzb-articles").textContent`); got != "163 Segmente + 23 PAR2" {
		t.Errorf("articles %q", got)
	}
	if b.Truth(`document.getElementById("nzb-pw-note").hidden`) {
		t.Error("no password note while the password is in the NZB")
	}
	if s := b.LowContrast(); s != "" {
		t.Errorf("text below 4.5:1:\n%s", s)
	}

	b.Click("#nzb-password")
	b.WaitFor(`!document.getElementById("nzb-xml").textContent.includes("password")`)
	if got := b.Text(`document.getElementById("nzb-xml").textContent`); got != goNZB(t, tok, "alt.binaries.test", false) {
		t.Error("without the password the page's NZB is not pmpwrk's")
	}
	if !b.Truth(`document.getElementById("nzb-pw-note").hidden`) {
		t.Error("password note without a password")
	}

	b.Fill("#nzb-input", tok.String()[:40])
	b.WaitFor(`!document.getElementById("nzb-error").hidden`)
	if got := b.Text(`document.getElementById("nzb-error").textContent`); !strings.Contains(got, "vollständig kopiert") {
		t.Errorf("error for a cut token: %q", got)
	}
	if !b.Truth(`document.querySelector(".nz-done").hidden`) {
		t.Error("the old NZB stays next to the error")
	}

	// The promise on the page: the browser refuses every connection.
	refused := b.Truth(`fetch("/").then(() => false, () => true)`)
	if !refused {
		t.Error("the page can still fetch")
	}
}

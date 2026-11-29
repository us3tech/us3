package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// styleOf lists, per element, the properties a split stylesheet could
// change. An auto margin resolves to a length that depends on the text's
// width, so both passes measure only once Geist has loaded (fontsLoaded).
const styleOf = `JSON.stringify([...document.querySelectorAll("body *")].map((e) => {
	const s = getComputedStyle(e);
	return [e.tagName, e.className, ...["display", "position", "color", "background-color",
		"border-top-color", "border-top-width", "border-top-style", "border-radius", "box-shadow",
		"padding-top", "padding-left", "margin-top", "margin-bottom", "margin-left",
		"font-family", "font-size", "font-weight", "letter-spacing", "text-decoration-line",
		"gap", "flex-grow", "align-items", "justify-content", "list-style-type", "opacity",
		"cursor", "outline-style", "z-index"].map((p) => s.getPropertyValue(p))].join(" | ");
}))`

// fontsLoaded holds once the stylesheet's face is in use: swapping the
// stylesheets declares it anew, and the fallback font is narrower.
const fontsLoaded = `(document.fonts.load("13px Geist"), document.fonts.check("13px Geist") && document.fonts.status === "loaded")`

// docs/shared-webui-design.md §3: ui.css comes first, turbine.css after.
// Splitting one stylesheet into two moves rules in the cascade; no element
// may look different for it, light or dark.
func TestTheSplitStylesheetsStyleEveryElementAsBefore(t *testing.T) {
	before, err := os.ReadFile(filepath.Join("testdata", "turbine-before.css"))
	if err != nil {
		t.Fatal(err)
	}
	// Inline, the font's relative url() would resolve against the page.
	old := strings.ReplaceAll(string(before), `url("fonts/`, `url("/static/fonts/`)
	f := newFixture(t, "Filme/Mountain Hike", "Sintel")
	f.opts.Quit = func() {}
	f.opts.ShowTray = func(bool) {}
	f.opts.System = &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true, Note: "A note."}}
	f.start()
	b := startBrowser(t)
	for _, scheme := range []string{"light", "dark"} {
		b.Call("Emulation.setEmulatedMedia", map[string]any{
			"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}},
		}, nil)
		for _, page := range []string{"/", "/status", "/settings", "/library/rename?path=Sintel.mkv", "/library/remove?path=Sintel.mkv"} {
			b.Open(f.srv.URL + page)
			var now, then []string
			b.WaitFor(fontsLoaded)
			json.Unmarshal([]byte(b.Text(styleOf)), &now)
			b.Eval(fmt.Sprintf(`(() => {
				for (const l of document.querySelectorAll('link[rel="stylesheet"]')) l.remove();
				const s = document.createElement("style");
				s.textContent = %q;
				document.head.append(s);
			})()`, old), nil)
			b.WaitFor(fontsLoaded)
			json.Unmarshal([]byte(b.Text(styleOf)), &then)
			if len(now) == 0 || len(now) != len(then) {
				t.Fatalf("%s (%s): %d elements now, %d with the old stylesheet", page, scheme, len(now), len(then))
			}
			for i := range now {
				if now[i] != then[i] {
					t.Errorf("%s (%s): element %d\n split: %s\nbefore: %s", page, scheme, i, now[i], then[i])
				}
			}
		}
	}
}

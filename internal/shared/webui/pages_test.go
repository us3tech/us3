package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var cardApp = fstest.MapFS{
	"t/appcards.tmpl": {Data: []byte(`{{define "cards"}}{{template "ui-card-language" (card $ "de")}}` +
		`{{template "ui-card-protection" (card $ .Data.P)}}{{template "ui-card-computer" (card $ .Data.C)}}{{end}}`)},
}

func renderCards(t *testing.T, p Protection, c Computer) string {
	t.Helper()
	u, err := New(Config{Frame: testFrame, State: state{lang: "en"}, Templates: cardApp, Patterns: []string{"t/*.tmpl"}, Static: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	pg := u.NewPage(httptest.NewRequest("GET", "/settings", nil), "settings")
	pg.Data = struct {
		P Protection
		C Computer
	}{p, c}
	w := httptest.NewRecorder()
	u.Render(w, http.StatusOK, "cards", pg)
	return w.Body.String()
}

func TestTheCardsCarryTheAppsWords(t *testing.T) {
	body := renderCards(t, Protection{Protected: true, Note: "It guards the jobs."},
		Computer{Show: true, CanTray: true, Tray: true, CanQuit: true, Switches: []Switch{
			{Name: "autostart", Label: "Start app when I log in", On: true},
			{Name: "links", Label: "Open links with app", Note: "Another program has them."},
		}})
	for _, want := range []string{
		`<option value="de" selected>Deutsch</option>`,
		`<p class="muted">It guards the jobs.</p>`, `id="current"`, `value="remove"`,
		`name="tray" checked> Show app in the menu bar or the notification area</label>`,
		"quit app with the button below",
		`name="autostart" checked> Start app when I log in</label></div>`,
		"name=\"links\"> Open links with app</label>\n    <p class=\"hint\">Another program has them.</p></div>",
		`value="save"`, `>Quit app</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the cards lack %q", want)
		}
	}
	if strings.Index(body, `name="autostart"`) > strings.Index(body, `name="links"`) {
		t.Error("the switches are not in the app's order")
	}
}

func TestTheComputerCardShowsOnlyWhatIsThere(t *testing.T) {
	if body := renderCards(t, Protection{}, Computer{}); strings.Contains(body, `id="desktop"`) {
		t.Error("a card without Show")
	}
	body := renderCards(t, Protection{Note: "Anyone can."}, Computer{Show: true, CanQuit: true})
	if strings.Contains(body, `value="save"`) || strings.Contains(body, `name="tray"`) {
		t.Error("a Save button or tray switch on a card with only Quit")
	}
	if strings.Contains(body, `id="current"`) || !strings.Contains(body, `value="set"`) {
		t.Error("without a password the card asks for the current one or offers no Set")
	}
}

func TestTheComputerCardOffersTheTestNotification(t *testing.T) {
	if body := renderCards(t, Protection{}, Computer{Show: true, CanQuit: true}); strings.Contains(body, `value="notify"`) {
		t.Error("a notify button without CanNotify")
	}
	body := renderCards(t, Protection{}, Computer{Show: true, CanNotify: true})
	if !strings.Contains(body, `value="notify" type="submit">Test notification</button>`) {
		t.Errorf("no notify button in %s", body)
	}
}

func TestTheLoginPageKeepsOnlyAnInsideNext(t *testing.T) {
	u := testUI(t, state{protected: true})
	w := httptest.NewRecorder()
	u.LoginPage(w, httptest.NewRequest("GET", "/login?next=//evil.example/", nil))
	if !strings.Contains(w.Body.String(), `name="next" value="/"`) {
		t.Error("an outside next reached the form")
	}
	w = httptest.NewRecorder()
	u.LoginFailed(w, httptest.NewRequest("POST", "/login", nil), "/status")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `data-error="password"`) ||
		!strings.Contains(w.Body.String(), `name="next" value="/status"`) {
		t.Errorf("failed login: %d", w.Code)
	}
}

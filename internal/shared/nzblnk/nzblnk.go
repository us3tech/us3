// Package nzblnk reads and writes the nzblnk: links US3 hands out (Spec
// §11): a title and a token. turbine files them in its library, pmpwrk
// hands them out for a finished upload (docs/pumpwerk-ui-design.md §5).
package nzblnk

import (
	"errors"
	"net/url"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/token"
)

// Link is one US3 entry as it travels: a title and a token.
type Link struct {
	Title string
	Token token.Token
}

// foreignError marks a well-formed nzblnk: link that belongs to a classic
// downloader. Stage B hands those on to the previous handler.
type foreignError struct{ cause error }

func (e foreignError) Error() string {
	if e.cause == nil {
		return i18n.T("link carries no US3 token")
	}
	return i18n.Tf("link carries no US3 token: %v", e.cause)
}

// IsForeign reports whether err says the link is NZBLNK but not US3.
func IsForeign(err error) bool {
	var f foreignError
	return errors.As(err, &f)
}

// ParseLink reads a link per Spec §11. Its errors never quote the input: the
// token in it yields the password.
//
// The link is taken apart by hand rather than by net/url: titles are edited
// by hand, and a literal "#" would become a fragment and cut off h, a ";" or
// a stray "%" would make url.ParseQuery drop the title.
func ParseLink(s string) (Link, error) {
	s = strings.TrimSpace(s)
	const scheme = "nzblnk:"
	if len(s) < len(scheme) || !strings.EqualFold(s[:len(scheme)], scheme) {
		return Link{}, errors.New(i18n.T("not an nzblnk: link"))
	}
	q := query(s[len(scheme):])
	h := q["h"]
	if !strings.HasPrefix(h, "us3") {
		return Link{}, foreignError{}
	}
	tok, err := token.ParseToken(h)
	if err != nil {
		return Link{}, foreignError{cause: err}
	}
	l := Link{Title: q["t"], Token: tok}
	if len(levels(l.Title)) == 0 {
		return Link{}, errors.New(i18n.T("link has no title"))
	}
	return l, nil
}

// query reads the parameters after the first "?", split at "&" only. The
// first occurrence of a key wins. Spec §11.1: a malformed parameter must not
// cost the link, so a value that does not unescape is kept as written.
func query(rest string) map[string]string {
	q := map[string]string{}
	_, raw, ok := strings.Cut(rest, "?")
	if !ok {
		return q
	}
	for _, pair := range strings.Split(raw, "&") {
		k, v, _ := strings.Cut(pair, "=")
		if key, err := url.QueryUnescape(k); err == nil {
			k = key
		}
		if val, err := url.QueryUnescape(v); err == nil {
			v = val
		}
		if _, seen := q[k]; !seen {
			q[k] = v
		}
	}
	return q
}

func (l Link) String() string {
	return "nzblnk:?t=" + url.QueryEscape(l.Title) + "&h=" + l.Token.String()
}

// Path is where the entry sits in the library: the title unchanged, split
// at "/", with the extension from the token (Spec §11.3). A version 2 entry
// is a folder and gets none (Spec §13.8). Empty for a title with no usable
// level. Only valid for a link that ParseLink accepted.
func (l Link) Path() string {
	lv := levels(l.Title)
	if len(lv) == 0 {
		return ""
	}
	if l.Token.Version != 2 {
		lv[len(lv)-1] += "." + l.Token.Extension
	}
	return strings.Join(lv, "/")
}

func levels(title string) []string {
	var out []string
	for _, lv := range strings.Split(title, "/") {
		if lv == "" || lv == "." || lv == ".." {
			continue
		}
		out = append(out, strings.Map(safeRune, lv))
	}
	return out
}

// safeRune replaces what Windows refuses in a file name — the strictest of
// the three systems, so a name that works there works everywhere.
func safeRune(r rune) rune {
	if r < 0x20 || strings.ContainsRune(`\:*?"<>|`, r) {
		return '_'
	}
	return r
}

package config

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

type handEdited struct{}

func (handEdited) Error() string {
	return i18n.T("pmpwrk.conf was changed by hand — restart pmpwrk to use it.")
}

// ErrHandEdited: the file is no longer what was loaded. Hand edits win —
// nothing is written (docs/pumpwerk-ui-design.md §3).
var ErrHandEdited error = handEdited{}

// Reason is why Save refused a value.
type Reason int

const (
	Malformed    Reason = iota // a number or a choice that does not read
	OutOfRange                 // Min..Max
	Empty                      // the key needs a value
	Control                    // a line break would start a key of its own
	Placeholder                // ${…} would be resolved at the next load
	Comment                    // a # after a space, or first, starts a comment
	Locked                     // written with ${…}: only the file changes it
	SameAsSource               // DoneDir equal to InDir
)

// Invalid names the key Save refused and why; the page words it in the
// viewer's language with the same catalog keys as Error.
type Invalid struct {
	Key      string
	Reason   Reason
	Min, Max int
}

func (e *Invalid) Error() string { return e.Text(i18n.Lang(), e.Key) }

// Text words the refusal in lang; subject stands for the key, so a page can
// name the field by its label.
func (e *Invalid) Text(lang, subject string) string {
	switch e.Reason {
	case OutOfRange:
		return i18n.TfIn(lang, "%s must be between %d and %d.", subject, e.Min, e.Max)
	case Empty:
		return i18n.TfIn(lang, "%s cannot be empty.", subject)
	case Control:
		return i18n.TfIn(lang, "%s contains a line break or another control character.", subject)
	case Placeholder:
		return i18n.TfIn(lang, "%s cannot hold ${…} here; such a value is written in pmpwrk.conf.", subject)
	case Comment:
		return i18n.TfIn(lang, "%s cannot hold a # first or after a space; pmpwrk.conf would read the rest as a comment.", subject)
	case Locked:
		return i18n.TfIn(lang, "%s is set in pmpwrk.conf and cannot be changed here.", subject)
	case SameAsSource:
		return i18n.TfIn(lang, "%s must differ from the source directory.", subject)
	}
	return i18n.TfIn(lang, "%s has a value pmpwrk cannot read.", subject)
}

var ranges = map[string][2]int{
	"Server.Port":             {1, 65535},
	"Server.Connections":      {1, 100},
	"Second.Port":             {1, 65535},
	"Second.Connections":      {1, 100},
	"Second.GraceHours":       {1, 8760},
	"Watch.SettleSeconds":     {0, 86400},
	"Aftercare.IntervalHours": {0, 8760},
	"Aftercare.MaxReposts":    {0, 100},
	"Upload.Format":           {1, 2},
}

var required = []string{"Server.PostHost", "Server.ReadHost", "Upload.Group", "Api.Token"}

func check(key, value string) error {
	for i := 0; i < len(value); i++ {
		if c := value[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return &Invalid{Key: key, Reason: Control}
		}
	}
	if strings.Contains(value, "${") {
		return &Invalid{Key: key, Reason: Placeholder}
	}
	// Load reads " = value", so the value is checked as it would stand
	// there: a leading # is a comment as much as one after a space.
	if s := " " + value; stripComment(s) != s {
		return &Invalid{Key: key, Reason: Comment}
	}
	if value == "" && slices.Contains(required, key) {
		return &Invalid{Key: key, Reason: Empty}
	}
	if r, ok := ranges[key]; ok {
		if n, err := strconv.Atoi(value); err != nil || n < r[0] || n > r[1] {
			return &Invalid{Key: key, Reason: OutOfRange, Min: r[0], Max: r[1]}
		}
	}
	if err := Defaults().set(key, value); err != nil {
		return &Invalid{Key: key, Reason: Malformed}
	}
	return nil
}

// Save writes changes into c's file and returns the configuration as it
// now stands there (docs/pumpwerk-ui-design.md §3). Each changed key's
// value goes on the line Load reads it from; everything else — comments,
// alignment, order, line endings — stays as it was, and a key the file
// lacks is appended. Every value is checked first, a locked one refused,
// and nothing is written over a file that changed since c was loaded.
func Save(c *Config, changes map[string]string) (*Config, error) {
	clean := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		value := strings.TrimSpace(changes[key])
		// A key handed back as it stands is no change: its line keeps its bytes.
		if raw, ok := c.raw[key]; ok {
			if raw == value {
				continue
			}
		}
		if _, locked := c.Locked(key); locked {
			return nil, &Invalid{Key: key, Reason: Locked}
		}
		if err := check(key, value); err != nil {
			return nil, err
		}
		clean[key] = value
	}
	content := rewrite(c.loaded, clean)
	next, err := parse(c.Path, content)
	if err != nil {
		return nil, err
	}
	if next.InDir != "" && sameDir(next.InDir, next.DoneDir) {
		return nil, &Invalid{Key: "DoneDir", Reason: SameAsSource}
	}
	unchanged := func() bool {
		now, err := os.ReadFile(c.Path)
		return err == nil && bytes.Equal(now, c.loaded)
	}
	if !unchanged() {
		return nil, ErrHandEdited
	}
	moved, err := appfile.WriteAtomicIf(c.Path, content, unchanged)
	if err != nil {
		return nil, err
	}
	if !moved {
		return nil, ErrHandEdited
	}
	return next, nil
}

// sameDir is the same directory, also under another name: a link to it, or
// another case of its name on a volume that ignores case.
func sameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

// rewrite puts each change on the last line of its key — the one Load
// keeps — and appends the keys the file lacks, sorted. An appended key
// stands after every ${…} that could have named it; the page appends only
// keys nothing derives from.
func rewrite(data []byte, changes map[string]string) []byte {
	eol := "\n"
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		eol = "\r\n"
	}
	lines := strings.SplitAfter(string(data), "\n")
	last := map[string]int{}
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if key, _, ok := strings.Cut(s, "="); ok {
			last[strings.TrimSpace(key)] = i
		}
	}
	var missing []string
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		if i, ok := last[key]; ok {
			lines[i] = withValue(lines[i], changes[key])
		} else {
			missing = append(missing, key)
		}
	}
	out := strings.Join(lines, "")
	if len(missing) > 0 && out != "" && !strings.HasSuffix(out, "\n") {
		out += eol
	}
	for _, key := range missing {
		out += key + " = " + changes[key] + eol
	}
	return []byte(out)
}

// withValue replaces the value on one "Key = value  # comment" line and
// keeps the key, the spacing on both sides and the comment.
func withValue(line, value string) string {
	body, end := line, ""
	switch {
	case strings.HasSuffix(line, "\r\n"):
		body, end = line[:len(line)-2], "\r\n"
	case strings.HasSuffix(line, "\n"):
		body, end = line[:len(line)-1], "\n"
	}
	eq := strings.Index(body, "=")
	head, after := body[:eq+1], body[eq+1:]
	old := stripComment(after)
	comment := after[len(old):]
	core := strings.TrimSpace(old)
	lead, gap := old, ""
	if core != "" {
		at := strings.Index(old, core)
		lead, gap = old[:at], old[at+len(core):]
	}
	if lead == "" && value != "" {
		lead = " "
	}
	if comment != "" && gap == "" && !strings.HasSuffix(lead, " ") {
		gap = " "
	}
	if comment != "" && gap == "" && core == "" && value != "" {
		gap = " "
	}
	return head + lead + value + gap + comment + end
}

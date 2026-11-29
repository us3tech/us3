package handler

import (
	"errors"
	"strings"

	"github.com/us3tech/us3/internal/shared/desktop"
)

// win claims a scheme in the user's registry classes. Windows puts the link
// into argv as %1 — the uncomplicated case, but not checkable on the
// machine this was written on.
type win struct {
	run   runner
	start starter
}

func (w win) Current(scheme string) (string, error) {
	// HKCR merges machine and user: the handler Windows would pick.
	out, err := w.run("reg", "query", `HKCR\`+scheme+`\shell\open\command`, "/ve")
	if err != nil {
		// reg.exe exits 1 for a missing key and for any other failure alike.
		return "", nil
	}
	return regDefault(out), nil
}

// regDefault picks the value out of reg query. The name column is
// localised — "(Default)", "(Standard)" — so the type column is the anchor.
func regDefault(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		for _, typ := range []string{" REG_EXPAND_SZ ", " REG_SZ "} {
			if _, v, ok := strings.Cut(line, typ); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// Own goes by executable and verb, not by path: after the binary moved, the
// old registration is still turbine's, and remembering it as the
// predecessor would forward every classic link to turbine itself.
func (w win) Own(name string) bool {
	args := splitWinCommandLine(name)
	if len(args) < 2 || args[1] != "open" {
		return false
	}
	exe := args[0][strings.LastIndexAny(args[0], `\/`)+1:]
	return strings.EqualFold(exe, "turbine.exe")
}

func (w win) Claim(scheme string, command []string) error {
	return w.writeClass(scheme, winCommandLine(command)+` "%1"`)
}

// writeClass writes the three keys a scheme needs under HKCU\Software\
// Classes: Claim's own command line, or a predecessor's on Release.
func (w win) writeClass(scheme, commandLine string) error {
	key := `HKCU\Software\Classes\` + scheme
	for _, args := range [][]string{
		{"add", key, "/ve", "/d", "URL:" + scheme, "/f"},
		{"add", key, "/v", "URL Protocol", "/d", "", "/f"},
		{"add", key + `\shell\open\command`, "/ve", "/d", commandLine, "/f"},
	} {
		if _, err := w.run("reg", args...); err != nil {
			return err
		}
	}
	return nil
}

// Release deletes turbine's own key first: HKCR merges machine and user, and
// HKLM's entry for the predecessor — if it has one there — reappears on its
// own once turbine's HKCU key is gone, so writing it again would be
// pointless (not wrong, just noise the registry does not need).
func (w win) Release(scheme, previous string) error {
	if _, err := w.run("reg", "delete", `HKCU\Software\Classes\`+scheme, "/f"); err != nil {
		return err
	}
	if previous == "" {
		return nil
	}
	if cur, _ := w.Current(scheme); cur == previous {
		return nil
	}
	return w.writeClass(scheme, previous)
}

func (w win) Forward(previous, link string) error {
	var args []string
	used := false
	for _, a := range splitWinCommandLine(previous) {
		if a == "%*" {
			continue
		}
		b := strings.NewReplacer("%1", link, "%L", link, "%l", link).Replace(a)
		used = used || b != a
		args = append(args, b)
	}
	if len(args) == 0 {
		return errors.New("empty command line")
	}
	if !used {
		args = append(args, link)
	}
	return w.start(args[0], args[1:]...)
}

// AppID is turbine's AppUserModelID; cmd/turbine registers it before the
// first notification (docs/release-design.md §3.5).
const AppID = "us3.turbine"

func (w win) Notify(title, message string) error {
	_, err := w.run("powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePS(desktop.ToastScript(AppID, title, message)))
	return err
}

func psQuote(s string) string { return desktop.PSQuote(s) }

func encodePS(script string) string { return desktop.EncodePS(script) }

func winCommandLine(args []string) string { return desktop.WinCommandLine(args) }

// splitWinCommandLine is the inverse of desktop.WinCommandLine, and reads
// what other programs wrote into the registry.
func splitWinCommandLine(s string) []string {
	var (
		args    []string
		b       strings.Builder
		inQuote bool
		have    bool
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			j := i
			for j < len(s) && s[j] == '\\' {
				j++
			}
			n := j - i
			if j < len(s) && s[j] == '"' {
				b.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					b.WriteByte('"')
					i = j
				} else {
					i = j - 1
				}
			} else {
				b.WriteString(strings.Repeat(`\`, n))
				i = j - 1
			}
			have = true
		case c == '"':
			inQuote = !inQuote
			have = true
		case (c == ' ' || c == '\t') && !inQuote:
			if have {
				args = append(args, b.String())
				b.Reset()
				have = false
			}
		default:
			b.WriteByte(c)
			have = true
		}
	}
	if have {
		args = append(args, b.String())
	}
	return args
}

package handler

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// xdg claims a scheme on a freedesktop system with a .desktop file. The
// link arrives as %u in argv — not checkable on the machine this was
// written on.
type xdg struct {
	run      runner
	start    starter
	dataHome string   // where turbine's .desktop file goes
	dataDirs []string // where other programs' .desktop files are found
}

func desktopID(scheme string) string { return "turbine-" + scheme + ".desktop" }

func (x xdg) Current(scheme string) (string, error) {
	out, err := x.run("xdg-mime", "query", "default", "x-scheme-handler/"+scheme)
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrUnsupported
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (x xdg) Own(name string) bool {
	return strings.HasPrefix(name, "turbine-") && strings.HasSuffix(name, ".desktop")
}

func (x xdg) Claim(scheme string, command []string) error {
	dir := filepath.Join(x.dataHome, "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=turbine\nNoDisplay=true\n" +
		"Exec=" + desktopExec(command) + " %u\n" +
		"MimeType=x-scheme-handler/" + scheme + ";\n"
	if err := os.WriteFile(filepath.Join(dir, desktopID(scheme)), []byte(entry), 0o644); err != nil {
		return err
	}
	// Optional: without it some desktops see the file only after the next
	// login, and xdg-mime below works either way.
	x.run("update-desktop-database", dir)
	_, err := x.run("xdg-mime", "default", desktopID(scheme), "x-scheme-handler/"+scheme)
	if errors.Is(err, exec.ErrNotFound) {
		return ErrUnsupported
	}
	return err
}

// Release removes turbine's .desktop file regardless: xdg-mime has no
// "unset", so a predecessor is the only way to make the scheme point
// elsewhere, but the file must go either way or a later Claim would find a
// stale entry pointing at a scheme nothing else expects.
func (x xdg) Release(scheme, previous string) error {
	if previous != "" {
		if _, err := x.run("xdg-mime", "default", previous, "x-scheme-handler/"+scheme); err != nil {
			return err
		}
	}
	err := os.Remove(filepath.Join(x.dataHome, "applications", desktopID(scheme)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (x xdg) Forward(previous, link string) error {
	for _, d := range append([]string{x.dataHome}, x.dataDirs...) {
		data, err := os.ReadFile(filepath.Join(d, "applications", previous))
		if err != nil {
			continue
		}
		v, ok := desktopKey(data, "Exec")
		if !ok {
			break
		}
		args := expandDesktop(desktopSplit(v), link)
		// An empty Exec, or one that is only a field code, leaves the link
		// as the program: started, it would fail and quote the link.
		if args[0] == link {
			break
		}
		return x.start(args[0], args[1:]...)
	}
	return errors.New(i18n.Tf("The handler %s has no Exec line turbine could find.", previous))
}

func (x xdg) Notify(title, message string) error {
	_, err := x.run("notify-send", "--", title, message)
	return err
}

func desktopExec(command []string) string { return desktop.EntryExec(command) }

// desktopSplit undoes the string escapes first, then the quoting rule.
func desktopSplit(value string) []string {
	s := strings.NewReplacer(`\\`, `\`, `\s`, " ", `\n`, "\n", `\t`, "\t", `\r`, "\r").Replace(value)
	var (
		args    []string
		b       strings.Builder
		inQuote bool
		have    bool
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(s) && strings.IndexByte("\"`$\\", s[i+1]) >= 0:
			i++
			b.WriteByte(s[i])
		case c == '"':
			inQuote = !inQuote
			have = true
		case !inQuote && (c == ' ' || c == '\t'):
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

// expandDesktop fills in the field codes. A command without %u, %U, %f or
// %F gets the link appended.
func expandDesktop(args []string, link string) []string {
	var out []string
	used := false
	for _, a := range args {
		switch a {
		case "%u", "%U", "%f", "%F":
			out = append(out, link)
			used = true
			continue
		case "%i", "%c", "%k":
			continue
		}
		var b strings.Builder
		for i := 0; i < len(a); i++ {
			if a[i] != '%' || i+1 == len(a) {
				b.WriteByte(a[i])
				continue
			}
			i++
			if a[i] == '%' {
				b.WriteByte('%')
			}
		}
		out = append(out, b.String())
	}
	if !used {
		out = append(out, link)
	}
	return out
}

// desktopKey reads key from the [Desktop Entry] group; actions have their
// own Exec lines, which are not the handler's.
func desktopKey(data []byte, key string) (string, bool) {
	group := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			group = line
			continue
		}
		if group != "[Desktop Entry]" {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

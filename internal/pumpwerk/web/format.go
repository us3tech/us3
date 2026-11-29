package web

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func decimal(lang string, f float64, places int) string {
	s := fmt.Sprintf("%.*f", places, f)
	if lang == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// size is a file size as the pages show it: 6.2 GB, 812.4 MB, 900 kB.
func size(lang string, n int64) string {
	switch {
	case n >= 1e9:
		return decimal(lang, float64(n)/1e9, 1) + " GB"
	case n >= 1e6:
		return decimal(lang, float64(n)/1e6, 1) + " MB"
	}
	return decimal(lang, float64(n)/1e3, 0) + " kB"
}

// grouped writes a count with thousands separators: 18,420 / 18.420.
func grouped(lang string, n int) string {
	s, sep := strconv.Itoa(n), ","
	if lang == "de" {
		sep = "."
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + sep + s[i:]
	}
	return s
}

func percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}
	return min(100, part*100/whole)
}

// title is what a link calls an upload: the source's name without its
// extension (US3 spec §11.1, §11.3).
func title(source string) string {
	base := filepath.Base(source)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (s *Server) when(t time.Time) string { return t.In(s.o.Location).Format("2006-01-02 15:04") }

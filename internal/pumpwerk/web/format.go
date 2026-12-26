package web

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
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

// amount is a row's size; a folder's adds how many files it holds.
func amount(lang string, n int64, folder bool, files int) string {
	switch {
	case !folder || files == 0:
		return size(lang, n)
	case files == 1:
		return i18n.TfIn(lang, "%s · one file", size(lang, n))
	}
	return i18n.TfIn(lang, "%s · %d files", size(lang, n), files)
}

func (s *Server) when(t time.Time) string { return t.In(s.o.Location).Format("2006-01-02 15:04") }

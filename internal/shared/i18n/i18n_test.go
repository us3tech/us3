package i18n

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestFallsBackToEnglish(t *testing.T) {
	SetLang("en")
	if got := T("no such article"); got != "no such article" {
		t.Errorf("T = %q, want the source string", got)
	}
	SetLang("de")
	if got := T("a message nobody translated"); got != "a message nobody translated" {
		t.Errorf("T = %q, want the source string as fallback", got)
	}
}

func TestTranslates(t *testing.T) {
	SetLang("de")
	if got := T("token missing"); got != "Token fehlt" {
		t.Errorf("T = %q, want %q", got, "Token fehlt")
	}
	SetLang("en")
	if got := T("token missing"); got != "token missing" {
		t.Errorf("T = %q, want the English source", got)
	}
}

func TestTf(t *testing.T) {
	SetLang("de")
	got := Tf("nBlocks %d exceeds the PAR2 limit %d", 40000, 32768)
	if !strings.Contains(got, "40000") || !strings.Contains(got, "32768") {
		t.Errorf("Tf = %q, lost its arguments", got)
	}
	if got == "nBlocks 40000 exceeds the PAR2 limit 32768" {
		t.Errorf("Tf = %q, was not translated", got)
	}
}

func TestLangFromEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name, lcAll, lcMsg, lang, us3, want string
	}{
		{"nothing set", "", "", "", "", "en"},
		{"LANG german", "", "", "de_DE.UTF-8", "", "de"},
		{"LANG english", "", "", "en_US.UTF-8", "", "en"},
		{"LC_ALL wins over LANG", "de_DE.UTF-8", "", "en_US.UTF-8", "", "de"},
		{"LC_MESSAGES wins over LANG", "", "de_DE.UTF-8", "en_US.UTF-8", "", "de"},
		{"US3_LANG wins over everything", "en_US.UTF-8", "en_US.UTF-8", "en_US.UTF-8", "de", "de"},
		{"C locale is english", "", "", "C", "", "en"},
		{"POSIX locale is english", "", "", "POSIX", "", "en"},
		{"unknown language falls back", "", "", "fr_FR.UTF-8", "", "en"},
		{"bare tag without region", "", "", "de", "", "de"},
	} {
		t.Setenv("LC_ALL", tc.lcAll)
		t.Setenv("LC_MESSAGES", tc.lcMsg)
		t.Setenv("LANG", tc.lang)
		t.Setenv("US3_LANG", tc.us3)
		if got := detect(); got != tc.want {
			t.Errorf("%s: detect = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// verbPattern matches a format verb: %, flags/width/precision, an optional
// explicit argument index, then the verb letter. Go allows the index only
// immediately before the letter: %.2[2]f is valid, %[2].2f is not.
var verbPattern = regexp.MustCompile(`%([-+# 0-9.*]*)(?:\[(\d+)\])?([a-zA-Z%])`)

type verb struct {
	index  int // -1 when no explicit index was given
	letter string
	star   bool // width or precision taken from an argument
}

func parseVerbs(s string) []verb {
	var out []verb
	for _, m := range verbPattern.FindAllStringSubmatch(s, -1) {
		if m[3] == "%" {
			continue // literal %%
		}
		v := verb{index: -1, letter: m[3], star: strings.Contains(m[1], "*")}
		if m[2] != "" {
			v.index, _ = strconv.Atoi(m[2])
		}
		out = append(out, v)
	}
	return out
}

// checkVerbs reports why a translation's format verbs do not match its key.
// Empty result means they do.
//
// Verbs of the same type cannot be told apart by type alone, so a reordered
// translation would otherwise slip through unnoticed; when the key repeats a
// type, the translation is required to bind its arguments with explicit
// indices instead.
func checkVerbs(key, translation string) []string {
	var problems []string
	want, got := parseVerbs(key), parseVerbs(translation)

	for _, v := range want {
		if v.star {
			problems = append(problems, "the key uses * width or precision; "+
				"a catalog message must not take its width from an argument")
			break
		}
	}
	for _, v := range got {
		if v.star {
			problems = append(problems, "the translation uses * width or precision")
			break
		}
	}
	if len(problems) > 0 {
		return problems
	}

	for _, v := range want {
		if v.index >= 0 {
			problems = append(problems, "the key must not use indexed verbs")
			break
		}
	}
	if len(want) != len(got) {
		return append(problems, fmt.Sprintf("key has %d verbs, translation has %d",
			len(want), len(got)))
	}
	if len(want) == 0 {
		return problems
	}

	if repeatsAType(want) {
		for _, v := range got {
			if v.index < 0 {
				problems = append(problems, "the key repeats a verb type, so the "+
					"translation must bind its arguments explicitly (%[1]s, %[2]s, ...)")
				break
			}
		}
	}

	indexed, positional := 0, 0
	for _, v := range got {
		if v.index < 0 {
			positional++
		} else {
			indexed++
		}
	}
	if indexed > 0 && positional > 0 {
		return append(problems, "the translation mixes indexed and positional verbs; "+
			"index all of them or none")
	}

	if indexed == 0 {
		for i := range want {
			if want[i].letter != got[i].letter {
				problems = append(problems, fmt.Sprintf(
					"verb %d is %%%s in the key, %%%s in the translation",
					i+1, want[i].letter, got[i].letter))
			}
		}
		return problems
	}

	seen := map[int]bool{}
	for _, v := range got {
		if v.index < 1 || v.index > len(want) {
			problems = append(problems, fmt.Sprintf("translation refers to argument %d, key has %d",
				v.index, len(want)))
			continue
		}
		if seen[v.index] {
			problems = append(problems, fmt.Sprintf("translation uses argument %d twice", v.index))
		}
		seen[v.index] = true
		if w := want[v.index-1].letter; w != v.letter {
			problems = append(problems, fmt.Sprintf("argument %d is %%%s in the key, %%%s in the translation",
				v.index, w, v.letter))
		}
	}
	for i := 1; i <= len(want); i++ {
		if !seen[i] {
			problems = append(problems, fmt.Sprintf("translation never uses argument %d", i))
		}
	}
	return problems
}

func repeatsAType(vs []verb) bool {
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.letter] {
			return true
		}
		seen[v.letter] = true
	}
	return false
}

// Every catalog entry must carry the same format verbs as its key, correctly
// bound. A mismatch produces %!d(MISSING) at the user, and only in the
// translated language — which is exactly where nobody looks.
func TestCatalogVerbsMatchTheirKeys(t *testing.T) {
	for key, translation := range catalogDE {
		for _, p := range checkVerbs(key, translation) {
			t.Errorf("%q: %s\n  de: %s", key, p, translation)
		}
	}
}

func TestVerbCheckCatchesMistakes(t *testing.T) {
	for _, tc := range []struct {
		name, key, de string
		wantProblem   bool
	}{
		{"identical", "%d files", "%d Dateien", false},
		{"swapped same type", "%d segments, %d articles", "%d Artikel, %d Segmente", true},
		{"swapped but indexed", "%d segments, %d articles", "%[2]d Artikel, %[1]d Segmente", false},
		{"reordered mixed types", "%s uploaded %d bytes", "%[2]d Bytes von %[1]s", false},
		{"mixes indexed and positional", "%s uploaded %d bytes", "%s hochgeladen, %[1]d Bytes", true},
		{"mixes the other way", "%s uploaded %d bytes", "%[1]s hochgeladen, %d Bytes", true},
		{"explicit index zero", "%d files", "%[0]d Dateien", true},
		{"index zero among others", "%s uploaded %d bytes", "%[0]s hochgeladen, %[2]d Bytes", true},
		{"indexed with precision", "%.2f total, %.2f used", "%.2[2]f benutzt, %.2[1]f gesamt", false},
		{"star width in the key", "%*d done", "%d fertig", true},
		{"star width in the translation", "%d done", "%*d fertig", true},
		{"star precision", "%.*f done", "%.*f fertig", true},
		{"dropped verb", "%s took %d s", "%s ist fertig", true},
		{"added verb", "%s done", "%s in %d s fertig", true},
		{"wrong type", "%d files", "%s Dateien", true},
		{"index out of range", "%d files", "%[2]d Dateien", true},
		{"literal percent ignored", "100%% done: %d", "100%% fertig: %d", false},
		{"no verbs at all", "token missing", "Token fehlt", false},
	} {
		problems := checkVerbs(tc.key, tc.de)
		if got := len(problems) > 0; got != tc.wantProblem {
			t.Errorf("%s: problems=%v, want a problem: %v", tc.name, problems, tc.wantProblem)
		}
	}
}

func TestCatalogHasNoEmptyEntries(t *testing.T) {
	for key, translation := range catalogDE {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(translation) == "" {
			t.Errorf("empty catalog entry: %q -> %q", key, translation)
		}
	}
}

func TestTInIgnoresTheProcessLanguage(t *testing.T) {
	SetLang("en")
	t.Cleanup(func() { SetLang("") })
	key := anyCatalogKey(t)
	if got := TIn("de", key); got != catalogDE[key] {
		t.Errorf("TIn(de) = %q, want the German entry", got)
	}
	if got := TIn("en", key); got != key {
		t.Errorf("TIn(en) = %q, want the key", got)
	}
	if got := TIn("xx", key); got != key {
		t.Errorf("TIn(xx) = %q, want the key as fallback", got)
	}
}

func anyCatalogKey(t *testing.T) string {
	for k := range catalogDE {
		return k
	}
	t.Fatal("empty catalog")
	return ""
}

func TestNegotiate(t *testing.T) {
	for header, want := range map[string]string{
		"":                           "en",
		"de-DE,de;q=0.9,en;q=0.8":    "de",
		"de":                         "de",
		"en-US,en;q=0.9,de;q=0.8":    "en",
		"fr-FR,fr;q=0.9,de;q=0.8":    "de",
		"fr-FR,fr;q=0.9":             "en",
		"DE-at":                      "de",
		"*":                          "en",
		" de-CH ; q=0.7 , en;q=0.1 ": "de",
	} {
		if got := Negotiate(header); got != want {
			t.Errorf("Negotiate(%q) = %q, want %q", header, got, want)
		}
	}
}

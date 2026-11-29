// Package i18n renders user-facing messages in the operator's language.
//
// English is both the map key and the fallback, so an untranslated message
// still reads correctly instead of vanishing. A daemon started without a login
// session has no locale variables at all and therefore gets English.
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

var (
	mu      sync.RWMutex
	lang    string
	catalog = map[string]map[string]string{"de": catalogDE}
)

// US3_LANG comes first so the language can be chosen independently of the
// shell's locale — on a machine set to en_US that is the only way to get
// German.
func detect() string {
	for _, key := range []string{"US3_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(key)
		if v == "" {
			continue
		}
		tag := strings.ToLower(v)
		if i := strings.IndexAny(tag, "_.@"); i >= 0 {
			tag = tag[:i]
		}
		if _, ok := catalog[tag]; ok {
			return tag
		}
		return "en"
	}
	return "en"
}

// Lang reports the active language, detecting it on first use.
func Lang() string {
	mu.RLock()
	if lang != "" {
		defer mu.RUnlock()
		return lang
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if lang == "" {
		lang = detect()
	}
	return lang
}

// SetLang overrides the detected language. An empty tag re-enables detection.
func SetLang(tag string) {
	mu.Lock()
	defer mu.Unlock()
	lang = tag
}

func T(msg string) string { return TIn(Lang(), msg) }

func Tf(msg string, a ...any) string { return fmt.Sprintf(T(msg), a...) }

// TIn is T in a given language rather than the process's: the web
// interface answers every browser in its own (docs/web-design.md §2.7).
func TIn(lang, msg string) string {
	c, ok := catalog[lang]
	if !ok {
		return msg
	}
	if translated, ok := c[msg]; ok {
		return translated
	}
	return msg
}

func TfIn(lang, msg string, a ...any) string { return fmt.Sprintf(TIn(lang, msg), a...) }

// Negotiate picks the first language of an Accept-Language header that
// has a catalog, English otherwise. The q weights are not sorted by:
// browsers already list their languages in order of preference.
func Negotiate(acceptLanguage string) string {
	for _, part := range strings.Split(acceptLanguage, ",") {
		tag, _, _ := strings.Cut(part, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		if i := strings.IndexAny(tag, "-_"); i >= 0 {
			tag = tag[:i]
		}
		if tag == "en" {
			return "en"
		}
		if _, ok := catalog[tag]; ok {
			return tag
		}
	}
	return "en"
}

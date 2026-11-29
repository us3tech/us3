package desktop

import (
	"testing"
	"unsafe"
)

// Package variables are initialised in dependency order: the
// authorization blocks must see authSignature already set.
func TestNotificationBlocksCarryClangSignatures(t *testing.T) {
	for name, c := range map[string]struct {
		b    *block
		want string
	}{
		"settings":     {settingsBlock, `v16@?0@"UNNotificationSettings"8`},
		"auth":         {authBlock, authSignature},
		"startup auth": {startupAuthBlock, authSignature},
		"add":          {addBlock, `v16@?0@"NSError"8`},
	} {
		if c.b.flags&(1<<30) == 0 {
			t.Errorf("%s: no BLOCK_HAS_SIGNATURE", name)
		}
		if got := goString(uintptr(unsafe.Pointer(c.b.descriptor.signature))); got != c.want || got == "" {
			t.Errorf("%s: signature %q, want %q", name, got, c.want)
		}
	}
}

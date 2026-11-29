package desktop

import (
	"testing"
	"unsafe"
)

func TestBlockLayoutMatchesTheClangABI(t *testing.T) {
	var b block
	if off := unsafe.Offsetof(b.invoke); off != 16 {
		t.Errorf("invoke at %d, want 16", off)
	}
	if off := unsafe.Offsetof(b.descriptor); off != 24 {
		t.Errorf("descriptor at %d, want 24", off)
	}
	var d blockDescriptor
	if off := unsafe.Offsetof(d.signature); off != 16 {
		t.Errorf("signature at %d, want 16", off)
	}
}

var echo = newGlobalBlock("Q16@?0Q8", func(self, a uintptr) uintptr { return a + 1 })

func TestAGlobalBlockCallsItsGoFunction(t *testing.T) {
	if err := loadUN(); err != nil {
		t.Skip(err)
	}
	if echo.isa == 0 || echo.flags != 1<<28|1<<30 || echo.descriptor.size != uint64(unsafe.Sizeof(block{})) {
		t.Fatalf("block header %+v", *echo)
	}
	if got := goString(uintptr(unsafe.Pointer(echo.descriptor.signature))); got != "Q16@?0Q8" {
		t.Errorf("signature %q, want Q16@?0Q8", got)
	}
	if got := callBlock(uintptr(unsafe.Pointer(echo)), 41); got != 42 {
		t.Errorf("callBlock = %d, want 42", got)
	}
}

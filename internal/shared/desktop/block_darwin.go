package desktop

import (
	"sync"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
)

// block is the Clang block literal header (Block ABI, Apple). A global
// block captures nothing, so the runtime never copies or frees it, and
// Block_copy hands it back unchanged.
type block struct {
	isa        uintptr
	flags      int32
	reserved   int32
	invoke     uintptr
	descriptor *blockDescriptor
}

// blockDescriptor without copy/dispose helpers: the signature follows size
// directly (Block ABI, BLOCK_HAS_SIGNATURE).
type blockDescriptor struct {
	reserved, size uint64
	signature      *byte
}

const (
	blockIsGlobal     = 1 << 28
	blockHasSignature = 1 << 30
)

var (
	// Package variables are initialised before loadUN can know isa; it is
	// filled into every block made so far. The slice also keeps the blocks
	// reachable, as C holds them only as bare addresses.
	blocks struct {
		sync.Mutex
		isa uintptr
		all []*block
	}
)

// newGlobalBlock wraps fn, whose first argument is the block itself.
// signature is fn's type encoding as clang emits it (e.g. `v16@?0@8`), for
// callers that build an NSMethodSignature from the block. goffi has a fixed
// table of trampolines that are never released: call this only to
// initialise package variables, never per call.
func newGlobalBlock(signature string, fn any) *block {
	sig := append([]byte(signature), 0)
	d := &blockDescriptor{size: uint64(unsafe.Sizeof(block{})), signature: &sig[0]}
	b := &block{flags: blockIsGlobal | blockHasSignature, invoke: ffi.NewCallback(fn), descriptor: d}
	blocks.Lock()
	defer blocks.Unlock()
	b.isa = blocks.isa
	blocks.all = append(blocks.all, b)
	return b
}

func setBlockIsa(isa uintptr) {
	blocks.Lock()
	defer blocks.Unlock()
	blocks.isa = isa
	for _, b := range blocks.all {
		b.isa = isa
	}
}

// callBlock invokes the block at address b, as Objective-C hands blocks
// over: the block is the invoke function's first argument.
func callBlock(b uintptr, args ...uintptr) uintptr {
	p := *(*unsafe.Pointer)(unsafe.Pointer(&b))
	invoke := *(*unsafe.Pointer)(unsafe.Add(p, unsafe.Offsetof(block{}.invoke)))
	return call(invoke, append([]uintptr{b}, args...)...)
}

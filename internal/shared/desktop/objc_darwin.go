package desktop

import (
	"errors"
	"log/slog"
	"runtime"
	"sync"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
)

// A handful of Objective-C runtime calls through goffi, without cgo —
// the way systray reaches AppKit (docs/spike-systray.md).
var objc struct {
	once                                                            sync.Once
	err                                                             error
	getClass, msgSend, selRegister, allocClass, addMethod, register unsafe.Pointer
	getProtocol, addProtocol, poolPush, poolPop                     unsafe.Pointer
}

func loadObjC() error {
	objc.once.Do(func() {
		lib, err := ffi.LoadLibrary("/usr/lib/libobjc.A.dylib")
		if err != nil {
			objc.err = err
			return
		}
		if _, err := ffi.LoadLibrary("/System/Library/Frameworks/AppKit.framework/AppKit"); err != nil {
			objc.err = err
			return
		}
		for _, s := range []struct {
			dst  *unsafe.Pointer
			name string
		}{
			{&objc.getClass, "objc_getClass"}, {&objc.msgSend, "objc_msgSend"},
			{&objc.selRegister, "sel_registerName"}, {&objc.allocClass, "objc_allocateClassPair"},
			{&objc.addMethod, "class_addMethod"}, {&objc.register, "objc_registerClassPair"},
			{&objc.getProtocol, "objc_getProtocol"}, {&objc.addProtocol, "class_addProtocol"},
			{&objc.poolPush, "objc_autoreleasePoolPush"}, {&objc.poolPop, "objc_autoreleasePoolPop"},
		} {
			if *s.dst, err = ffi.GetSymbol(lib, s.name); err != nil {
				objc.err = err
				return
			}
		}
	})
	return objc.err
}

var un struct {
	once sync.Once
	err  error
}

// loadUN loads UserNotifications on top of loadObjC. _NSConcreteGlobalBlock
// is a data symbol: its address is the isa of every global block.
func loadUN() error {
	un.once.Do(func() {
		if un.err = loadObjC(); un.err != nil {
			return
		}
		if _, un.err = ffi.LoadLibrary("/System/Library/Frameworks/UserNotifications.framework/UserNotifications"); un.err != nil {
			return
		}
		sys, err := ffi.LoadLibrary("/usr/lib/libSystem.B.dylib")
		if err != nil {
			un.err = err
			return
		}
		isa, err := ffi.GetSymbol(sys, "_NSConcreteGlobalBlock")
		if err != nil {
			un.err = err
			return
		}
		setBlockIsa(uintptr(isa))
	})
	return un.err
}

// call invokes a C function whose arguments and result are pointer-sized.
func call(fn unsafe.Pointer, args ...uintptr) uintptr {
	argTypes := make([]*types.TypeDescriptor, len(args))
	ptrs := make([]unsafe.Pointer, len(args))
	for i := range args {
		argTypes[i] = types.PointerTypeDescriptor
		ptrs[i] = unsafe.Pointer(&args[i])
	}
	cif := &types.CallInterface{}
	if err := ffi.PrepareCallInterface(cif, types.DefaultCall, types.PointerTypeDescriptor, argTypes); err != nil {
		panic(err) // only for an argument count goffi cannot describe
	}
	var r uintptr
	if _, err := ffi.CallFunction(cif, fn, unsafe.Pointer(&r), ptrs); err != nil {
		panic(err)
	}
	return r
}

// withCString passes s to f as a C string. A bare uintptr neither keeps Go
// memory alive nor stops a stack growth inside f from moving it; pinning
// does both, and makes the bytes escape to the heap. The runtime copies
// class names, selector names and type encodings, so they need not outlive f.
func withCString(s string, f func(uintptr) uintptr) uintptr {
	b := append([]byte(s), 0)
	var pin runtime.Pinner
	pin.Pin(&b[0])
	defer pin.Unpin()
	return f(uintptr(unsafe.Pointer(&b[0])))
}

// withAutoreleasePool drains what f autoreleases. A Go thread has no pool of
// its own, so without one those objects would live as long as the thread;
// push and pop must happen on the same thread.
func withAutoreleasePool(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := call(objc.poolPush)
	defer call(objc.poolPop, pool)
	f()
}

func class(name string) uintptr {
	return withCString(name, func(p uintptr) uintptr { return call(objc.getClass, p) })
}

func sel(name string) uintptr {
	return withCString(name, func(p uintptr) uintptr { return call(objc.selRegister, p) })
}

func send(id uintptr, selector string, args ...uintptr) uintptr {
	return call(objc.msgSend, append([]uintptr{id, sel(selector)}, args...)...)
}

func nsString(s string) uintptr {
	cls := class("NSString")
	return withCString(s, func(p uintptr) uintptr { return send(cls, "stringWithUTF8String:", p) })
}

// goString copies a C string that Objective-C owns.
func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	start := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for *(*byte)(unsafe.Add(start, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(start), n))
}

type method struct {
	types string
	imp   any
}

// newClass builds an NSObject subclass whose methods are Go callbacks and
// that adopts the named protocols. A protocol the runtime does not know is
// skipped: adopting it is a declaration, the methods work without. A class
// name exists once per process: a second call fails.
func newClass(name string, methods map[string]method, protocols ...string) (uintptr, error) {
	super := class("NSObject")
	cls := withCString(name, func(p uintptr) uintptr { return call(objc.allocClass, super, p, 0) })
	if cls == 0 {
		return 0, errors.New("objc_allocateClassPair failed for " + name)
	}
	for selector, m := range methods {
		s, imp := sel(selector), ffi.NewCallback(m.imp)
		withCString(m.types, func(p uintptr) uintptr { return call(objc.addMethod, cls, s, imp, p) })
	}
	for _, name := range protocols {
		proto := withCString(name, func(p uintptr) uintptr { return call(objc.getProtocol, p) })
		if proto == 0 {
			slog.Debug("objc_protocol_missing", "protocol", name)
			continue
		}
		call(objc.addProtocol, cls, proto)
	}
	call(objc.register, cls)
	return cls, nil
}

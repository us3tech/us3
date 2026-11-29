package desktop

import "testing"

// The bridge against the real Objective-C runtime: a string there and back
// passes through withCString, objc_msgSend and goString. No NSApplication
// is touched.
func TestObjCStringRoundTrip(t *testing.T) {
	if err := loadObjC(); err != nil {
		t.Fatal(err)
	}
	const s = "nzblnk:?t=Sintel äö"
	if got := goString(send(nsString(s), "UTF8String")); got != s {
		t.Errorf("round trip = %q, want %q", got, s)
	}
	if class("NSAppleEventManager") == 0 {
		t.Error("NSAppleEventManager not found: AppKit not loaded")
	}
}

// A class name exists once per process: a second Listen must fail, not
// register methods on class 0.
func TestNewClassFailsForATakenName(t *testing.T) {
	if err := loadObjC(); err != nil {
		t.Fatal(err)
	}
	m := map[string]method{"ping:": {"v@:@", func(self, _cmd, arg uintptr) uintptr { return 0 }}}
	if _, err := newClass("US3TestTwice", m); err != nil {
		t.Fatalf("first newClass: %v", err)
	}
	if _, err := newClass("US3TestTwice", m); err == nil {
		t.Error("second newClass with the same name: no error")
	}
}

// The notification delegate declares UNUserNotificationCenterDelegate; a
// protocol the runtime lacks must not stop the class.
func TestNewClassAdoptsKnownProtocolsAndSkipsUnknownOnes(t *testing.T) {
	if err := loadObjC(); err != nil {
		t.Fatal(err)
	}
	m := map[string]method{"ping:": {"v@:@", func(self, _cmd, arg uintptr) uintptr { return 0 }}}
	cls, err := newClass("US3TestProtocols", m, "NSCopying", "US3NoSuchProtocol")
	if err != nil {
		t.Fatal(err)
	}
	proto := withCString("NSCopying", func(p uintptr) uintptr { return call(objc.getProtocol, p) })
	if proto == 0 {
		t.Skip("NSCopying unknown to the runtime")
	}
	if send(cls, "conformsToProtocol:", proto)&0xff == 0 {
		t.Error("class does not conform to NSCopying")
	}
}

func TestAutoreleasePoolRunsItsFunction(t *testing.T) {
	if err := loadObjC(); err != nil {
		t.Fatal(err)
	}
	var got string
	withAutoreleasePool(func() { got = goString(send(nsString("pool"), "UTF8String")) })
	if got != "pool" {
		t.Errorf("inside the pool %q, want pool", got)
	}
}

package main

import "testing"

func TestCleanupTurnsOffLogin(t *testing.T) {
	sw := &fakeSwitch{on: true}
	if err := cleanup(sw); err != nil || sw.on {
		t.Errorf("err %v, on=%v", err, sw.on)
	}
	// Nothing registered, or no switch on this system: still fine.
	if err := cleanup(&fakeSwitch{}); err != nil {
		t.Error(err)
	}
	if err := cleanup(nil); err != nil {
		t.Error(err)
	}
}

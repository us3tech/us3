package desktop

import "testing"

func TestDecideFollowsTheAuthorizationStatus(t *testing.T) {
	for status, want := range map[int]notifyAction{0: notifyAsk, 1: notifyDrop, 2: notifyPost, 3: notifyPost, 4: notifyPost, 9: notifyDrop} {
		if got := decide(status); got != want {
			t.Errorf("decide(%d) = %v, want %v", status, got, want)
		}
	}
}

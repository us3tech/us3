package web

import (
	"encoding/base64"
	"sync"
	"testing"
	"time"
)

// fakeClock is safe to read from server goroutines while a test advances it.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 10, 3, 20, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (t *tickets) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.byID)
}

func TestTicketsAre128RandomBitsInBase64URL(t *testing.T) {
	tk := newTickets(newFakeClock().now)
	seen := map[string]bool{}
	for range 100 {
		id := tk.issue("Film.mkv")
		b, err := base64.RawURLEncoding.DecodeString(id)
		if err != nil || len(b) != 16 {
			t.Fatalf("ticket %q: %d bytes, %v; want 16 bytes in base64url", id, len(b), err)
		}
		if seen[id] {
			t.Fatalf("ticket %q handed out twice", id)
		}
		seen[id] = true
	}
}

func TestATicketOpensOnlyItsOwnFilm(t *testing.T) {
	tk := newTickets(newFakeClock().now)
	id := tk.issue("Filme/Mountain Hike.mkv")
	if !tk.use(id, "Filme/Mountain Hike.mkv") {
		t.Error("a fresh ticket does not open its film")
	}
	if !tk.use(id, "/Filme//Mountain Hike.mkv") {
		t.Error("the same path written differently is refused")
	}
	if tk.use(id, "Filme/Sintel.mkv") {
		t.Error("a ticket for one film opens another")
	}
	if tk.use("AAAAAAAAAAAAAAAAAAAAAA", "Filme/Mountain Hike.mkv") {
		t.Error("an unknown ticket opens a film")
	}
}

func TestATicketLastsTwelveHoursAfterItsLastUse(t *testing.T) {
	clock := newFakeClock()
	tk := newTickets(clock.now)
	id := tk.issue("Film.mkv")
	clock.advance(ticketLife - time.Second)
	if !tk.use(id, "Film.mkv") {
		t.Fatal("refused a second before its lifetime ends")
	}
	clock.advance(ticketLife - time.Second)
	if !tk.use(id, "Film.mkv") {
		t.Fatal("use did not extend the lifetime")
	}
	clock.advance(ticketLife)
	if tk.use(id, "Film.mkv") {
		t.Error("a ticket unused for twelve hours still opens its film")
	}
}

func TestARefusedPathDoesNotExtendTheTicket(t *testing.T) {
	clock := newFakeClock()
	tk := newTickets(clock.now)
	id := tk.issue("Film.mkv")
	clock.advance(ticketLife - time.Second)
	tk.use(id, "Other.mkv")
	clock.advance(time.Second)
	if tk.use(id, "Film.mkv") {
		t.Error("a request for another film kept the ticket alive")
	}
}

func TestExpiredTicketsAreSweptWhenOneIsIssued(t *testing.T) {
	clock := newFakeClock()
	tk := newTickets(clock.now)
	for range 10 {
		tk.issue("Film.mkv")
	}
	clock.advance(ticketLife)
	tk.issue("Film.mkv")
	if n := tk.count(); n != 1 {
		t.Errorf("%d tickets held, want only the fresh one", n)
	}
}

// Without a password anyone on the network can ask for tickets, so the
// store stays bounded.
func TestTheStoreDropsTheLeastRecentlyUsedTicket(t *testing.T) {
	clock := newFakeClock()
	tk := newTickets(clock.now)
	first := tk.issue("Film.mkv")
	clock.advance(time.Second)
	second := tk.issue("Film.mkv")
	clock.advance(time.Second)
	tk.use(first, "Film.mkv") // first is now more recent than second
	for range maxTickets - 1 {
		clock.advance(time.Millisecond)
		tk.issue("Other.mkv")
	}
	if n := tk.count(); n != maxTickets {
		t.Errorf("%d tickets held, want %d", n, maxTickets)
	}
	if tk.use(second, "Film.mkv") {
		t.Error("the least recently used ticket survived")
	}
	if !tk.use(first, "Film.mkv") {
		t.Error("a ticket in use was dropped for a new one")
	}
}

func TestClearForgetsEveryTicket(t *testing.T) {
	tk := newTickets(newFakeClock().now)
	a, b := tk.issue("A.mkv"), tk.issue("B.mkv")
	tk.clear()
	if tk.use(a, "A.mkv") || tk.use(b, "B.mkv") {
		t.Error("a ticket survived clear")
	}
	if !tk.use(tk.issue("A.mkv"), "A.mkv") {
		t.Error("no ticket works after clear")
	}
}

// Issuing, redeeming and clearing at once: meaningful under -race.
func TestTicketsTakeConcurrentUse(t *testing.T) {
	tk := newTickets(time.Now)
	id := tk.issue("Film.mkv")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				if !tk.use(id, "Film.mkv") {
					t.Error("a ticket in use was refused under concurrent issues")
					return
				}
				tk.issue("Other.mkv")
			}
		}()
	}
	wg.Wait()
}

func TestCleanEntry(t *testing.T) {
	for in, want := range map[string]string{
		"Film.mkv": "Film.mkv", "/Filme//Mountain Hike.mkv": "Filme/Mountain Hike.mkv",
		"Filme/../Film.mkv": "Film.mkv", "": "", "/": "",
	} {
		if got := cleanEntry(in); got != want {
			t.Errorf("cleanEntry(%q) = %q, want %q", in, got, want)
		}
	}
}

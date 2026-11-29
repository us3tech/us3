package web

import (
	"crypto/rand"
	"encoding/base64"
	"path"
	"strings"
	"sync"
	"time"
)

// ticketLife counts from the last use, so a film with long pauses keeps
// playing (docs/playback-design.md §1.3).
const ticketLife = 12 * time.Hour

// maxTickets bounds the store: without a password anyone on the network can
// ask for tickets, and every press makes one (docs/playback-design.md §1.3).
const maxTickets = 1024

// tickets are play permissions for one film each, in memory only: a restart
// or a new password forgets them all (docs/playback-design.md §1.3). A
// ticket is a capability like a token and is never logged.
type tickets struct {
	mu   sync.Mutex
	now  func() time.Time
	byID map[string]ticket
}

type ticket struct {
	path string
	last time.Time
}

func newTickets(now func() time.Time) *tickets {
	return &tickets{now: now, byID: map[string]ticket{}}
}

func (t *tickets) setClock(now func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

func (t *tickets) issue(p string) string {
	b := make([]byte, 16)
	rand.Read(b)
	id := base64.RawURLEncoding.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.sweep(now)
	if len(t.byID) >= maxTickets {
		t.dropLeastRecent()
	}
	t.byID[id] = ticket{path: cleanEntry(p), last: now}
	return id
}

// use is asked once per request, and a seeking player sends many: a
// request for another film is refused without extending the ticket.
func (t *tickets) use(id, p string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.byID[id]
	if !ok {
		return false
	}
	now := t.now()
	if now.Sub(tk.last) >= ticketLife {
		delete(t.byID, id)
		return false
	}
	if tk.path != cleanEntry(p) {
		return false
	}
	tk.last = now
	t.byID[id] = tk
	return true
}

func (t *tickets) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byID = map[string]ticket{}
}

func (t *tickets) sweep(now time.Time) {
	for id, tk := range t.byID {
		if now.Sub(tk.last) >= ticketLife {
			delete(t.byID, id)
		}
	}
}

func (t *tickets) dropLeastRecent() {
	var oldest string
	var at time.Time
	for id, tk := range t.byID {
		if oldest == "" || tk.last.Before(at) {
			oldest, at = id, tk.last
		}
	}
	delete(t.byID, oldest)
}

// cleanEntry writes a library path the one way library.Lookup reads it, so
// a ticket compares paths, not spellings.
func cleanEntry(p string) string {
	return strings.Trim(path.Clean("/"+p), "/")
}

package daemon

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// queue.json holds the order of the pending jobs — state, not
// configuration (docs/pumpwerk-ui-design.md §3, §4).
func (d *Service) queuePath() string { return filepath.Join(d.store.Dir(), "queue.json") }

// saveQueueLocked writes the order as it is now: the job being worked on
// first while it is not finished — a shutdown sets it back to pending, and
// it must come first at the next start — then the queue, then the jobs
// being removed (docs/pumpwerk-ui-design.md §4). d.mu is held, so the file
// never lags behind a later change; a failed write costs only the order
// after a crash, never a job.
func (d *Service) saveQueueLocked() {
	ids := make([]string, 0, len(d.queue)+len(d.leaving)+1)
	if d.current != nil && live(d.current) {
		ids = append(ids, d.current.ID)
	}
	ids = append(ids, d.queue...)
	ids = append(ids, d.leaving...)
	b, err := json.Marshal(ids)
	if err == nil {
		err = appfile.WriteAtomic(d.queuePath(), b)
	}
	if err != nil {
		d.log.Error("queue order not writable", "error", err)
	}
	d.notifyLocked()
}

// readQueue is the order as last written; missing or unreadable, none.
func (d *Service) readQueue() []string {
	b, err := os.ReadFile(d.queuePath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var ids []string
	if err == nil {
		err = json.Unmarshal(b, &ids)
	}
	if err != nil {
		d.log.Warn("queue order not readable — pending jobs follow by creation time", "error", err)
		return nil
	}
	return ids
}

// Queue is the pending jobs' ids, next first. The running job is not one
// of them.
func (d *Service) Queue() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.queue)
}

// Move puts a pending job at pos, counted from 0; a position past either
// end means that end.
func (d *Service) Move(id string, pos int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.Index(d.queue, id)
	if i < 0 {
		return errors.New(i18n.Tf("Job %s is no longer waiting.", id))
	}
	d.queue = slices.Delete(d.queue, i, i+1)
	pos = max(0, min(pos, len(d.queue)))
	d.queue = slices.Insert(d.queue, pos, id)
	d.saveQueueLocked()
	return nil
}

// live is a job that still has to run: pending or running.
func live(a *state.Job) bool { return a.Status == state.Pending || a.Status == state.Running }

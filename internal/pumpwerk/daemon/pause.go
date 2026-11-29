package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// pause.json is state, not configuration, like queue.json
// (docs/pumpwerk-header-design.md §1).
func (d *Service) pausePath() string { return filepath.Join(d.store.Dir(), "pause.json") }

func (d *Service) now() time.Time { return d.clock() }

type pauseFile struct {
	Since time.Time `json:"since"`
}

// loadPause runs at start. An unreadable file means paused: when in doubt,
// post nothing — posted articles cannot be taken back.
func (d *Service) loadPause() {
	b, err := os.ReadFile(d.pausePath())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var p pauseFile
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	if err == nil && p.Since.IsZero() {
		err = errors.New("no time in it")
	}
	if err != nil {
		d.log.Warn("pause state not readable — starting paused", "error", err)
		p.Since = d.now().UTC()
	}
	d.mu.Lock()
	if !d.paused {
		d.pauseLocked(p.Since)
	}
	d.mu.Unlock()
}

func (d *Service) pauseLocked(since time.Time) {
	d.paused, d.pausedSince, d.resumed = true, since, make(chan struct{})
	if d.run != nil {
		d.run.pause(since)
	}
}

// Pause holds every upload and repost at its next article and starts no
// job. It holds in memory at once; an error says only that a restart would
// forget it.
func (d *Service) Pause() error {
	d.pauseMu.Lock()
	defer d.pauseMu.Unlock()
	d.mu.Lock()
	if d.paused {
		d.mu.Unlock()
		return nil
	}
	since := d.now().UTC()
	d.pauseLocked(since)
	d.notifyLocked()
	d.mu.Unlock()
	d.log.Info("paused")
	b, _ := json.Marshal(pauseFile{Since: since})
	if err := appfile.WriteAtomic(d.pausePath(), b); err != nil {
		d.log.Error("pause state not writable", "error", err)
		return fmt.Errorf("%s: %w", i18n.T("The pause holds, but it could not be saved; a restart would forget it"), err)
	}
	return nil
}

// Continue lets the held articles go and the next job start.
func (d *Service) Continue() error {
	d.pauseMu.Lock()
	defer d.pauseMu.Unlock()
	d.mu.Lock()
	if !d.paused {
		d.mu.Unlock()
		return nil
	}
	d.paused, d.pausedSince = false, time.Time{}
	if d.run != nil {
		d.run.cont(d.now())
	}
	close(d.resumed)
	d.notifyLocked()
	d.mu.Unlock()
	d.log.Info("continued")
	d.wakeUp()
	if err := os.Remove(d.pausePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		d.log.Error("pause state not removable", "error", err)
		return fmt.Errorf("%s: %w", i18n.T("The upload goes on, but the saved pause could not be removed; a restart would pause again"), err)
	}
	return nil
}

func (d *Service) Paused() (bool, time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.paused, d.pausedSince
}

// wait holds a connection before its next article while paused and says
// how long it held. After waking it looks again: a pause that came between
// continue and the send must hold this article too.
func (d *Service) wait(ctx context.Context) (time.Duration, error) {
	var held time.Duration
	for {
		d.mu.Lock()
		if !d.paused {
			d.mu.Unlock()
			return held, nil
		}
		ch := d.resumed
		d.mu.Unlock()
		from := d.now()
		d.atGate.Add(1)
		select {
		case <-ch:
			d.atGate.Add(-1)
			held += d.now().Sub(from)
		case <-ctx.Done():
			d.atGate.Add(-1)
			return held, ctx.Err()
		}
	}
}

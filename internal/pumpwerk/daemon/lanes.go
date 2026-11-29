package daemon

import (
	"context"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
)

// redialAfter is how long a lane may stand at the pause before it dials
// anew: a server drops an idle connection, and that drop must not cost one
// of upload's attempts (docs/pumpwerk-header-design.md §2).
const redialAfter = 30 * time.Second

// Lane is one connection as the header strip draws it: the article in
// flight, how long it has been going and how long it should take.
type Lane struct {
	Busy              bool
	Elapsed, Expected time.Duration
}

type slot struct {
	used, busy bool
	start      time.Time
	size       int
	rate       float64 // bytes per second, smoothed over the slot's articles
}

type lanes struct {
	mu    sync.Mutex
	slots []slot
}

// take hands out the lowest free slot, so a connection that upload dials
// again after an error lands where the old one was and the bars stay put.
func (l *lanes) take() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.slots {
		if !l.slots[i].used {
			l.slots[i] = slot{used: true, rate: l.slots[i].rate}
			return i
		}
	}
	l.slots = append(l.slots, slot{used: true})
	return len(l.slots) - 1
}

func (l *lanes) free(i int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.slots[i].used, l.slots[i].busy = false, false
}

func (l *lanes) start(i, size int, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.slots[i].busy, l.slots[i].start, l.slots[i].size = true, now, size
}

func (l *lanes) done(i, size int, now time.Time, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := &l.slots[i]
	s.busy = false
	if dur := now.Sub(s.start).Seconds(); ok && dur > 0 {
		r := float64(size) / dur
		if s.rate == 0 {
			s.rate = r
		} else {
			s.rate = 0.7*s.rate + 0.3*r
		}
	}
}

// Lanes is one entry per slot, at least as many as the setting names.
func (d *Service) Lanes() []Lane {
	n := d.Config().Server.Connections
	now := d.now()
	d.lanes.mu.Lock()
	defer d.lanes.mu.Unlock()
	out := make([]Lane, max(n, len(d.lanes.slots)))
	for i := range d.lanes.slots {
		s := d.lanes.slots[i]
		if !s.used || !s.busy {
			continue
		}
		out[i] = Lane{Busy: true, Elapsed: max(0, now.Sub(s.start))}
		if s.rate > 0 {
			out[i].Expected = time.Duration(float64(s.size) / s.rate * float64(time.Second))
		}
	}
	return out
}

// dial is the poster every upload and repost of the service uses: each
// connection goes through the pause and is measured.
func (d *Service) dial(ctx context.Context, cfg config.Config) upload.Poster {
	return func() (upload.Articles, error) {
		c, err := d.poster(cfg.Server)
		if err != nil {
			return nil, err
		}
		return &lane{d: d, ctx: ctx, srv: cfg.Server, conn: c, slot: d.lanes.take()}, nil
	}
}

type lane struct {
	d    *Service
	ctx  context.Context
	srv  config.ServerConfig
	conn upload.Articles // nil after a failed redial
	slot int
	once sync.Once
}

func (l *lane) Post(article string) (string, error) {
	for {
		held, err := l.d.wait(l.ctx)
		if err != nil {
			return "", err
		}
		if held <= redialAfter && l.conn != nil {
			break
		}
		if l.conn != nil {
			l.conn.Close()
			l.conn = nil
		}
		c, err := l.d.poster(l.srv)
		if err != nil {
			return "", err // a real error: upload's retry decides
		}
		l.conn = c
		l.d.log.Info("redialled after the pause", "lane", l.slot, "held", held.Round(time.Second))
		// Back to the gate: a dial can take seconds, and a pause pressed
		// meanwhile must hold this article too.
	}
	l.d.lanes.start(l.slot, len(article), l.d.now())
	id, err := l.conn.Post(article)
	ok := err == nil || nntp.IsDuplicate(err)
	l.d.lanes.done(l.slot, len(article), l.d.now(), ok)
	if ok {
		l.d.wire.Count(len(article))
	}
	return id, err
}

func (l *lane) Close() error {
	var err error
	l.once.Do(func() {
		l.d.lanes.free(l.slot)
		if l.conn != nil {
			err = l.conn.Close()
		}
	})
	return err
}

func (d *Service) Throughput() []int64  { return d.wire.Values() }
func (d *Service) ThroughputSeq() int64 { return d.wire.Seq() }
func (d *Service) BytesPosted() int64   { return d.wire.Total() }

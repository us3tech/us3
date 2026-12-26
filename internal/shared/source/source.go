// Package source fetches segments via the message IDs derived from the
// token — in a way that finds repaired segments.
//
// Message IDs are globally unique on Usenet; a repost under the same ID is
// rejected. A repaired segment therefore lives under a higher generation
// (Spec §6). Querying only `gen = 0` makes a repaired segment look lost.
package source

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
)

// MaxGen is the upper bound of the generation search (Spec §6 recommends 8).
const MaxGen = 8

// ErrMissing marks a segment that is gone from every generation (Spec
// §8.1). Streaming may fill such a gap with zeros; a transport error or a
// server fault must never be filled, so only this one is flagged.
var ErrMissing = errors.New("article missing in every generation")

// IsMissing reports whether err marks a segment lost in every generation,
// as opposed to a transport error or a server fault.
func IsMissing(err error) bool { return errors.Is(err, ErrMissing) }

// Kind distinguishes the two streams of an upload.
type Kind int

const (
	Segment Kind = iota // ZIP stream, us3/seg
	PAR2                // PAR2 stream, us3/par
)

func (k Kind) String() string {
	if k == PAR2 {
		return "PAR2"
	}
	return "Segment"
}

// Conns lends a connection for the duration of one call. A pool hands out
// whichever connection is free; New wraps a single one.
//
// The function passed to Do returns an error only when the connection
// itself failed. A missing article is an answer and returns nil, so a pool
// can tell a connection worth dropping from one that merely got a 430.
type Conns interface {
	Do(func(*nntp.Conn) error) error
}

// single serialises every call on one connection — what callers that dial
// their own connection have always had.
type single struct {
	mu sync.Mutex
	c  *nntp.Conn
}

func (s *single) Do(fn func(*nntp.Conn) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(s.c)
}

// Source reads articles through Conns. Safe for concurrent use: the
// generation cache is per token, so every reader of an entry benefits from
// a repost found once (Spec §6).
type Source struct {
	tok    token.Token
	conns  Conns
	MaxGen uint8

	mu   sync.Mutex
	gens map[key]uint8 // generation found, so it isn't searched for again

	// Remembered for this Source only: a segment reposted under a new
	// generation shows up at the next start. The alternative — searching
	// again on every access — costs nine lookups per retry, and a player
	// retries a failed range dozens of times.
	missing map[key]bool

	// Counters, updated under mu. Read them once the work is done.
	Fetched int
	Probes  int // HEAD/ARTICLE requests sent, including failed attempts
}

type key struct {
	kind Kind
	idx  uint64
}

func New(t token.Token, c *nntp.Conn) *Source {
	return NewPooled(t, &single{c: c})
}

func NewPooled(t token.Token, conns Conns) *Source {
	return &Source{tok: t, conns: conns, MaxGen: MaxGen, gens: map[key]uint8{}, missing: map[key]bool{}}
}

func (s *Source) probe() {
	s.mu.Lock()
	s.Probes++
	s.mu.Unlock()
}

// isTransport tells a broken connection from an answer. A missing article
// is an answer (430); a closed socket, a timeout, a cut-off block or a reply
// that doesn't parse is not.
func isTransport(err error) bool {
	var ne net.Error
	var pe *nntp.ProtocolError
	return errors.As(err, &ne) || errors.As(err, &pe) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// isAbsent reports whether the server answered "no such article" rather
// than failing. 430 is the answer; everything else is a fault.
func isAbsent(err error) bool {
	var ne *nntp.Error
	return errors.As(err, &ne) && ne.Code == 430
}

// ID returns the message ID for an index and generation.
func (s *Source) ID(k Kind, i uint64, gen uint8) string {
	if k == PAR2 {
		return s.tok.PAR2ID(i, gen)
	}
	return s.tok.SegmentID(i, gen)
}

// knownGen is the last generation found, or 0.
func (s *Source) knownGen(k Kind, i uint64) uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gens[key{k, i}]
}

func (s *Source) remember(k Kind, i uint64, gen uint8) {
	s.mu.Lock()
	s.gens[key{k, i}] = gen
	s.mu.Unlock()
}

// isMissing reports whether (k, i) was already found lost in every
// generation, so Locate and GetPart can answer without searching again.
func (s *Source) isMissing(k Kind, i uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.missing[key{k, i}]
}

func (s *Source) rememberMissing(k Kind, i uint64) {
	s.mu.Lock()
	s.missing[key{k, i}] = true
	s.mu.Unlock()
}

// Locate searches for the generation an article lives under. The second
// return value is false if nothing was found up to MaxGen.
//
// It asks with HEAD, not STAT: STAT answers from the index and says 223
// for articles whose body is gone (Spec §7.7).
//
// The search starts at the last generation found, so a second access
// doesn't repeat every earlier failed attempt.
func (s *Source) Locate(k Kind, i uint64) (uint8, bool, error) {
	if s.isMissing(k, i) {
		return 0, false, nil
	}
	start := s.knownGen(k, i)
	var (
		gen     uint8
		found   bool
		statErr error
	)
	err := s.conns.Do(func(c *nntp.Conn) error {
		found, statErr = false, nil
		search := func(from, to uint8) error {
			for gen = from; gen <= to; gen++ {
				s.probe()
				ok, _, err := c.Head(s.ID(k, i, gen))
				if err != nil {
					if isTransport(err) {
						// The connection is gone, not the article.
						return err
					}
					// A server fault (e.g. 503) is neither a hit nor a miss:
					// health.Check must see it as an error, not as a loss.
					statErr = fmt.Errorf("%s: %w", i18n.Tf("%s %d, gen %d", k, i, gen), err)
					return nil
				}
				if ok {
					found = true
					return nil
				}
			}
			return nil
		}
		if err := search(start, s.MaxGen); err != nil || found || statErr != nil {
			return err
		}
		if start == 0 {
			return nil
		}
		// The generations below the remembered one were never looked at, and
		// an empty verdict from Locate makes check call the segment lost and
		// repost post it again for nothing.
		return search(0, start-1)
	})
	if err != nil {
		return 0, false, err
	}
	if statErr != nil {
		return 0, false, statErr
	}
	if found {
		s.remember(k, i, gen)
		return gen, true, nil
	}
	// Every generation 0…MaxGen has been looked at by now, whatever the
	// search started from, so an empty result really is a loss (Spec §8.1).
	s.rememberMissing(k, i)
	return 0, false, nil
}

// Highest asks HEAD for the highest generation the server knows an article
// under, body or not. Locate stops at the lowest; a repost of a body-less
// article needs the highest, or it posts under an ID the server already holds
// and rejects (Spec §6).
func (s *Source) Highest(k Kind, i uint64) (uint8, bool, error) {
	var (
		gen   uint8
		found bool
	)
	err := s.conns.Do(func(c *nntp.Conn) error {
		found = false
		for g := int(s.MaxGen); g >= 0; g-- {
			gen = uint8(g)
			s.probe()
			ok, _, err := c.Head(s.ID(k, i, gen))
			if err != nil {
				if isTransport(err) {
					return err
				}
				return fmt.Errorf("%s: %w", i18n.Tf("%s %d, gen %d", k, i, gen), err)
			}
			if ok {
				found = true
				return nil
			}
		}
		return nil
	})
	if err != nil || !found {
		return 0, false, err
	}
	return gen, true, nil
}

// Get fetches an article and decodes it. If the known generation is
// missing, the search continues upward.
func (s *Source) Get(k Kind, i uint64) ([]byte, uint8, error) {
	data, _, gen, err := s.GetPart(k, i)
	return data, gen, err
}

// GetPart additionally returns the yEnc header — needed when the caller
// assembles parts by their position, the way a classic downloader does.
func (s *Source) GetPart(k Kind, i uint64) ([]byte, yenc.Part, uint8, error) {
	if s.isMissing(k, i) {
		return nil, yenc.Part{}, 0, fmt.Errorf("%s: %w",
			i18n.Tf("%s %d in generations %d…%d", k, i, 0, s.MaxGen), ErrMissing)
	}
	start := s.knownGen(k, i)
	var (
		data    []byte
		part    yenc.Part
		gen     uint8
		found   bool
		fault   bool
		lastErr error
	)
	err := s.conns.Do(func(c *nntp.Conn) error {
		found, fault, lastErr = false, false, nil
		search := func(from, to uint8) error {
			for gen = from; gen <= to; gen++ {
				s.probe()
				_, body, err := c.Article(s.ID(k, i, gen))
				if err != nil {
					if isTransport(err) {
						// The connection is gone, not the article.
						return err
					}
					if !isAbsent(err) {
						// A server fault (e.g. 503) is neither a hit nor a
						// miss. The search carries on — a hiccup on one
						// generation must not hide the article in a higher
						// one — while fault keeps the empty result from
						// being read as a loss (Spec §8.1).
						fault = true
						lastErr = err
						continue
					}
					lastErr = err
					continue // 430: try the next generation
				}
				d, p, err := yenc.Decode([]byte(strings.Join(body, "\r\n")))
				if err != nil {
					// The article is there but unusable. A higher generation
					// might replace it, so keep searching.
					lastErr = fmt.Errorf("%s: %w", i18n.Tf("%s %d, gen %d", k, i, gen), err)
					continue
				}
				data, part, found = d, p, true
				return nil
			}
			return nil
		}
		if err := search(start, s.MaxGen); err != nil || found {
			return err
		}
		if start == 0 {
			return nil
		}
		// The generations below the remembered one were never looked at.
		// Catching up here costs one pass; leaving it to the next access
		// costs a read error, and while streaming that error is no
		// ErrMissing, so it breaks the response off over a segment that is
		// there (Spec §8.1).
		return search(0, start-1)
	})
	if err != nil {
		return nil, yenc.Part{}, 0, fmt.Errorf("%s: %w", i18n.Tf("%s %d, gen %d", k, i, gen), err)
	}
	if found {
		s.remember(k, i, gen)
		s.mu.Lock()
		s.Fetched++
		s.mu.Unlock()
		return data, part, gen, nil
	}
	if lastErr == nil {
		lastErr = errors.New(i18n.T("not found"))
	}
	if fault {
		return nil, yenc.Part{}, 0, fmt.Errorf("%s: %w",
			i18n.Tf("%s %d in generations %d…%d", k, i, start, s.MaxGen), lastErr)
	}
	// Every generation 0…MaxGen has now been looked at, whatever the search
	// started from, so an empty result really is a loss (Spec §8.1).
	s.rememberMissing(k, i)
	return nil, yenc.Part{}, 0, fmt.Errorf("%s: %w: %w",
		i18n.Tf("%s %d in generations %d…%d", k, i, 0, s.MaxGen), lastErr, ErrMissing)
}

// GetGen fetches an article under exactly one generation and decodes it.
// Unlike Get it never searches further and leaves the generation cache
// alone: it is how a check counts the copies of a directory segment (Spec
// §13.7), where a copy found elsewhere must not stand in for this one. A
// 430 or a body that does not decode is ErrMissing; a server fault or a
// broken connection is not.
func (s *Source) GetGen(k Kind, i uint64, gen uint8) ([]byte, error) {
	var (
		data   []byte
		answer error
	)
	err := s.conns.Do(func(c *nntp.Conn) error {
		data, answer = nil, nil
		s.probe()
		_, body, err := c.Article(s.ID(k, i, gen))
		switch {
		case err == nil:
		case isTransport(err):
			return err
		case isAbsent(err):
			answer = fmt.Errorf("%w: %w", err, ErrMissing)
			return nil
		default:
			answer = err
			return nil
		}
		d, _, err := yenc.Decode([]byte(strings.Join(body, "\r\n")))
		if err != nil {
			answer = fmt.Errorf("%w: %w", err, ErrMissing)
			return nil
		}
		data = d
		return nil
	})
	if err == nil {
		err = answer
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("%s %d, gen %d", k, i, gen), err)
	}
	s.mu.Lock()
	s.Fetched++
	s.mu.Unlock()
	return data, nil
}

// SegmentFunc matches the signature zipaes.NewReader expects.
func (s *Source) SegmentFunc() func(i int) ([]byte, error) {
	return func(i int) ([]byte, error) {
		data, _, err := s.Get(Segment, uint64(i))
		return data, err
	}
}

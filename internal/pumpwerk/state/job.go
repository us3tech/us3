package state

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
)

type Status string

const (
	Pending  Status = "pending"
	Running  Status = "running"
	Done     Status = "done"
	Failed   Status = "failed"
	Rejected Status = "rejected" // turned down by the service, never even started
	Stopped  Status = "stopped"  // ended by someone: cancelled while running, or taken out of the queue
)

// Job is an upload from acceptance to completion. It is written to disk after
// every state change; the Token field even before the first article is
// posted.
type Job struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Size is the file's size, or for version 2 the sum of the entry sizes.
	Size int64 `json:"size"`

	// Format is the token version; 0, as in every job written before
	// version 2, means 1. Files counts the entries with content and Skipped
	// the links and special files the scan left out (Spec §13.3); both are
	// version 2 only.
	Format  uint8 `json:"format,omitempty"`
	Files   int   `json:"files,omitempty"`
	Skipped int   `json:"skipped,omitempty"`
	// Dir: the source was a folder when the job was enqueued. It decides
	// the link's title for the job's whole life, whatever becomes of the
	// source.
	Dir bool `json:"dir,omitempty"`

	// Token is set as soon as it's generated — and that's before the first
	// article goes out. If the process were lost in between, the articles
	// would lie unfindable in Usenet.
	Token string `json:"token,omitempty"`
	// Tree is a version 2 job's sevenz.Fingerprint, taken with the token:
	// a rename of equal length keeps the stream size but not the header.
	// Empty in jobs stored before it was kept.
	Tree string `json:"tree,omitempty"`

	Status Status `json:"status"`
	Error  string `json:"error,omitempty"`

	Group    string `json:"group,omitempty"`
	From     string `json:"from,omitempty"` // the sender the articles go out with; set with Group at enqueue
	NSeg     int    `json:"n_seg,omitempty"`
	NPar2    int    `json:"n_par2,omitempty"`
	Attempts int    `json:"attempts,omitempty"` // how many times the run was already resumed

	// Aftercare: what the last check found.
	LastCheck       time.Time `json:"last_check,omitempty"`
	SegmentsMissing int       `json:"segments_missing,omitempty"`
	PAR2Missing     int       `json:"par2_missing,omitempty"`
	// DirThin counts the version 2 directory segments readable in one
	// generation only (Spec §13.7): nothing is missing yet, but one more loss
	// would make the folder unopenable.
	DirThin int `json:"dir_thin,omitempty"`

	// Repairable says what the upload still hangs on in an emergency:
	// "source" — the unchanged source file is still there, every segment is
	//            byte-identically reproducible (Spec §6);
	// "par2"   — the source is gone, but the recovery blocks suffice;
	// "none"   — neither anymore.
	Repairable string `json:"repairable,omitempty"`

	Reposts    int       `json:"reposts,omitempty"`
	LastRepost time.Time `json:"last_repost,omitempty"`
	// RepostDue: a repost the pause deferred; the next aftercare round
	// takes it regardless of the interval (docs/pumpwerk-header-design.md §1).
	RepostDue bool `json:"repost_due,omitempty"`
	// RepostBy is who asked for the deferred repost: "" the aftercare, or a
	// button. A button's repost is a person's decision and goes out after the
	// pause by the button's rules, not the aftercare's
	// (docs/pumpwerk-aftercare-design.md §3, §9).
	RepostBy string `json:"repost_by,omitempty"`

	Created  time.Time `json:"created"`
	Started  time.Time `json:"started,omitempty"`
	Finished time.Time `json:"finished,omitempty"`

	// Second provider: the confirmation of the upload there
	// (docs/pumpwerk-second-provider-design.md §4). Empty when the check never
	// applied to the job.
	SecondState     Second    `json:"second_state,omitempty"`
	SecondHost      string    `json:"second_host,omitempty"`
	SecondMissing   int       `json:"second_missing,omitempty"`
	SecondLastCheck time.Time `json:"second_last_check,omitzero"`
	SecondConfirmed time.Time `json:"second_confirmed,omitzero"`
	SecondSince     time.Time `json:"second_since,omitzero"`
	SecondTried     time.Time `json:"second_tried,omitzero"` // last attempt, also a failed one
	SecondError     string    `json:"second_error,omitempty"`

	// Aftercare view (docs/pumpwerk-aftercare-design.md §6): where the
	// articles are missing, at the upload server and at the second provider
	// that last went through; the PAR2 cushion in blocks on both sides.
	LostSegments       Ranges `json:"lost_segments,omitempty"`
	LostPAR2           Ranges `json:"lost_par2,omitempty"`
	SecondLostSegments Ranges `json:"second_lost_segments,omitempty"`
	SecondLostPAR2     Ranges `json:"second_lost_par2,omitempty"`
	CushionLost        int    `json:"cushion_lost,omitempty"` // data blocks lost
	CushionLeft        int    `json:"cushion_left,omitempty"` // recovery blocks still there
	// FindingsKnown and SecondFindingsKnown: the ranges and the cushion above
	// were computed by a check of this version, per provider. A job checked
	// by an earlier one has a LastCheck without them, and its empty ranges
	// would read as complete (docs/pumpwerk-aftercare-design.md §9 item 19).
	FindingsKnown       bool `json:"findings_known,omitempty"`
	SecondFindingsKnown bool `json:"second_findings_known,omitempty"`
	// RepostError is the last repost's or rescue's error; "" after one that
	// worked.
	RepostError string    `json:"repost_error,omitempty"`
	AckAt       time.Time `json:"ack_at,omitzero"`
	AckOf       string    `json:"ack_of,omitempty"` // the finding acknowledged
	// RedNotified: the notice for the current red went out, so a restart
	// does not send it again.
	RedNotified bool `json:"red_notified,omitempty"`
	// NoticePending: a finding turned the job red and its notice has not
	// gone out yet, so a restart sends it (docs/pumpwerk-aftercare-design.md §9).
	NoticePending bool `json:"notice_pending,omitempty"`
}

// Version is the job's token version: 1 or 2.
func (j *Job) Version() uint8 {
	if j.Format == 0 {
		return 1
	}
	return j.Format
}

// Second is a job's state at the second provider.
type Second string

const (
	SecondWaiting   Second = "waiting"
	SecondOK        Second = "confirmed"
	SecondProblem   Second = "problem"
	SecondUnchecked Second = "unchecked"
)

// Store holds the jobs as a directory: one JSON file per job, plus a bitmap
// next to it. No database — at exactly one job at a time it would be effort
// without payoff, and a broken JSON file gets fixed by hand.
type Store struct {
	dir string
	mu  sync.Mutex
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("state directory"), err)
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Dir() string { return s.dir }

// newID is sortable by time and still unique, even when two jobs arrive in
// the same second.
func newID() (string, error) {
	var r [3]byte
	if _, err := rand.Read(r[:]); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(r[:]), nil
}

// path validates the ID before it becomes part of a filename. The store
// itself assigns IDs, but Read gets them handed in from the API.
func (s *Store) path(id, suffix string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", errors.New(i18n.Tf("invalid job ID %q", id))
	}
	return filepath.Join(s.dir, id+suffix), nil
}

func (s *Store) Create(source string, size int64) (*Job, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	a := &Job{
		ID: id, Source: source, Size: size,
		Status: Pending, Created: time.Now().UTC(),
	}
	if err := s.Write(a); err != nil {
		return nil, err
	}
	return a, nil
}

// Write lays down the job atomically: first into a temporary file, then
// rename. A half-written job after a power loss would be worse than none at
// all.
func (s *Store) Write(a *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dst, err := s.path(a.ID, ".json")
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, a.ID+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // only kicks in if the rename fails

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, dst)
}

func (s *Store) Read(id string) (*Job, error) {
	p, err := s.path(id, ".json")
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("job %s", id), err)
	}
	var a Job
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.Tf("job %s is corrupted", id), err)
	}
	return &a, nil
}

// All returns the jobs, newest first. Corrupted files are skipped instead of
// failing the whole call — a broken job must not keep the service from
// starting.
func (s *Store) All() ([]*Job, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out []*Job
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		a, err := s.Read(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		out = append(out, a)
	}
	// By Created, not by ID: the ID only carries seconds, so jobs accepted
	// within the same second would otherwise be ordered by their random
	// suffix. The ID breaks a tie, so the order stays stable across calls.
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Bitmap opens the job's progress map. NSeg and NPar2 must be set — they're
// fixed as soon as the token exists.
func (s *Store) Bitmap(a *Job) (*Bitmap, error) {
	p, err := s.path(a.ID, ".bits")
	if err != nil {
		return nil, err
	}
	return NewBitmap(p, a.NSeg, a.NPar2)
}

// Who asked for a deferred repost (Job.RepostBy); "" is the aftercare.
const (
	RepostByHand   = "hand"   // the repost button
	RepostByRescue = "rescue" // the rescue button
)

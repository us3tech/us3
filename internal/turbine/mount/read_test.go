//go:build linux

package mount

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/us3tech/us3/internal/shared/zipaes"
)

func TestReadingThroughTheMountGivesTheSourceBytes(t *testing.T) {
	f := newFixture(t, 700_000, nil)
	file := filepath.Join(f.dir, movie+".mkv")

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, f.data) {
		t.Fatal("the mounted file differs from the source")
	}
	if f.dials.Load() == 0 {
		t.Fatal("no connection was dialled — the read never reached the stand-in")
	}
}

func TestARangeInTheMiddle(t *testing.T) {
	f := newFixture(t, 700_000, nil)
	h, err := os.Open(filepath.Join(f.dir, "Series/Sintel/S01E01.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	buf := make([]byte, 100_000)
	if _, err := h.ReadAt(buf, 333_333); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, f.data[333_333:433_333]) {
		t.Error("range differs")
	}
}

// Review focus 3.
func TestReadingAtTheEndGivesEOF(t *testing.T) {
	f := newFixture(t, 300_000, nil)
	h, err := os.Open(filepath.Join(f.dir, movie+".mkv"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, off := range []int64{300_000, 300_001, 10_000_000} {
		n, err := h.ReadAt(make([]byte, 4096), off)
		if n != 0 || err != io.EOF {
			t.Errorf("ReadAt(%d) = %d, %v; want 0, EOF", off, n, err)
		}
	}
	n, err := h.ReadAt(make([]byte, 4096), 299_000)
	if n != 1000 || err != io.EOF {
		t.Errorf("ReadAt across the end = %d, %v; want 1000, EOF", n, err)
	}
}

// Review focus 4: a scanner and a player on one file at once.
func TestParallelReadersGetTheirOwnBytes(t *testing.T) {
	f := newFixture(t, 1_000_000, nil)
	file := filepath.Join(f.dir, movie+".mkv")

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h, err := os.Open(file)
			if err != nil {
				errs <- err
				return
			}
			defer h.Close()
			off := int64(g) * 110_000
			buf := make([]byte, 90_000)
			if _, err := h.ReadAt(buf, off); err != nil {
				errs <- err
				return
			}
			if !bytes.Equal(buf, f.data[off:off+90_000]) {
				errs <- fmt.Errorf("reader %d got other bytes", g)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// Spec §8.1 through the mount: a definitive loss reads as zeros.
func TestALostSegmentReadsAsZeros(t *testing.T) {
	f := newFixture(t, 500_000, nil)
	const lost = 2
	f.news.Remove(f.tok.SegmentID(lost, 0))

	got, err := os.ReadFile(filepath.Join(f.dir, movie+".mkv"))
	if err != nil {
		t.Fatal(err)
	}
	bl := int64(f.tok.BlockLen())
	from := int64(lost)*bl - zipaes.DataStart
	to := min(from+bl, int64(len(f.data)))
	want := append([]byte(nil), f.data...)
	for i := from; i < to; i++ {
		want[i] = 0
	}
	if !bytes.Equal(got, want) {
		t.Error("the lost segment is not zeros, or the rest was altered")
	}
}

// Spec §8.2: five consecutive losses exceed DefaultMaxRun, the read fails —
// and must fail as an error, not end the file early.
func TestAHardErrorIsEIONotAShortRead(t *testing.T) {
	f := newFixture(t, 1_000_000, nil)
	for i := 2; i <= 6; i++ {
		f.news.Remove(f.tok.SegmentID(uint64(i), 0))
	}

	got, err := os.ReadFile(filepath.Join(f.dir, movie+".mkv"))
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("read %d bytes, err %v — want EIO", len(got), err)
	}
}

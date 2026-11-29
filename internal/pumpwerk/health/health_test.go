package health

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/token"
)

// fakeNNTP plays a read server that holds no articles at all: every STAT
// gets "430 no such article". A full check against it therefore reports
// everything as lost — exactly what a cancellation must not turn into "all
// there".
func fakeNNTP(t *testing.T) func() (*nntp.Conn, error) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv.Dial
}

// empty reports whether the report is the zero value — nothing checked,
// nothing claimed.
func empty(r Report) bool {
	return r.Segments == 0 && len(r.SegmentsLost) == 0 &&
		r.PAR2Parts == 0 && len(r.PAR2Lost) == 0 && len(r.Repaired) == 0 &&
		r.DataBlocks == 0 && r.RecoveryBlocks == 0 &&
		r.LostBlocks == 0 && r.LostRecovery == 0 && r.LostRecoveryBlocks == 0
}

// If Check is cancelled, the partial finding must really be discarded — as
// the comment promises. If Check used to return rep with its counters set
// and empty loss lists, the report would look like "fully checked, nothing
// lost". Today the callers check err and bail out; but the daemon from the
// next plan builds its follow-up on the report, and there a cancelled check
// would swallow a real loss.
func TestCheckDiscardsThePartialFindingOnCancel(t *testing.T) {
	dial := fakeNNTP(t)
	tok, err := token.New(500_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("cancelled before output", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rep, err := Check(ctx, Options{Token: tok, Workers: 2, Dial: dial})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error is %v, expected context.Canceled", err)
		}
		if !empty(rep) {
			t.Errorf("report is %+v, expected the zero value — a partial finding "+
				"with counters set and empty loss lists reads like \"all there\"", rep)
		}
	})

	t.Run("cancelled after the last article", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var n atomic.Int32
		rep, err := Check(ctx, Options{Token: tok, Workers: 2, Dial: dial,
			Progress: func(done, total int) {
				// Only once every task has been handed out — this hits the
				// second cancellation point, past wg.Wait.
				if int(n.Add(1)) == total {
					cancel()
				}
			}})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error is %v, expected context.Canceled", err)
		}
		if !empty(rep) {
			t.Errorf("report is %+v, expected the zero value", rep)
		}
	})
}

// The same promise on the other failure path: if even the first connection
// doesn't come through, nothing at all has been checked — and the report
// says so too.
func TestCheckDiscardsTheReportOnConnectionError(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2,
		Dial: func() (*nntp.Conn, error) { return nil, fmt.Errorf("no connection") }})
	if err == nil {
		t.Fatal("Check should have failed")
	}
	if !empty(rep) {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
}

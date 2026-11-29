package nntp_test

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
)

// TestConnectionSetupCost measures what a fresh set of connections costs.
//
// It exists for one decision: whether the service should hold its NNTP
// connections across jobs instead of opening them per run
// (docs/daemon-analysis.md §9). A pool is only worth its keepalive handling
// and reconnect logic if the setup is expensive against the work it
// precedes — so the number comes first, and the number belongs here, where
// it can be taken again.
//
// It never posts. Dial, Auth, ModeReader, Close — exactly the path
// cmd/pumpwerk/serve.go takes for a worker connection, and nothing beyond
// it.
func TestConnectionSetupCost(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the network")
	}
	access := os.Getenv("US3_TEST_ACCESS")
	postHost, readHost := os.Getenv("US3_TEST_POST_HOST"), os.Getenv("US3_TEST_READ_HOST")
	if access == "" || postHost == "" || readHost == "" {
		t.Skip("US3_TEST_ACCESS, US3_TEST_POST_HOST or US3_TEST_READ_HOST not set")
	}
	user, pass, ok := strings.Cut(access, ":")
	if !ok {
		t.Fatal("US3_TEST_ACCESS is not user:password")
	}

	const (
		port    = 563
		workers = 8
		rounds  = 3
	)

	open := func(host string) (dial, auth, mode time.Duration, err error) {
		t0 := time.Now()
		c, err := nntp.Dial(host, port, true, 60*time.Second, nil)
		if err != nil {
			return 0, 0, 0, err
		}
		defer c.Close()
		dial = time.Since(t0)

		t1 := time.Now()
		if err := c.Auth(user, pass); err != nil {
			return dial, 0, 0, err
		}
		auth = time.Since(t1)

		t2 := time.Now()
		c.ModeReader()
		return dial, auth, time.Since(t2), nil
	}

	for _, host := range []string{postHost, readHost} {
		t.Run(host, func(t *testing.T) {
			// One connection on its own, broken down by step: it shows
			// where the time actually goes — TLS handshake or login.
			dial, auth, mode, err := open(host)
			if err != nil {
				t.Fatalf("single connection: %v", err)
			}
			t.Logf("one connection: dial %v, auth %v, mode reader %v, together %v",
				dial.Round(time.Millisecond), auth.Round(time.Millisecond),
				mode.Round(time.Millisecond),
				(dial + auth + mode).Round(time.Millisecond))

			// Then the real case: the pool opens all of them at once, so
			// what counts is when the last one is ready, not the sum.
			var total time.Duration
			for round := 0; round < rounds; round++ {
				start := time.Now()
				var wg sync.WaitGroup
				errs := make([]error, workers)
				for i := 0; i < workers; i++ {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						_, _, _, errs[i] = open(host)
					}(i)
				}
				wg.Wait()
				elapsed := time.Since(start)
				total += elapsed

				for i, err := range errs {
					if err != nil {
						t.Fatalf("round %d, connection %d: %v", round+1, i+1, err)
					}
				}
				t.Logf("round %d: %d connections ready after %v",
					round+1, workers, elapsed.Round(time.Millisecond))
			}
			t.Logf("mean over %d rounds: %v for %d connections",
				rounds, (total / rounds).Round(time.Millisecond), workers)
		})
	}
}

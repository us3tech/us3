package par2

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/akalin/gopar/gf2p16"
)

// These measurements answer where the compute cost from Research §5 actually
// sits — and therefore whether a SIMD library like ParPar would be the right
// lever, or whether cheaper means suffice.
//
// Setup: nBlocks data blocks are multiplied into parityBlocks recovery
// blocks, as in the encoder. What's measured is GF throughput, i.e.
// nBlocks × parityBlocks × blockSize per second.

type benchSetup struct {
	blockSize            int
	nBlocks, parityBlock int
	data                 [][]byte
	recovery             [][]byte
	consts               []gf2p16.T
}

func newBenchSetup(tb testing.TB, blockSize, nBlocks, parityBlocks int) *benchSetup {
	consts, err := par2Constants(nBlocks)
	if err != nil {
		tb.Fatal(err)
	}
	s := &benchSetup{
		blockSize: blockSize, nBlocks: nBlocks, parityBlock: parityBlocks,
		consts: consts,
	}
	for i := 0; i < nBlocks; i++ {
		s.data = append(s.data, deterministicBytes(int64(blockSize), int64(i+1)))
	}
	s.recovery = make([][]byte, parityBlocks)
	for r := range s.recovery {
		s.recovery[r] = make([]byte, blockSize)
	}
	return s
}

func (s *benchSetup) gfBytes() float64 {
	return float64(s.nBlocks) * float64(s.parityBlock) * float64(s.blockSize)
}

// serial is the reference from before parallelization: one data block moves
// through all recovery blocks after another.
func (s *benchSetup) serial() {
	for b := 0; b < s.nBlocks; b++ {
		coef := gf2p16.T(1)
		for r := 0; r < s.parityBlock; r++ {
			gf2p16.MulAndAddByteSliceLE(coef, s.data[b], s.recovery[r])
			coef = coef.Times(s.consts[b])
		}
	}
}

// parallel spreads the recovery blocks across cores. The targets are
// disjoint, so no lock is needed — the cheapest lever imaginable.
func (s *benchSetup) parallel(workers int) {
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := w; r < s.parityBlock; r += workers {
				for b := 0; b < s.nBlocks; b++ {
					// c^r directly, since the blocks don't run in order.
					coef := s.consts[b].Pow(uint32(r))
					gf2p16.MulAndAddByteSliceLE(coef, s.data[b], s.recovery[r])
				}
			}
		}(w)
	}
	wg.Wait()
}

// parallelBatched processes several data blocks against the same recovery
// chunk while it stays in cache. This is ParPar's chunking idea: memory
// traffic to the recovery buffer drops by the batch factor.
func (s *benchSetup) parallelBatched(workers, chunk int) {
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for r := w; r < s.parityBlock; r += workers {
				for off := 0; off < s.blockSize; off += chunk {
					end := min(off+chunk, s.blockSize)
					out := s.recovery[r][off:end]
					for b := 0; b < s.nBlocks; b++ {
						coef := s.consts[b].Pow(uint32(r))
						gf2p16.MulAndAddByteSliceLE(coef, s.data[b][off:end], out)
					}
				}
			}
		}(w)
	}
	wg.Wait()
}

// TestLeverageComparison measures the three variants against each other and
// estimates what the spec example geometry would cost with them.
func TestLeverageComparison(t *testing.T) {
	if testing.Short() {
		t.Skip("short run")
	}
	const (
		blockSize    = 256 << 10
		nBlocks      = 32
		parityBlocks = 128
	)
	s := newBenchSetup(t, blockSize, nBlocks, parityBlocks)
	cores := runtime.NumCPU()
	specWork := 2.3e12 // GF work of the spec example, Research §5

	measure := func(name string, fn func()) float64 {
		start := time.Now()
		fn()
		el := time.Since(start)
		rate := s.gfBytes() / el.Seconds()
		t.Logf("%-34s %6.2f GB/s   spec example: %s",
			name, rate/1e9, (time.Duration(specWork/rate) * time.Second).Round(time.Second))
		return rate
	}

	t.Logf("machine: %s/%s, %d cores; load: %d × %d blocks of %d KiB = %.2f GB GF work",
		runtime.GOOS, runtime.GOARCH, cores, nBlocks, parityBlocks, blockSize>>10, s.gfBytes()/1e9)

	base := measure("serial (one core)", s.serial)
	par := measure(fmt.Sprintf("parallel (%d cores, current encoder)", cores), func() { s.parallel(cores) })
	bat := measure(fmt.Sprintf("parallel + 32 KiB chunking"), func() { s.parallelBatched(cores, 32<<10) })

	t.Logf("→ parallelization gives a factor of %.1f, chunking on top a factor of %.2f",
		par/base, bat/par)
	t.Logf("→ a SIMD kernel (ParPar class, roughly 8–15× on a single core) would land around %.0f–%.0f GB/s",
		par/1e9*8, par/1e9*15)
}

func BenchmarkSerial(b *testing.B) {
	s := newBenchSetup(b, 256<<10, 16, 64)
	b.SetBytes(int64(s.gfBytes()))
	for b.Loop() {
		s.serial()
	}
}

func BenchmarkParallel(b *testing.B) {
	s := newBenchSetup(b, 256<<10, 16, 64)
	b.SetBytes(int64(s.gfBytes()))
	for b.Loop() {
		s.parallel(runtime.NumCPU())
	}
}

func BenchmarkParallelChunked(b *testing.B) {
	for _, chunk := range []int{16 << 10, 32 << 10, 64 << 10, 256 << 10} {
		b.Run(fmt.Sprintf("chunk=%dKiB", chunk>>10), func(b *testing.B) {
			s := newBenchSetup(b, 256<<10, 16, 64)
			b.SetBytes(int64(s.gfBytes()))
			for b.Loop() {
				s.parallelBatched(runtime.NumCPU(), chunk)
			}
		})
	}
}

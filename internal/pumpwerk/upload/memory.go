package upload

import (
	"bufio"
	"os"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/par2"
)

// RecoveryBytes says how much memory a PAR2 computation would occupy if it
// held the whole recovery set at once. Because nBlocks is capped at
// DefaultTargetBlocks, the block size grows instead — bottom line, the need
// is roughly recovery% of the file size, and no choice of block length
// changes that (docs/daemon-analysis.md §1).
//
// Against MemoryBudget it decides how many passes a run takes.
func RecoveryBytes(zipSize int64, blockLen, recoveryPct int) (int64, error) {
	if recoveryPct <= 0 {
		return 0, nil
	}
	geo, err := par2.NewGeometry(zipSize, blockLen, recoveryPct, par2.DefaultTargetBlocks)
	if err != nil {
		return 0, err
	}
	return int64(geo.ParityBlocks) * int64(geo.Par2BlockLen), nil
}

// AvailableMemory reads MemAvailable from /proc/meminfo. Only available on
// Linux — which is the target machine. Elsewhere, only the configured upper
// bound decides.
func AvailableMemory() (int64, bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 1 {
			return 0, false
		}
		kib, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return 0, false
		}
		return kib * 1024, true
	}
	return 0, false
}

// MemoryBudget is how much the PAR2 recovery blocks may occupy: the
// configured bound, the free memory minus a quarter as headroom, whichever
// is smaller. 0 means no bound is known — then the set is accumulated in
// one pass, as it always was.
//
// This used to be CheckMemory, which refused an upload whose recovery set
// didn't fit. It no longer refuses: a set that is too large is computed in
// several passes over the source (Options.PAR2Budget,
// docs/daemon-analysis.md §9). A large job takes longer now instead of not
// running at all.
func MemoryBudget(maxBytes int64) int64 {
	limit := maxBytes
	if avail, ok := AvailableMemory(); ok {
		usable := avail / 4 * 3
		if limit == 0 || usable < limit {
			limit = usable
		}
	}
	return limit
}

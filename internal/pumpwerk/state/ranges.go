package state

// Range is a run of article indexes, both ends inclusive.
type Range struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// Ranges stores lost articles as runs: a large upload with a few gaps keeps
// a few entries, not one per article (docs/pumpwerk-aftercare-design.md §6).
type Ranges []Range

// RangesOf folds ascending indexes into runs.
func RangesOf(idx []uint64) Ranges {
	var rs Ranges
	for _, i := range idx {
		if n := len(rs); n > 0 && i <= rs[n-1].To+1 {
			rs[n-1].To = max(rs[n-1].To, i)
			continue
		}
		rs = append(rs, Range{i, i})
	}
	return rs
}

// Count is the number of indexes the runs cover.
func (rs Ranges) Count() int {
	n := 0
	for _, r := range rs {
		n += int(r.To-r.From) + 1
	}
	return n
}

// Indexes unfolds the runs into ascending indexes.
func (rs Ranges) Indexes() []uint64 {
	if len(rs) == 0 {
		return nil
	}
	idx := make([]uint64, 0, rs.Count())
	for _, r := range rs {
		for i := r.From; i <= r.To; i++ {
			idx = append(idx, i)
		}
	}
	return idx
}

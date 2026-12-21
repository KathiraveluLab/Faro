package detect

import (
	"fmt"
	"math"
	"sort"
)

// LSH is a simple in-memory locality-sensitive hashing index for MinHash
// signatures. Each signature is split into bands of rows values. Two records
// that agree on every value of at least one band land in the same bucket and
// become a candidate pair, so only candidates need an exact comparison
// instead of every pair of records.
//
// A signature must have exactly bands*rows values, so build the MinHash with
// numHashes == bands*rows. The index is not safe for concurrent use.
type LSH struct {
	bands, rows int
	buckets     []map[uint64][]string // one bucket table per band
}

// NewLSH returns an index that splits signatures into bands of rows values.
// Non-positive arguments are replaced with 1.
func NewLSH(bands, rows int) *LSH {
	if bands <= 0 {
		bands = 1
	}
	if rows <= 0 {
		rows = 1
	}
	buckets := make([]map[uint64][]string, bands)
	for i := range buckets {
		buckets[i] = make(map[uint64][]string)
	}
	return &LSH{bands: bands, rows: rows, buckets: buckets}
}

// Threshold returns the similarity at which a pair has roughly a 50% chance of
// becoming a candidate. More bands lower it, and more rows per band raise it.
func (l *LSH) Threshold() float64 {
	return math.Pow(1/float64(l.bands), 1/float64(l.rows))
}

// Add indexes a signature under id. Ids should be unique. Skip records with
// empty text, because MinHash.Signature returns nil for them.
func (l *LSH) Add(id string, sig []uint64) error {
	if err := l.check(sig); err != nil {
		return err
	}
	for b := 0; b < l.bands; b++ {
		key := l.bandKey(sig, b)
		l.buckets[b][key] = append(l.buckets[b][key], id)
	}
	return nil
}

// Query returns the sorted ids of indexed records that share at least one
// bucket with sig. These are candidates only: compare them exactly afterwards.
func (l *LSH) Query(sig []uint64) ([]string, error) {
	if err := l.check(sig); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	for b := 0; b < l.bands; b++ {
		for _, id := range l.buckets[b][l.bandKey(sig, b)] {
			seen[id] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// CandidatePairs returns every pair of indexed ids that share at least one
// bucket. Each pair appears once, ordered so the first id sorts before the
// second, and the result is sorted.
func (l *LSH) CandidatePairs() [][2]string {
	seen := make(map[[2]string]struct{})
	for _, table := range l.buckets {
		for _, ids := range table {
			for i := 0; i < len(ids); i++ {
				for j := i + 1; j < len(ids); j++ {
					a, b := ids[i], ids[j]
					if a == b {
						continue
					}
					if b < a {
						a, b = b, a
					}
					seen[[2]string{a, b}] = struct{}{}
				}
			}
		}
	}
	out := make([][2]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out
}

func (l *LSH) check(sig []uint64) error {
	if len(sig) != l.bands*l.rows {
		return fmt.Errorf("lsh: signature has %d values, want %d (%d bands x %d rows)",
			len(sig), l.bands*l.rows, l.bands, l.rows)
	}
	return nil
}

// bandKey hashes the rows values of one band into a single bucket key. Two
// different bands can rarely collide on a key; that only adds an extra
// candidate, which the exact comparison afterwards will reject.
func (l *LSH) bandKey(sig []uint64, band int) uint64 {
	key := uint64(14695981039346656037)
	for _, v := range sig[band*l.rows : (band+1)*l.rows] {
		key = mix64(key ^ v)
	}
	return key
}

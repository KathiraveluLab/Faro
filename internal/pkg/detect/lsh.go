package detect

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"unicode/utf8"

	"faro/internal/pkg/types"
)

// LSHIndex implements an incremental banded MinHash LSH index for
// sub-quadratic near-duplicate candidate generation over normalized text.
type LSHIndex struct {
	bands       int
	rows        int
	shingleSize int
	coeffA      []uint64
	coeffB      []uint64
	buckets     []map[uint64][]int
}

// NewLSHIndex creates a banded LSH index with bands*rows MinHash permutations
// over character k-shingles of size shingleSize.
func NewLSHIndex(bands, rows, shingleSize int) (*LSHIndex, error) {
	if bands <= 0 || rows <= 0 || shingleSize <= 0 {
		return nil, fmt.Errorf("bands (%d), rows (%d), and shingleSize (%d) must be positive", bands, rows, shingleSize)
	}

	numPerm := bands * rows
	coeffA := make([]uint64, numPerm)
	coeffB := make([]uint64, numPerm)

	// Deterministic SplitMix64 sequence for reproducible MinHash permutations.
	state := uint64(0x9e3779b97f4a7c15)
	next := func() uint64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		return z ^ (z >> 31)
	}
	for i := 0; i < numPerm; i++ {
		coeffA[i] = next() | 1 // odd multiplier avoids trivial zeroing
		coeffB[i] = next()
	}

	buckets := make([]map[uint64][]int, bands)
	for b := range buckets {
		buckets[b] = make(map[uint64][]int)
	}

	return &LSHIndex{
		bands:       bands,
		rows:        rows,
		shingleSize: shingleSize,
		coeffA:      coeffA,
		coeffB:      coeffB,
		buckets:     buckets,
	}, nil
}

// Signature computes a MinHash signature of length bands*rows for text.
func (idx *LSHIndex) Signature(text string) []uint64 {
	numPerm := idx.bands * idx.rows
	sig := make([]uint64, numPerm)
	for i := range sig {
		sig[i] = math.MaxUint64
	}

	shingles := shingleHashes(text, idx.shingleSize)
	if len(shingles) == 0 {
		return sig
	}

	for _, h := range shingles {
		for i := 0; i < numPerm; i++ {
			v := idx.coeffA[i]*h + idx.coeffB[i]
			if v < sig[i] {
				sig[i] = v
			}
		}
	}
	return sig
}

// queryAndInsert returns unique existing doc indices that share at least one
// band bucket with sig, then inserts docIdx into each band bucket.
func (idx *LSHIndex) queryAndInsert(docIdx int, sig []uint64) []int {
	var seen map[int]struct{}
	var candidates []int
	var buf [8]byte

	for b := 0; b < idx.bands; b++ {
		h := fnv.New64a()
		start := b * idx.rows
		for r := 0; r < idx.rows; r++ {
			binary.LittleEndian.PutUint64(buf[:], sig[start+r])
			h.Write(buf[:])
		}
		key := h.Sum64()

		for _, cand := range idx.buckets[b][key] {
			if seen == nil {
				seen = make(map[int]struct{})
			}
			if _, ok := seen[cand]; !ok {
				seen[cand] = struct{}{}
				candidates = append(candidates, cand)
			}
		}
		idx.buckets[b][key] = append(idx.buckets[b][key], docIdx)
	}
	return candidates
}

// Run normalizes records, indexes them incrementally via LSH, and verifies
// candidate pairs with measure above threshold.
func (idx *LSHIndex) Run(records []types.Record, norm Normalizer, measure SimilarityMeasure, threshold float64) []types.SimilarityResult {
	if len(records) < 2 {
		return nil
	}

	names := make([]string, len(records))
	for i, r := range records {
		raw := r.Attributes["name"]
		if norm != nil {
			names[i] = norm.Normalize(raw)
		} else {
			names[i] = raw
		}
	}

	var results []types.SimilarityResult
	for i := range records {
		sig := idx.Signature(names[i])
		candidates := idx.queryAndInsert(i, sig)
		for _, j := range candidates {
			score := measure.Compare(names[j], names[i])
			if score > threshold {
				results = append(results, types.SimilarityResult{
					RecordA:     records[j].ID,
					RecordB:     records[i].ID,
					Score:       score,
					Algorithm:   measure.Name(),
					IsDuplicate: true,
				})
			}
		}
	}
	return results
}

func shingleHashes(text string, k int) []uint64 {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= k {
		return []uint64{hashRunes(runes)}
	}
	hashes := make([]uint64, 0, len(runes)-k+1)
	for i := 0; i <= len(runes)-k; i++ {
		hashes = append(hashes, hashRunes(runes[i:i+k]))
	}
	return hashes
}

func hashRunes(runes []rune) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	var utf8Buf [utf8.UTFMax]byte
	for _, r := range runes {
		n := utf8.EncodeRune(utf8Buf[:], r)
		for i := 0; i < n; i++ {
			h ^= uint64(utf8Buf[i])
			h *= prime64
		}
	}
	return h
}

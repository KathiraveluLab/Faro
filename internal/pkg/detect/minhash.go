package detect

import (
	"math"
	"unicode/utf8"
)

const (
	defaultNumHashes   = 128
	defaultShingleSize = 3
)

// MinHash implements the SimilarityMeasure interface. It estimates the Jaccard
// similarity of the character shingles of two strings by comparing short
// MinHash signatures, instead of comparing the full shingle sets.
//
// Create one with NewMinHash. The zero value has no hash functions, so
// Compare on it always returns 0.
type MinHash struct {
	shingleSize int
	seeds       []uint64
}

// NewMinHash returns a MinHash that uses numHashes hash functions over
// shingles of shingleSize characters. Non-positive values fall back to defaults.
func NewMinHash(numHashes, shingleSize int) *MinHash {
	if numHashes <= 0 {
		numHashes = defaultNumHashes
	}
	if shingleSize <= 0 {
		shingleSize = defaultShingleSize
	}
	// Fixed seeds keep signatures reproducible across runs and machines.
	seeds := make([]uint64, numHashes)
	state := uint64(0)
	for i := range seeds {
		state += 0x9e3779b97f4a7c15
		seeds[i] = mix64(state)
	}
	return &MinHash{shingleSize: shingleSize, seeds: seeds}
}

func (m *MinHash) Name() string {
	return "MinHash"
}

// Compare returns the estimated Jaccard similarity of a and b, between 0 and 1.
func (m *MinHash) Compare(a, b string) float64 {
	if a == "" && b == "" {
		return 1.0
	}
	if a == "" || b == "" {
		return 0.0
	}
	return SignatureSimilarity(m.Signature(a), m.Signature(b))
}

// SignatureSimilarity returns the fraction of positions where two MinHash
// signatures agree, which estimates the Jaccard similarity of the original
// texts. Use it to compare signatures that were computed once and stored.
// It returns 0 for empty signatures or signatures of different lengths.
func SignatureSimilarity(a, b []uint64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0.0
	}
	same := 0
	for i := range a {
		if a[i] == b[i] {
			same++
		}
	}
	return float64(same) / float64(len(a))
}

// Signature returns the MinHash signature of s: for each hash function, the
// smallest hash value seen over all shingles of s. It returns nil for an empty
// string, so callers (such as an LSH index) must skip empty text instead of
// treating all empty records as identical. It also returns nil for a
// zero-value MinHash, which has no hash functions.
func (m *MinHash) Signature(s string) []uint64 {
	if s == "" || len(m.seeds) == 0 || m.shingleSize <= 0 {
		return nil
	}
	sig := make([]uint64, len(m.seeds))
	for i := range sig {
		sig[i] = math.MaxUint64
	}
	start := 0
	for start < len(s) {
		// Walk forward shingleSize characters (runes, not bytes) from start.
		end := start
		n := 0
		for n < m.shingleSize && end < len(s) {
			_, size := utf8.DecodeRuneInString(s[end:])
			end += size
			n++
		}
		// A tail shorter than a full shingle is already covered by earlier
		// windows. Only a string shorter than one shingle is used whole.
		if n < m.shingleSize && start > 0 {
			break
		}
		h := hashString(s[start:end])
		for i, seed := range m.seeds {
			if v := mix64(h ^ seed); v < sig[i] {
				sig[i] = v
			}
		}
		_, size := utf8.DecodeRuneInString(s[start:])
		start += size
	}
	return sig
}

// hashString is 64-bit FNV-1a, written out by hand to avoid allocations.
func hashString(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

// mix64 scrambles the bits of x (the splitmix64 finalizer), so that one
// shingle hash can be turned into many independent-looking hash values.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

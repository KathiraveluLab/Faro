package detect

import (
	"encoding/binary"
	"hash/fnv"
	"math"
)

// shortcut: one typo in a name under ~10 runes collides less than 80% of the time; use 2-grams or more bands if short names matter.
const (
	numHashes = 128
	lshBands  = 32
	lshRows   = numHashes / lshBands
)

type bucketKey struct {
	band int
	hash uint64
}

// LSH finds candidate pairs with MinHash over character 3-grams and banded buckets.
// It is not safe for concurrent use.
type LSH struct {
	buckets map[bucketKey][]string
}

func NewLSH() *LSH {
	return &LSH{buckets: make(map[bucketKey][]string)}
}

// Add indexes id under an already normalized name and returns the IDs already
// in the index that share at least one bucket with it.
func (l *LSH) Add(id, name string) []string {
	sig, ok := minHash(name)
	if !ok {
		return nil
	}
	seen := map[string]bool{id: true}
	var candidates []string
	buf := make([]byte, 0, 8*lshRows)
	for b := range lshBands {
		buf = buf[:0]
		for _, v := range sig[b*lshRows : (b+1)*lshRows] {
			buf = binary.LittleEndian.AppendUint64(buf, v)
		}
		h := fnv.New64a()
		h.Write(buf)
		key := bucketKey{band: b, hash: h.Sum64()}

		for _, other := range l.buckets[key] {
			if !seen[other] {
				seen[other] = true
				candidates = append(candidates, other)
			}
		}
		l.buckets[key] = append(l.buckets[key], id)
	}
	return candidates
}

// minHash returns false for an empty name, which has no shingles.
func minHash(name string) ([numHashes]uint64, bool) {
	var sig [numHashes]uint64
	r := []rune(name)
	if len(r) == 0 {
		return sig, false
	}
	for i := range sig {
		sig[i] = math.MaxUint64
	}

	// A name shorter than 3 runes is one shingle.
	for i := range max(len(r)-2, 1) {
		end := i + 3
		if end > len(r) {
			end = len(r)
		}
		h := fnv.New64a()
		h.Write([]byte(string(r[i:end])))
		x := h.Sum64()
		for j := range sig {
			// Each seed turns one FNV hash into a different hash function.
			if v := splitmix64(x ^ (uint64(j+1) * 0x9e3779b97f4a7c15)); v < sig[j] {
				sig[j] = v
			}
		}
	}
	return sig, true
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

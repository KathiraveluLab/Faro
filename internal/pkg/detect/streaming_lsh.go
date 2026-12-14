package detect

import (
	"math"
	"sync"
	"unicode/utf8"

	"faro/internal/pkg/types"
)

const (
	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

// StreamingLSHConfig controls the streaming MinHash LSH index parameters.
type StreamingLSHConfig struct {
	Bands       int     // Number of LSH bands (default: 32)
	Rows        int     // MinHash values per band (default: 4; signature size = Bands*Rows)
	ShingleSize int     // Character shingle width in runes (default: 3)
	WindowSize  int     // Maximum active records in the sliding window (0 = unbounded)
	MinJaccard  float64 // Minimum estimated Jaccard to emit a candidate (0 = emit all bucket hits)
}

func (c StreamingLSHConfig) withDefaults() StreamingLSHConfig {
	if c.Bands <= 0 {
		c.Bands = 32
	}
	if c.Rows <= 0 {
		c.Rows = 4
	}
	if c.ShingleSize <= 0 {
		c.ShingleSize = 3
	}
	if c.MinJaccard < 0 {
		c.MinJaccard = 0
	}
	return c
}

type lshEntry struct {
	seq        uint32
	id         string
	sig        []uint64
	bandHashes []uint64
	active     bool
}

type lshBand struct {
	mu      sync.RWMutex
	buckets map[uint64][]uint32
}

// StreamingLSH is a concurrent, memory-bounded streaming MinHash LSH index.
// It supports incremental insertions, optional sliding-window eviction, and
// per-band locking so concurrent writers avoid a single global bucket lock.
type StreamingLSH struct {
	cfg       StreamingLSHConfig
	numHashes int
	seeds     []uint64
	bands     []lshBand

	metaMu   sync.RWMutex
	nextSeq  uint32
	entries  map[uint32]*lshEntry
	idToSeq  map[string]uint32
	window   []uint32
	winHead  int
	winCount int
}

// NewStreamingLSH constructs a concurrent streaming MinHash LSH index.
func NewStreamingLSH(cfg StreamingLSHConfig) *StreamingLSH {
	cfg = cfg.withDefaults()
	numHashes := cfg.Bands * cfg.Rows
	seeds := make([]uint64, numHashes)
	for i := range seeds {
		seeds[i] = uint64(i+1) * 0x9e3779b97f4a7c15
	}
	bands := make([]lshBand, cfg.Bands)
	for i := range bands {
		bands[i].buckets = make(map[uint64][]uint32)
	}
	var window []uint32
	if cfg.WindowSize > 0 {
		window = make([]uint32, cfg.WindowSize)
	}
	return &StreamingLSH{
		cfg:       cfg,
		numHashes: numHashes,
		seeds:     seeds,
		bands:     bands,
		nextSeq:   1,
		entries:   make(map[uint32]*lshEntry),
		idToSeq:   make(map[string]uint32),
		window:    window,
	}
}

// Len returns the number of currently active records in the index.
func (l *StreamingLSH) Len() int {
	l.metaMu.RLock()
	defer l.metaMu.RUnlock()
	return len(l.entries)
}

// BucketEntries returns the total number of stored references across all bands.
func (l *StreamingLSH) BucketEntries() int {
	total := 0
	for i := range l.bands {
		l.bands[i].mu.RLock()
		for _, ids := range l.bands[i].buckets {
			total += len(ids)
		}
		l.bands[i].mu.RUnlock()
	}
	return total
}

// Insert indexes id under normalized text, evicts the oldest record if WindowSize
// is exceeded, and returns active candidate IDs sharing at least one LSH band
// (filtered by MinJaccard when configured).
func (l *StreamingLSH) Insert(id, text string) []string {
	sig, ok := l.minHash(text)
	if !ok {
		return nil
	}
	bandHashes := l.hashBands(sig)

	// Register entry and capture any replaced or window-evicted entries.
	var toEvict []*lshEntry
	l.metaMu.Lock()
	if oldSeq, exists := l.idToSeq[id]; exists {
		if old := l.entries[oldSeq]; old != nil && old.active {
			old.active = false
			delete(l.entries, oldSeq)
			toEvict = append(toEvict, old)
		}
		delete(l.idToSeq, id)
	}
	if l.cfg.WindowSize > 0 {
		if l.winCount == l.cfg.WindowSize {
			evictSeq := l.window[l.winHead]
			if old := l.entries[evictSeq]; old != nil && old.active {
				old.active = false
				delete(l.entries, evictSeq)
				if cur, ok := l.idToSeq[old.id]; ok && cur == evictSeq {
					delete(l.idToSeq, old.id)
				}
				toEvict = append(toEvict, old)
			}
		} else {
			l.winCount++
		}
	}

	seq := l.nextSeq
	l.nextSeq++
	entry := &lshEntry{
		seq:        seq,
		id:         id,
		sig:        sig,
		bandHashes: bandHashes,
		active:     true,
	}
	l.entries[seq] = entry
	l.idToSeq[id] = seq
	if l.cfg.WindowSize > 0 {
		l.window[l.winHead] = seq
		l.winHead = (l.winHead + 1) % l.cfg.WindowSize
	}
	l.metaMu.Unlock()

	// Remove evicted entries from band buckets without holding metaMu.
	for _, old := range toEvict {
		l.removeFromBands(old)
	}

	// Atomically query and append per band; for any two concurrent inserts sharing
	// a band, whichever acquires that band's lock second is guaranteed to see the first.
	seen := make(map[uint32]struct{})
	var candSeqs []uint32
	for b := range l.bands {
		bh := bandHashes[b]
		band := &l.bands[b]
		band.mu.Lock()
		for _, otherSeq := range band.buckets[bh] {
			if otherSeq == seq {
				continue
			}
			if _, ok := seen[otherSeq]; !ok {
				seen[otherSeq] = struct{}{}
				candSeqs = append(candSeqs, otherSeq)
			}
		}
		band.buckets[bh] = append(band.buckets[bh], seq)
		band.mu.Unlock()
	}

	if len(candSeqs) == 0 {
		return nil
	}

	// Resolve active candidate IDs and apply optional MinHash Jaccard pre-filter.
	var matches []string
	l.metaMu.RLock()
	for _, candSeq := range candSeqs {
		cand := l.entries[candSeq]
		if cand == nil || !cand.active || cand.id == id {
			continue
		}
		if l.cfg.MinJaccard > 0 && estimateJaccard(sig, cand.sig) < l.cfg.MinJaccard {
			continue
		}
		matches = append(matches, cand.id)
	}
	l.metaMu.RUnlock()

	return matches
}

func (l *StreamingLSH) removeFromBands(old *lshEntry) {
	for b := range l.bands {
		bh := old.bandHashes[b]
		band := &l.bands[b]
		band.mu.Lock()
		ids := band.buckets[bh]
		for i, s := range ids {
			if s == old.seq {
				last := len(ids) - 1
				ids[i] = ids[last]
				ids = ids[:last]
				if len(ids) == 0 {
					delete(band.buckets, bh)
				} else {
					band.buckets[bh] = ids
				}
				break
			}
		}
		band.mu.Unlock()
	}
}

func (l *StreamingLSH) minHash(text string) ([]uint64, bool) {
	if len(text) == 0 {
		return nil, false
	}

	// Use a stack buffer for typical short clinical strings to avoid heap allocations.
	var stackBuf [64]rune
	var runes []rune
	if len(text) <= len(stackBuf) {
		runes = stackBuf[:0]
	} else {
		runes = make([]rune, 0, utf8.RuneCountInString(text))
	}
	for _, r := range text {
		runes = append(runes, r)
	}
	if len(runes) == 0 {
		return nil, false
	}

	sig := make([]uint64, l.numHashes)
	for i := range sig {
		sig[i] = math.MaxUint64
	}

	k := l.cfg.ShingleSize
	limit := len(runes) - k + 1
	if limit < 1 {
		limit = 1
	}

	for i := 0; i < limit; i++ {
		end := i + k
		if end > len(runes) {
			end = len(runes)
		}
		x := hashRunesFNV64a(runes[i:end])
		for j, seed := range l.seeds {
			if v := splitmix64(x ^ seed); v < sig[j] {
				sig[j] = v
			}
		}
	}
	return sig, true
}

func (l *StreamingLSH) hashBands(sig []uint64) []uint64 {
	hashes := make([]uint64, l.cfg.Bands)
	rows := l.cfg.Rows
	for b := 0; b < l.cfg.Bands; b++ {
		h := uint64(fnvOffset64)
		base := b * rows
		for r := 0; r < rows; r++ {
			v := sig[base+r]
			for shift := 0; shift < 64; shift += 8 {
				h ^= (v >> shift) & 0xff
				h *= fnvPrime64
			}
		}
		hashes[b] = h
	}
	return hashes
}

func estimateJaccard(a, b []uint64) float64 {
	matches := 0
	for i := range a {
		if a[i] == b[i] {
			matches++
		}
	}
	return float64(matches) / float64(len(a))
}

func hashRunesFNV64a(runes []rune) uint64 {
	h := uint64(fnvOffset64)
	var buf [utf8.UTFMax]byte
	for _, r := range runes {
		n := utf8.EncodeRune(buf[:], r)
		for i := 0; i < n; i++ {
			h ^= uint64(buf[i])
			h *= fnvPrime64
		}
	}
	return h
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// RunStreamingLSH runs concurrent StreamingLSH candidate selection followed by
// exact SimilarityMeasure verification across numWorkers goroutines.
func RunStreamingLSH(records []types.Record, norm Normalizer, measure SimilarityMeasure, cfg StreamingLSHConfig, numWorkers int) ([]types.SimilarityResult, int) {
	if numWorkers < 1 {
		numWorkers = 1
	}
	names := make(map[string]string, len(records))
	for _, r := range records {
		names[r.ID] = norm.Normalize(r.Attributes["name"])
	}

	idx := NewStreamingLSH(cfg)
	jobs := make(chan types.Record, min(len(records), numWorkers*4))

	var (
		wg         sync.WaitGroup
		resMu      sync.Mutex
		candidates int
		seenPairs  = make(map[[2]string]struct{})
		results    []types.SimilarityResult
	)

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			localCands := 0
			var localRes []types.SimilarityResult
			for r := range jobs {
				name := names[r.ID]
				for _, otherID := range idx.Insert(r.ID, name) {
					localCands++
					if score := measure.Compare(names[otherID], name); score > 0.8 {
						a, b := otherID, r.ID
						if a > b {
							a, b = b, a
						}
						localRes = append(localRes, types.SimilarityResult{
							RecordA:     a,
							RecordB:     b,
							Score:       score,
							Algorithm:   measure.Name(),
							IsDuplicate: true,
						})
					}
				}
			}
			resMu.Lock()
			candidates += localCands
			for _, res := range localRes {
				key := [2]string{res.RecordA, res.RecordB}
				if _, exists := seenPairs[key]; !exists {
					seenPairs[key] = struct{}{}
					results = append(results, res)
				}
			}
			resMu.Unlock()
		}()
	}

	for _, r := range records {
		jobs <- r
	}
	close(jobs)
	wg.Wait()

	return results, candidates
}

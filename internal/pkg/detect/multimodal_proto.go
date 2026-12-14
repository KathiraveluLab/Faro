package detect

import (
	"image"
	"math/bits"
	"strings"
	"sync"
)

// DHash computes a 64-bit horizontal difference hash (perceptual image hash)
// by area-averaging img into a 9x8 grayscale grid and comparing adjacent cells.
func DHash(img image.Image) uint64 {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return 0
	}

	const cols, rows = 9, 8
	var grid [rows][cols]uint64

	for gy := 0; gy < rows; gy++ {
		y0 := bounds.Min.Y + gy*h/rows
		y1 := bounds.Min.Y + (gy+1)*h/rows
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for gx := 0; gx < cols; gx++ {
			x0 := bounds.Min.X + gx*w/cols
			x1 := bounds.Min.X + (gx+1)*w/cols
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sum, count uint64
			switch src := img.(type) {
			case *image.RGBA:
				for y := y0; y < y1 && y < bounds.Max.Y; y++ {
					rowOff := (y - src.Rect.Min.Y) * src.Stride
					for x := x0; x < x1 && x < bounds.Max.X; x++ {
						off := rowOff + (x-src.Rect.Min.X)*4
						r, g, b := uint64(src.Pix[off]), uint64(src.Pix[off+1]), uint64(src.Pix[off+2])
						sum += (299*r + 587*g + 114*b) / 1000
						count++
					}
				}
			case *image.Gray:
				for y := y0; y < y1 && y < bounds.Max.Y; y++ {
					rowOff := (y - src.Rect.Min.Y) * src.Stride
					for x := x0; x < x1 && x < bounds.Max.X; x++ {
						sum += uint64(src.Pix[rowOff+(x-src.Rect.Min.X)])
						count++
					}
				}
			default:
				for y := y0; y < y1 && y < bounds.Max.Y; y++ {
					for x := x0; x < x1 && x < bounds.Max.X; x++ {
						r, g, b, _ := img.At(x, y).RGBA()
						sum += (299*uint64(r) + 587*uint64(g) + 114*uint64(b)) / 1000
						count++
					}
				}
			}
			if count > 0 {
				grid[gy][gx] = sum / count
			}
		}
	}

	var hash uint64
	var bit uint
	for gy := 0; gy < rows; gy++ {
		for gx := 0; gx < cols-1; gx++ {
			if grid[gy][gx] > grid[gy][gx+1] {
				hash |= 1 << bit
			}
			bit++
		}
	}
	return hash
}

// HammingDistance returns the bit-level Hamming distance between two 64-bit hashes.
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// ImageMatch represents a near-duplicate image hit from ImageHashIndex.
type ImageMatch struct {
	ID         string
	Distance   int
	Similarity float64
}

type imageEntry struct {
	id   string
	hash uint64
}

// ImageHashIndex indexes 64-bit perceptual hashes across 4 x 16-bit bands.
// By the pigeonhole principle, any pair with Hamming distance <= 3 shares at
// least one 16-bit band, enabling sub-linear candidate lookup with exact verification.
type ImageHashIndex struct {
	mu      sync.RWMutex
	bands   [4]map[uint16][]int
	entries []imageEntry
}

// NewImageHashIndex constructs an empty 4-band perceptual hash index.
func NewImageHashIndex() *ImageHashIndex {
	idx := &ImageHashIndex{}
	for i := range idx.bands {
		idx.bands[i] = make(map[uint16][]int)
	}
	return idx
}

// Insert indexes a 64-bit perceptual hash and returns previously indexed images
// within maxDist Hamming distance.
func (idx *ImageHashIndex) Insert(id string, hash uint64, maxDist int) []ImageMatch {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	seen := make(map[int]struct{})
	var matches []ImageMatch
	for b := 0; b < 4; b++ {
		key := uint16(hash >> (b * 16))
		for _, pos := range idx.bands[b][key] {
			if _, ok := seen[pos]; ok {
				continue
			}
			seen[pos] = struct{}{}
			cand := idx.entries[pos]
			if cand.id == id {
				continue
			}
			if dist := HammingDistance(hash, cand.hash); dist <= maxDist {
				matches = append(matches, ImageMatch{
					ID:         cand.id,
					Distance:   dist,
					Similarity: 1.0 - float64(dist)/64.0,
				})
			}
		}
	}

	pos := len(idx.entries)
	idx.entries = append(idx.entries, imageEntry{id: id, hash: hash})
	for b := 0; b < 4; b++ {
		key := uint16(hash >> (b * 16))
		idx.bands[b][key] = append(idx.bands[b][key], pos)
	}
	return matches
}

// SpanDelta summarizes duplicated vs. novel text spans between two near-duplicate documents.
type SpanDelta struct {
	NovelSpans     []string
	TotalIncoming  int
	DuplicateSpans int
	DuplicateRatio float64
}

// ExtractNovelSpans splits base and incoming documents into sentence/line spans
// and returns spans from incoming that do not appear in base, preserving novel
// clinical edits inside copy-forward notes.
func ExtractNovelSpans(base, incoming string) SpanDelta {
	baseSpans := splitSpans(base)
	baseSet := make(map[uint64]struct{}, len(baseSpans))
	for _, s := range baseSpans {
		baseSet[hashNormalizedSpan(s)] = struct{}{}
	}

	inSpans := splitSpans(incoming)
	delta := SpanDelta{TotalIncoming: len(inSpans)}
	for _, s := range inSpans {
		if _, exists := baseSet[hashNormalizedSpan(s)]; exists {
			delta.DuplicateSpans++
		} else {
			delta.NovelSpans = append(delta.NovelSpans, s)
		}
	}
	if delta.TotalIncoming > 0 {
		delta.DuplicateRatio = float64(delta.DuplicateSpans) / float64(delta.TotalIncoming)
	}
	return delta
}

func splitSpans(text string) []string {
	var spans []string
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\n', '!', '?':
			if s := strings.TrimSpace(text[start:i]); s != "" {
				spans = append(spans, s)
			}
			start = i + 1
		case '.':
			// Keep decimals (e.g. "98.6", "1.2") intact inside a span.
			if i > 0 && i+1 < len(text) && isASCIIDigit(text[i-1]) && isASCIIDigit(text[i+1]) {
				continue
			}
			if s := strings.TrimSpace(text[start:i]); s != "" {
				spans = append(spans, s)
			}
			start = i + 1
		}
	}
	if start < len(text) {
		if s := strings.TrimSpace(text[start:]); s != "" {
			spans = append(spans, s)
		}
	}
	return spans
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func hashNormalizedSpan(span string) uint64 {
	h := uint64(fnvOffset64)
	inSpace := true
	for i := 0; i < len(span); i++ {
		c := span[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			if !inSpace {
				h ^= ' '
				h *= fnvPrime64
				inSpace = true
			}
			continue
		}
		inSpace = false
		h ^= uint64(c)
		h *= fnvPrime64
	}
	return h
}

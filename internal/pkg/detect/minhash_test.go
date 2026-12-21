package detect

import (
	"math"
	"testing"
)

// exactJaccard computes the true Jaccard similarity of the character shingles
// of a and b, to check MinHash's estimate against.
func exactJaccard(a, b string, k int) float64 {
	shingles := func(s string) map[string]bool {
		r := []rune(s)
		out := map[string]bool{}
		if len(r) <= k {
			out[s] = true
			return out
		}
		for i := 0; i+k <= len(r); i++ {
			out[string(r[i:i+k])] = true
		}
		return out
	}
	sa, sb := shingles(a), shingles(b)
	inter := 0
	for s := range sa {
		if sb[s] {
			inter++
		}
	}
	return float64(inter) / float64(len(sa)+len(sb)-inter)
}

func TestMinHashCompare(t *testing.T) {
	m := NewMinHash(256, 3)
	tests := []struct {
		name string
		a, b string
		want float64
	}{
		{"identical", "aspirin 100mg", "aspirin 100mg", 1.0},
		{"identical non-ASCII", "José Müller", "José Müller", 1.0},
		{"both empty", "", "", 1.0},
		{"one empty", "", "abc", 0.0},
		{"disjoint", "abcdef", "uvwxyz", 0.0},
		{"shorter than a shingle", "ab", "ab", 1.0},
	}
	for _, tt := range tests {
		if got := m.Compare(tt.a, tt.b); math.Abs(got-tt.want) > 0.001 {
			t.Errorf("%s: Compare(%q, %q) = %v, want %v", tt.name, tt.a, tt.b, got, tt.want)
		}
	}
}

func TestMinHashEstimatesJaccard(t *testing.T) {
	m := NewMinHash(256, 3)
	pairs := [][2]string{
		{"the quick brown fox jumps over the lazy dog", "the quick brown fox jumped over the lazy dog"},
		{"acetaminophen 500mg tablet", "acetaminophen 650mg tablet"},
		{"Müller, Jürgen", "Muller, Jurgen"},
	}
	for _, p := range pairs {
		want := exactJaccard(p[0], p[1], 3)
		got := m.Compare(p[0], p[1])
		if math.Abs(got-want) > 0.12 {
			t.Errorf("Compare(%q, %q) = %.3f, exact Jaccard %.3f", p[0], p[1], got, want)
		}
	}
}

func TestMinHashSignatureIsDeterministic(t *testing.T) {
	a, b := NewMinHash(64, 3), NewMinHash(64, 3)
	sa, sb := a.Signature("faro near-duplicate"), b.Signature("faro near-duplicate")
	for i := range sa {
		if sa[i] != sb[i] {
			t.Fatalf("signatures differ at position %d", i)
		}
	}
}

func TestMinHashZeroValueReturnsZero(t *testing.T) {
	var m MinHash
	if got := m.Compare("abc", "abc"); got != 0 {
		t.Errorf("zero-value Compare = %v, want 0", got)
	}
}

func TestMinHashSignatureOfEmptyStringIsNil(t *testing.T) {
	if sig := NewMinHash(16, 3).Signature(""); sig != nil {
		t.Errorf("Signature(\"\") = %v, want nil", sig)
	}
}

func TestMinHashZeroValueSignatureIsNil(t *testing.T) {
	var m MinHash
	if sig := m.Signature("abc"); sig != nil {
		t.Errorf("zero-value Signature = %v, want nil", sig)
	}
}

func TestSignatureSimilarity(t *testing.T) {
	tests := []struct {
		name string
		a, b []uint64
		want float64
	}{
		{"all equal", []uint64{1, 2, 3, 4}, []uint64{1, 2, 3, 4}, 1.0},
		{"half equal", []uint64{1, 2, 3, 4}, []uint64{1, 2, 9, 9}, 0.5},
		{"none equal", []uint64{1, 2}, []uint64{3, 4}, 0.0},
		{"different lengths", []uint64{1, 2}, []uint64{1}, 0.0},
		{"empty", nil, nil, 0.0},
	}
	for _, tt := range tests {
		if got := SignatureSimilarity(tt.a, tt.b); math.Abs(got-tt.want) > 0.001 {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestMinHashCompareMatchesSignatureSimilarity(t *testing.T) {
	m := NewMinHash(128, 3)
	a, b := "acetaminophen 500mg", "acetaminophen 650mg"
	want := SignatureSimilarity(m.Signature(a), m.Signature(b))
	if got := m.Compare(a, b); got != want {
		t.Errorf("Compare = %v, SignatureSimilarity = %v", got, want)
	}
}

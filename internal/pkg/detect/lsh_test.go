package detect

import (
	"math"
	"reflect"
	"testing"
)

// newTestIndex builds a MinHash and LSH pair that fit together:
// 32 bands x 4 rows = 128 signature values.
func newTestIndex() (*MinHash, *LSH) {
	return NewMinHash(128, 3), NewLSH(32, 4)
}

func TestLSHCandidatePairs(t *testing.T) {
	m, l := newTestIndex()
	records := map[string]string{
		"r1": "the quick brown fox jumps over the lazy dog",
		"r2": "the quick brown fox jumped over the lazy dog", // near-duplicate of r1
		"r3": "acetaminophen 500mg tablet",                   // unrelated
		"r4": "José Müller, Pune",
	}
	for id, text := range records {
		if err := l.Add(id, m.Signature(text)); err != nil {
			t.Fatalf("Add(%s): %v", id, err)
		}
	}
	got := l.CandidatePairs()
	want := [][2]string{{"r1", "r2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CandidatePairs = %v, want %v", got, want)
	}
}

func TestLSHIdenticalTextIsCandidate(t *testing.T) {
	m, l := newTestIndex()
	for _, id := range []string{"a", "b"} {
		if err := l.Add(id, m.Signature("José Müller")); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.CandidatePairs(); !reflect.DeepEqual(got, [][2]string{{"a", "b"}}) {
		t.Errorf("CandidatePairs = %v", got)
	}
}

func TestLSHQuery(t *testing.T) {
	m, l := newTestIndex()
	l.Add("r1", m.Signature("the quick brown fox jumps over the lazy dog"))
	l.Add("r3", m.Signature("acetaminophen 500mg tablet"))
	got, err := l.Query(m.Signature("the quick brown fox jumped over the lazy dog"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"r1"}) {
		t.Errorf("Query = %v, want [r1]", got)
	}
	none, _ := l.Query(m.Signature("completely different text here"))
	if len(none) != 0 {
		t.Errorf("Query for unrelated text = %v, want none", none)
	}
}

func TestLSHRejectsWrongSignatureLength(t *testing.T) {
	m, l := newTestIndex()
	if err := l.Add("x", nil); err == nil {
		t.Error("Add(nil signature) should return an error")
	}
	if err := l.Add("x", NewMinHash(64, 3).Signature("abc")); err == nil {
		t.Error("Add(wrong length) should return an error")
	}
	if _, err := l.Query(NewMinHash(64, 3).Signature("abc")); err == nil {
		t.Error("Query(wrong length) should return an error")
	}
	if err := l.Add("ok", m.Signature("abc")); err != nil {
		t.Errorf("Add(valid) returned %v", err)
	}
}

func TestLSHThreshold(t *testing.T) {
	// (1/32)^(1/4) is about 0.42
	if got := NewLSH(32, 4).Threshold(); math.Abs(got-0.4204) > 0.001 {
		t.Errorf("Threshold(32,4) = %v, want about 0.4204", got)
	}
}

func TestLSHZeroArgumentsFallBackToOne(t *testing.T) {
	l := NewLSH(0, -1)
	if err := l.Add("a", []uint64{7}); err != nil {
		t.Errorf("Add on 1x1 index: %v", err)
	}
}

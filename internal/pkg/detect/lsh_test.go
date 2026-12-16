package detect

import (
	"fmt"
	"testing"

	"faro/internal/pkg/types"
)

func TestNewLSHIndexValidation(t *testing.T) {
	if _, err := NewLSHIndex(0, 4, 3); err == nil {
		t.Fatal("expected error for bands <= 0")
	}
	if _, err := NewLSHIndex(16, 0, 3); err == nil {
		t.Fatal("expected error for rows <= 0")
	}
	if _, err := NewLSHIndex(16, 4, 0); err == nil {
		t.Fatal("expected error for shingleSize <= 0")
	}
}

func TestLSHIndexIncrementalRecall(t *testing.T) {
	// Compare LSH candidate filtering + Levenshtein verification against
	// exhaustive pairwise Levenshtein on synthetic clinical records.
	records := synthRecords(250)
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}

	want := map[[2]string]float64{}
	for i := 0; i < len(records); i++ {
		for j := i + 1; j < len(records); j++ {
			a := norm.Normalize(records[i].Attributes["name"])
			b := norm.Normalize(records[j].Attributes["name"])
			if score := measure.Compare(a, b); score > 0.8 {
				want[[2]string{records[i].ID, records[j].ID}] = score
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("reference found no duplicate pairs")
	}

	// 20 bands * 4 rows = 80 permutations gives high recall for Jaccard >= 0.65.
	idx, err := NewLSHIndex(20, 4, 3)
	if err != nil {
		t.Fatalf("NewLSHIndex: %v", err)
	}

	got := idx.Run(records, norm, measure, 0.8)
	if len(got) == 0 {
		t.Fatal("Run returned 0 duplicates")
	}

	// Every returned pair must be a true positive from the reference set.
	for _, r := range got {
		key := [2]string{r.RecordA, r.RecordB}
		if r.RecordA > r.RecordB {
			key = [2]string{r.RecordB, r.RecordA}
		}
		if _, ok := want[key]; !ok {
			t.Errorf("false positive returned: %+v", r)
		}
		if !r.IsDuplicate || r.Score <= 0.8 {
			t.Errorf("invalid result fields: %+v", r)
		}
	}

	recall := float64(len(got)) / float64(len(want))
	t.Logf("LSH recall on synthRecords(250): %d/%d (%.1f%%)", len(got), len(want), recall*100)
	if recall < 0.80 {
		t.Fatalf("recall %.2f below minimum 0.80", recall)
	}
}

func TestLSHIndexEmptyAndSingleRecord(t *testing.T) {
	idx, err := NewLSHIndex(16, 4, 3)
	if err != nil {
		t.Fatalf("NewLSHIndex: %v", err)
	}
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}

	if got := idx.Run(nil, norm, measure, 0.8); len(got) != 0 {
		t.Fatalf("expected 0 results for nil records, got %d", len(got))
	}
	one := []types.Record{{ID: "R1", Attributes: map[string]string{"name": "ASA 81mg"}}}
	if got := idx.Run(one, norm, measure, 0.8); len(got) != 0 {
		t.Fatalf("expected 0 results for 1 record, got %d", len(got))
	}
}

func BenchmarkLSHRun(b *testing.B) {
	for _, n := range []int{250, 500, 1000, 2000} {
		records := synthRecords(n)
		norm := NewClinicalNormalizer()
		measure := Levenshtein{}
		b.Run(fmt.Sprintf("records=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				idx, _ := NewLSHIndex(20, 4, 3)
				idx.Run(records, norm, measure, 0.8)
			}
		})
	}
}

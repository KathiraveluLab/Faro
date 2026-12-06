package detect

import (
	"fmt"
	"math/rand"
	"testing"

	"faro/internal/pkg/types"
)

func TestLSHEdgeCases(t *testing.T) {
	t.Run("identical names collide", func(t *testing.T) {
		for _, name := range []string{"aspirin 81mg tab", "ab", "x", "é"} {
			idx := NewLSH()
			idx.Add("a", name)
			if got := idx.Add("b", name); len(got) != 1 || got[0] != "a" {
				t.Errorf("Add(%q) = %q, want [a]", name, got)
			}
		}
	})

	t.Run("empty name never matches", func(t *testing.T) {
		idx := NewLSH()
		if got := idx.Add("a", ""); len(got) != 0 {
			t.Errorf("first empty Add = %q, want none", got)
		}
		if got := idx.Add("b", ""); len(got) != 0 {
			t.Errorf("second empty Add = %q, want none", got)
		}
	})

	t.Run("own ID is never returned", func(t *testing.T) {
		idx := NewLSH()
		idx.Add("a", "metformin 500mg tab")
		if got := idx.Add("a", "metformin 500mg tab"); len(got) != 0 {
			t.Errorf("re-adding a = %q, want none", got)
		}
	})

	t.Run("no duplicate IDs", func(t *testing.T) {
		idx := NewLSH()
		for i := range 5 {
			idx.Add(fmt.Sprint(i), "lisinopril 10mg tab")
		}
		got := idx.Add("new", "lisinopril 10mg tab")
		seen := map[string]bool{}
		for _, id := range got {
			if seen[id] {
				t.Errorf("ID %q returned twice in %q", id, got)
			}
			seen[id] = true
		}
		if len(got) != 5 {
			t.Errorf("got %d IDs, want 5", len(got))
		}
	})
}

// plantedRecords returns base drug names plus perturbed copies of each: a
// one-letter typo, changed spacing with "milligram", and the acronym form.
func plantedRecords(bases int) []types.Record {
	rng := rand.New(rand.NewSource(1))
	drugs := []string{"atorvastatin", "metformin", "lisinopril", "amoxicillin", "omeprazole", "simvastatin",
		"losartan", "gabapentin", "sertraline", "levothyroxine", "amlodipine", "metoprolol",
		"aspirin", "acetaminophen", "hydrochlorothiazide"}
	acronyms := map[string]string{"aspirin": "ASA", "acetaminophen": "APAP", "hydrochlorothiazide": "HCTZ"}
	doses := []int{5, 10, 20, 25, 40, 50, 81, 100, 250, 500}
	forms := []string{"tab", "cap", "tablet", "oral solution"}

	var records []types.Record
	add := func(name string) {
		records = append(records, types.Record{ID: fmt.Sprintf("P%04d", len(records)), Attributes: map[string]string{"name": name}})
	}
	for range bases {
		drug, dose, form := drugs[rng.Intn(len(drugs))], doses[rng.Intn(len(doses))], forms[rng.Intn(len(forms))]
		typo := []byte(drug)
		typo[rng.Intn(len(typo))] = byte('a' + rng.Intn(26))

		add(fmt.Sprintf("%s %dmg %s", drug, dose, form))
		add(fmt.Sprintf("%s %d mg %s", typo, dose, form))
		add(fmt.Sprintf("%s  %d milligram  %s", drug, dose, form))
		if a, ok := acronyms[drug]; ok {
			add(fmt.Sprintf("%s %dmg %s", a, dose, form))
		}
	}
	return records
}

func TestLSHRecall(t *testing.T) {
	records := plantedRecords(200)
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}

	names := make([]string, len(records))
	for i, r := range records {
		names[i] = norm.Normalize(r.Attributes["name"])
	}
	truth := 0
	for i := range records {
		for j := i + 1; j < len(records); j++ {
			if measure.Compare(names[i], names[j]) > 0.8 {
				truth++
			}
		}
	}
	if truth == 0 {
		t.Fatal("no ground-truth pairs; planted data is too sparse")
	}

	candidates, found := lshThenLevenshtein(records, norm, measure)
	n := len(records)
	recall := float64(len(found)) / float64(truth)
	t.Logf("records=%d all pairs=%d truth=%d candidates=%d (%.2f%%) recall=%.4f",
		n, n*(n-1)/2, truth, candidates, 100*float64(candidates)/float64(n*(n-1)/2), recall)
	// 32x4 bands measured 0.958 here; 16x8 drops to 0.46.
	if recall < 0.95 {
		t.Errorf("recall = %.4f, want >= 0.95", recall)
	}
	// Measured 7.21% of pairs; an index that buckets everything together would return 100%.
	if pairs := n * (n - 1) / 2; candidates > pairs*15/100 {
		t.Errorf("candidates = %d of %d pairs, want <= 15%%", candidates, pairs)
	}
}

func BenchmarkLSHThenLevenshtein(b *testing.B) {
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}
	for _, n := range []int{1000, 5000, 10000} {
		records := synthRecords(n)
		truth := len(NewOrchestrator(measure, norm, 4).Run(records))

		b.Run(fmt.Sprintf("records=%d/all-pairs", n), func(b *testing.B) {
			o := NewOrchestrator(measure, norm, 4)
			for range b.N {
				o.Run(records)
			}
		})
		b.Run(fmt.Sprintf("records=%d/lsh", n), func(b *testing.B) {
			var candidates int
			var found map[[2]string]bool
			for range b.N {
				candidates, found = lshThenLevenshtein(records, norm, measure)
			}
			b.ReportMetric(float64(candidates), "candidates")
			b.ReportMetric(100*float64(candidates)/float64(n*(n-1)/2), "%pairs")
			b.ReportMetric(float64(len(found))/float64(truth), "recall")
		})
	}
}

// lshThenLevenshtein runs Levenshtein only on LSH candidates and returns the
// candidate count and the pairs that pass Run's > 0.8 rule.
func lshThenLevenshtein(records []types.Record, norm Normalizer, measure SimilarityMeasure) (int, map[[2]string]bool) {
	idx := NewLSH()
	names := make(map[string]string, len(records))
	found := map[[2]string]bool{}
	candidates := 0
	for _, r := range records {
		name := norm.Normalize(r.Attributes["name"])
		names[r.ID] = name
		for _, other := range idx.Add(r.ID, name) {
			candidates++
			if measure.Compare(names[other], name) > 0.8 {
				found[pairKey(other, r.ID)] = true
			}
		}
	}
	return candidates, found
}

func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

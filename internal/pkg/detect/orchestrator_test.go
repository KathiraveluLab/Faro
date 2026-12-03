package detect

import (
	"fmt"
	"math/rand"
	"testing"

	"faro/internal/pkg/types"
)

func synthRecords(n int) []types.Record {
	rng := rand.New(rand.NewSource(1))
	drugs := []string{"atorvastatin", "metformin", "lisinopril", "ASA", "APAP", "HCTZ", "amoxicillin", "omeprazole"}
	doses := []string{"10mg", "20 mg", "40mg", "500 milligram", "1 gram", "81 mg"}
	forms := []string{"tab", "cap", "inj"}
	records := make([]types.Record, n)
	for i := range records {
		name := fmt.Sprintf("%s %s %s %05d",
			drugs[rng.Intn(len(drugs))], doses[rng.Intn(len(doses))], forms[rng.Intn(len(forms))], rng.Intn(100000))
		records[i] = types.Record{ID: fmt.Sprintf("R%04d", i), Attributes: map[string]string{"name": name}}
	}
	return records
}

func TestRunMatchesPairwise(t *testing.T) {
	records := synthRecords(150)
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
		t.Fatal("reference found no duplicate pairs; synthetic data is too sparse")
	}

	got := NewOrchestrator(measure, norm, 4).Run(records)
	if len(got) != len(want) {
		t.Fatalf("Run flagged %d pairs, reference flagged %d", len(got), len(want))
	}
	for _, r := range got {
		score, ok := want[[2]string{r.RecordA, r.RecordB}]
		if !ok || score != r.Score || r.Algorithm != measure.Name() || !r.IsDuplicate {
			t.Errorf("unexpected result %+v (reference score %v, found %v)", r, score, ok)
		}
	}
}

func BenchmarkOrchestratorRun(b *testing.B) {
	for _, n := range []int{250, 500, 1000, 2000} {
		records := synthRecords(n)
		b.Run(fmt.Sprintf("records=%d", n), func(b *testing.B) {
			o := NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), 4)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				o.Run(records)
			}
		})
	}
}

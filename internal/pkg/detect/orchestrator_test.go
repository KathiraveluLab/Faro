package detect

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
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
		records[i] = types.Record{ID: fmt.Sprintf("R%04d", i), Attributes: map[string]string{"patient": "Jane Smith", "name": name}}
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
			// The second field in each normalized synthetic name is its dose.
			if strings.Fields(a)[1] != strings.Fields(b)[1] {
				continue
			}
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

// realNameRecords uses real product names from the openFDA NDC directory
// (https://open.fda.gov/data/ndc/). The patients are made up, and every third
// record repeats an earlier one with a typo or other spacing.
func realNameRecords(tb testing.TB, n, patients int) []types.Record {
	data, err := os.ReadFile("testdata/ndc_names.txt")
	if err != nil {
		tb.Fatal(err)
	}
	names := strings.Split(strings.TrimSpace(string(data)), "\n")
	rng := rand.New(rand.NewSource(7))
	records := make([]types.Record, n)
	for i := range records {
		name, patient := names[rng.Intn(len(names))], fmt.Sprintf("Patient %d", rng.Intn(patients))
		if i > 0 && i%3 == 0 {
			old := records[rng.Intn(i)].Attributes
			typo := []byte(old["name"])
			typo[rng.Intn(len(typo))] = byte('a' + rng.Intn(26))
			name, patient = strings.ReplaceAll(string(typo), " mg", "mg"), old["patient"]
		}
		records[i] = types.Record{ID: fmt.Sprintf("N%05d", i), Attributes: map[string]string{"patient": patient, "name": name}}
	}
	return records
}

func TestRunKeepsRecordOrder(t *testing.T) {
	records := realNameRecords(t, 400, 10)
	prepared := make([]PreparedRecord, len(records))
	for i, r := range records {
		prepared[i] = Prepare(r, NewClinicalNormalizer())
	}
	var want []types.SimilarityResult
	for i := range records {
		for j := i + 1; j < len(records); j++ {
			if score := prepared[i].Score(prepared[j], Levenshtein{}); score > 0.8 {
				want = append(want, types.SimilarityResult{RecordA: records[i].ID, RecordB: records[j].ID, Score: score, Algorithm: "Levenshtein", IsDuplicate: true})
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("no duplicate pairs to compare")
	}
	for _, workers := range []int{1, 4, 500} {
		if got := NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), workers).Run(records); !slices.Equal(got, want) {
			t.Errorf("workers=%d: got %d results that differ from the %d expected ones", workers, len(got), len(want))
		}
	}
}

func BenchmarkRunRealNames(b *testing.B) {
	for _, size := range []struct{ records, patients int }{{2000, 1}, {4000, 200}} {
		records := realNameRecords(b, size.records, size.patients)
		b.Run(fmt.Sprintf("records=%d/patients=%d", size.records, size.patients), func(b *testing.B) {
			o := NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), 4)
			b.ReportAllocs()
			for b.Loop() {
				o.Run(records)
			}
		})
	}
}

func TestRunWithNonPositiveWorkers(t *testing.T) {
	records := []types.Record{
		{ID: "a", Attributes: map[string]string{"name": "ASA 81mg"}},
		{ID: "b", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
		{ID: "c", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
		{ID: "d", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
		{ID: "e", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
		{ID: "f", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
	}
	for _, workers := range []int{0, -1} {
		o := NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), workers)
		if got := o.Run(records); len(got) != 15 {
			t.Errorf("workers=%d: got %d matches, want 15", workers, len(got))
		}
	}
}

func TestMedicationPairs(t *testing.T) {
	o := NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), 2)
	for _, tc := range []struct {
		a, b, patientB string
		match          bool
	}{
		{"Atorvastatin 20mg", "Atorvastatin 20mg", "Bob", false},
		{"Atorvastatin 20mg", "Atorvastatin 40mg", "Alice", false},
		{"Metformin 500mg", "Metformin 850 mg", "Alice", false},
		{"Warfarin 1.5 mg", "Warfarin 2.5 mg", "Alice", false},
		{"Warfarin .5 mg", "Warfarin 5 mg", "Alice", false},
		{"Potassium chloride 10 mEq", "Potassium chloride 20 mEq", "Alice", false},
		{"Metformin 500mg", "Glucophage 500 mg", " alice ", true},
		{"Lisinopril 10mg", "Prinivil 10 mg", "Alice", true},
		{"Atorvastatin 20mg", "Lipitor 20 mg", "Alice", true},
		{"Amoxicillin 500mg", "Amoxil 500 mg", "Alice", true},
		{"Ibuprofen 400mg", "Advil 400 mg", "Alice", true},
		{"Atorvastatin 40mg", "Atorvastaten 40 mg", "Alice", true},
		{"ASA 81mg", "Aspirin 81 mg", "", true},
		{"Advil PM 400mg", "Ibuprofen 400mg", "Alice", false},
	} {
		got := o.Run([]types.Record{
			{ID: "a", Attributes: map[string]string{"patient": "Alice", "name": tc.a}},
			{ID: "b", Attributes: map[string]string{"patient": tc.patientB, "name": tc.b}},
		})
		if (len(got) > 0) != tc.match {
			t.Errorf("%q vs %q (patient %q): got %v, want match %t", tc.a, tc.b, tc.patientB, got, tc.match)
		}
	}
}

func TestRunMarksMatchesWithNoPatient(t *testing.T) {
	record := func(id, patient string) types.Record {
		return types.Record{ID: id, Attributes: map[string]string{"patient": patient, "name": "Metformin 500mg"}}
	}
	for _, missing := range []string{"", "  ", "N/A", "unknown", "NA", "None", " null "} {
		got := map[[2]string]types.SimilarityResult{}
		for _, r := range NewOrchestrator(Levenshtein{}, NewClinicalNormalizer(), 2).Run([]types.Record{
			record("a", "Jane Smith"),
			record("b", "jane smith"),
			record("c", "John Doe"),
			record("d", missing),
			record("e", missing),
		}) {
			got[pairKey(r.RecordA, r.RecordB)] = r
		}

		if len(got) != 8 {
			t.Errorf("%q: got %d matches, want 8: %v", missing, len(got), got)
		}
		for pair, r := range got {
			known := pair == pairKey("a", "b")
			if r.IsDuplicate != known || r.PatientUnknown == known {
				t.Errorf("%q: %v has IsDuplicate %v and PatientUnknown %v", missing, pair, r.IsDuplicate, r.PatientUnknown)
			}
		}
	}
}

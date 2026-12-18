package quality

import (
	"reflect"
	"testing"

	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"
)

func makeSuite(t testing.TB, seed int64, rounds int) Suite {
	t.Helper()
	suite, err := Generate(seed, rounds)
	if err != nil {
		t.Fatal(err)
	}
	return suite
}

func TestGenerateIsSeeded(t *testing.T) {
	first := makeSuite(t, 13, 4)
	if !reflect.DeepEqual(first, makeSuite(t, 13, 4)) {
		t.Fatal("same seed produced different inputs or labels")
	}
	if reflect.DeepEqual(first.records, makeSuite(t, 14, 4).records) {
		t.Fatal("different seeds produced identical inputs")
	}
	if len(first.labels) != 4*len(scenarios) || len(first.records) != 2*len(first.labels) {
		t.Fatal("expected two records and a label per scenario per round")
	}
	for _, rounds := range []int{0, MaxRounds + 1} {
		if _, err := Generate(13, rounds); err == nil {
			t.Errorf("Generate accepted %d rounds", rounds)
		}
	}
}

func TestScoreCountsEachPairOnce(t *testing.T) {
	suite := makeSuite(t, 13, 1)
	var positive, negative pair
	for key, category := range suite.labels {
		switch scenarios[category].name {
		case "typo":
			positive = key
		case "different-patient":
			negative = key
		}
	}
	rows, got, err := suite.score([]types.SimilarityResult{
		{RecordA: positive[0], RecordB: positive[1], IsDuplicate: true},
		{RecordA: positive[1], RecordB: positive[0], IsDuplicate: true},
		{RecordA: negative[0], RecordB: negative[1], IsDuplicate: true},
		{RecordA: positive[0], RecordB: negative[0], IsDuplicate: true},
		{RecordA: positive[1], RecordB: negative[1], IsDuplicate: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{TruePositive: 1, FalsePositive: 2, FalseNegative: 4, TrueNegative: suite.candidatePairs() - 7}
	if got != want || rows[len(rows)-1].FalsePositive != 1 {
		t.Fatalf("counts = %+v, want %+v with one false positive under other-pairs", got, want)
	}
	if got.Precision() != 1.0/3 || got.Recall() != 0.2 || got.F1() != 0.25 {
		t.Errorf("unexpected metrics: precision=%v recall=%v F1=%v", got.Precision(), got.Recall(), got.F1())
	}
	if _, _, err := suite.score([]types.SimilarityResult{{RecordA: positive[0], RecordB: "unknown", IsDuplicate: true}}); err == nil {
		t.Error("score accepted a prediction for an unknown ID")
	}
	if empty := (Counts{}); empty.Precision() != 0 || empty.Recall() != 0 || empty.F1() != 0 {
		t.Error("zero-denominator metrics must be zero")
	}
}

func TestEvaluateMatchesAcrossWorkerCounts(t *testing.T) {
	suite := makeSuite(t, 13, 3)
	one, err := suite.Evaluate(1)
	if err != nil {
		t.Fatal(err)
	}
	many, err := suite.Evaluate(4)
	if err != nil {
		t.Fatal(err)
	}
	if len(many.Measurements) != 2 || one.Pairs != suite.candidatePairs() {
		t.Fatalf("unexpected report: %+v", many)
	}
	for i, m := range many.Measurements {
		if !reflect.DeepEqual(m.Breakdown, one.Measurements[i].Breakdown) || m.Counts != one.Measurements[i].Counts {
			t.Errorf("%s reported different outcomes with 1 and 4 workers", m.Algorithm)
		}
		if m.TruePositive+m.FalsePositive+m.FalseNegative+m.TrueNegative != many.Pairs {
			t.Errorf("%s counts do not account for all candidate pairs", m.Algorithm)
		}
	}
}

func BenchmarkDetectionQuality(b *testing.B) {
	suite := makeSuite(b, DefaultSeed, DefaultRounds)
	for _, measure := range defaultMeasures() {
		b.Run(measure.Name(), func(b *testing.B) {
			orchestrator := detect.NewOrchestrator(measure, detect.NewClinicalNormalizer(), DefaultWorkers)
			var results []types.SimilarityResult
			b.ReportAllocs()
			for b.Loop() {
				results = orchestrator.Run(suite.records)
			}
			_, counts, err := suite.score(results)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(counts.Precision(), "precision")
			b.ReportMetric(counts.Recall(), "recall")
			b.ReportMetric(counts.F1(), "F1")
			b.ReportMetric(float64(suite.candidatePairs())*float64(b.N)/b.Elapsed().Seconds(), "pairs/sec")
		})
	}
}

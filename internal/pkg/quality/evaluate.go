package quality

import (
	"fmt"
	"time"

	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"
)

// Counts summarizes the outcomes for unordered record pairs.
type Counts struct {
	TruePositive  int `json:"true_positives"`
	FalsePositive int `json:"false_positives"`
	FalseNegative int `json:"false_negatives"`
	TrueNegative  int `json:"true_negatives"`
}

func (c *Counts) add(other Counts) {
	c.TruePositive += other.TruePositive
	c.FalsePositive += other.FalsePositive
	c.FalseNegative += other.FalseNegative
	c.TrueNegative += other.TrueNegative
}

func (c Counts) Precision() float64 { return ratio(c.TruePositive, c.TruePositive+c.FalsePositive) }
func (c Counts) Recall() float64    { return ratio(c.TruePositive, c.TruePositive+c.FalseNegative) }
func (c Counts) F1() float64 {
	return ratio(2*c.TruePositive, 2*c.TruePositive+c.FalsePositive+c.FalseNegative)
}

func ratio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}

type Breakdown struct {
	Scenario string `json:"scenario"`
	Counts
}

type Measurement struct {
	Algorithm string `json:"algorithm"`
	Counts
	Precision      float64       `json:"precision"`
	Recall         float64       `json:"recall"`
	F1             float64       `json:"f1"`
	Elapsed        time.Duration `json:"elapsed_ns"`
	PairsPerSecond float64       `json:"pairs_per_second"`
	Breakdown      []Breakdown   `json:"breakdown"`
}

type Report struct {
	Seed         int64         `json:"seed"`
	Rounds       int           `json:"rounds"`
	Workers      int           `json:"workers"`
	Records      int           `json:"records"`
	Pairs        int           `json:"candidate_pairs"`
	Measurements []Measurement `json:"measurements"`
}

func defaultMeasures() []detect.SimilarityMeasure {
	return []detect.SimilarityMeasure{detect.Levenshtein{}, detect.NewMinHash(0, 0)}
}

func (s Suite) candidatePairs() int {
	return len(s.records) * (len(s.records) - 1) / 2
}

// Evaluate runs the production orchestrator with each supported measure.
func (s Suite) Evaluate(workers int) (Report, error) {
	if workers < 1 || len(s.records) == 0 {
		return Report{}, fmt.Errorf("evaluation requires a generated suite and at least one worker")
	}
	report := Report{
		Seed: s.seed, Rounds: s.rounds, Workers: min(workers, len(s.records)),
		Records: len(s.records), Pairs: s.candidatePairs(),
	}
	for _, measure := range defaultMeasures() {
		orchestrator := detect.NewOrchestrator(measure, detect.NewClinicalNormalizer(), report.Workers)
		start := time.Now()
		results := orchestrator.Run(s.records)
		elapsed := time.Since(start)
		breakdown, counts, err := s.score(results)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", measure.Name(), err)
		}
		measurement := Measurement{
			Algorithm: measure.Name(), Counts: counts, Breakdown: breakdown, Elapsed: elapsed,
			Precision: counts.Precision(), Recall: counts.Recall(), F1: counts.F1(),
		}
		if elapsed > 0 {
			measurement.PairsPerSecond = float64(report.Pairs) / elapsed.Seconds()
		}
		report.Measurements = append(report.Measurements, measurement)
	}
	return report, nil
}

func (s Suite) score(results []types.SimilarityResult) ([]Breakdown, Counts, error) {
	breakdown := make([]Breakdown, len(scenarios)+1)
	for i, scenario := range scenarios {
		breakdown[i].Scenario = scenario.name
	}
	otherPairs := len(scenarios)
	breakdown[otherPairs] = Breakdown{
		Scenario: "other-pairs",
		Counts:   Counts{TrueNegative: s.candidatePairs() - len(s.labels)},
	}
	for _, category := range s.labels {
		if scenarios[category].duplicate {
			breakdown[category].FalseNegative++
		} else {
			breakdown[category].TrueNegative++
		}
	}
	ids := make(map[string]bool, len(s.records))
	for _, record := range s.records {
		ids[record.ID] = true
	}
	seen := make(map[pair]bool, len(results))
	for _, result := range results {
		if !result.IsDuplicate {
			continue
		}
		key := orderedPair(result.RecordA, result.RecordB)
		if key[0] == key[1] || !ids[key[0]] || !ids[key[1]] {
			return nil, Counts{}, fmt.Errorf("invalid predicted pair %q/%q", key[0], key[1])
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		category, labeled := s.labels[key]
		if labeled && scenarios[category].duplicate {
			breakdown[category].TruePositive++
			breakdown[category].FalseNegative--
			continue
		}
		if !labeled {
			category = otherPairs
		}
		breakdown[category].FalsePositive++
		breakdown[category].TrueNegative--
	}
	var total Counts
	for _, row := range breakdown {
		total.add(row.Counts)
	}
	return breakdown, total, nil
}

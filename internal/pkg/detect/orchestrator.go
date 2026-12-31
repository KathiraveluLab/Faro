package detect

import (
	"faro/internal/pkg/types"
	"slices"
	"sync"
	"sync/atomic"
)

// Job represents a pair of records to be compared by a worker.
type Job struct {
	RecordA types.Record
	RecordB types.Record
}

// Orchestrator manages a pool of workers for concurrent duplicate detection.
type Orchestrator struct {
	Measure    SimilarityMeasure
	Normalizer Normalizer
	NumWorkers int
}

func NewOrchestrator(measure SimilarityMeasure, norm Normalizer, workers int) *Orchestrator {
	return &Orchestrator{
		Measure:    measure,
		Normalizer: norm,
		NumWorkers: workers,
	}
}

// Run executes the detection process in parallel. Results are in record order.
func (o *Orchestrator) Run(records []types.Record) []types.SimilarityResult {
	// Normalize each record once instead of once per pair.
	prepared := make([]PreparedRecord, len(records))
	for i, r := range records {
		prepared[i] = Prepare(r, o.Normalizer)
	}

	// Each record writes only to its own row, so the workers need no lock.
	rows := make([][]types.SimilarityResult, len(records))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(1, o.NumWorkers) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Take the next free record until there are none left. Early records
			// have more pairs than late ones, so fixed shares would be uneven.
			for i := int(next.Add(1)) - 1; i < len(records); i = int(next.Add(1)) - 1 {
				rows[i] = o.matches(i, records, prepared)
			}
		}()
	}
	wg.Wait()

	return slices.Concat(rows...)
}

// matches compares record i with every later record.
func (o *Orchestrator) matches(i int, records []types.Record, prepared []PreparedRecord) []types.SimilarityResult {
	var found []types.SimilarityResult
	for j := i + 1; j < len(records); j++ {
		score := prepared[i].Score(prepared[j], o.Measure)

		if score > 0.8 {
			unknown := prepared[i].PatientUnknown(prepared[j])
			found = append(found, types.SimilarityResult{
				RecordA:        records[i].ID,
				RecordB:        records[j].ID,
				Score:          score,
				Algorithm:      o.Measure.Name(),
				IsDuplicate:    !unknown,
				PatientUnknown: unknown,
			})
		}
	}
	return found
}

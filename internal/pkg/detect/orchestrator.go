package detect

import (
	"faro/internal/pkg/types"
	"slices"
	"sync"
	"sync/atomic"
)

// Job holds two blocks of records to compare. Without RecordsB, RecordsA is compared with itself.
type Job struct {
	RecordsA []types.Record
	RecordsB []types.Record `json:",omitempty"`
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
	prepared := o.prepare(records)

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
				rows[i] = o.matches(i, i+1, records, prepared)
			}
		}()
	}
	wg.Wait()

	return slices.Concat(rows...)
}

func (o *Orchestrator) RunJob(job Job, progress func()) []types.SimilarityResult {
	records := slices.Concat(job.RecordsA, job.RecordsB)
	prepared := o.prepare(records)
	var found []types.SimilarityResult
	for i := range job.RecordsA {
		progress()
		first := len(job.RecordsA)
		if len(job.RecordsB) == 0 {
			first = i + 1
		}
		found = append(found, o.matches(i, first, records, prepared)...)
	}
	return found
}

func (o *Orchestrator) prepare(records []types.Record) []PreparedRecord {
	// Normalize each record once instead of once per pair.
	prepared := make([]PreparedRecord, len(records))
	for i, r := range records {
		prepared[i] = Prepare(r, o.Normalizer)
	}
	return prepared
}

// matches compares record i with the records from first on.
func (o *Orchestrator) matches(i, first int, records []types.Record, prepared []PreparedRecord) []types.SimilarityResult {
	var found []types.SimilarityResult
	for j := first; j < len(records); j++ {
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

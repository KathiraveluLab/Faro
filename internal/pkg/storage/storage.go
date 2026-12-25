package storage

import (
	"errors"
	"faro/internal/pkg/types"
)

var (
	// ErrRecordNotFound is returned when a requested record ID does not exist.
	ErrRecordNotFound = errors.New("record not found")
	// ErrEmptyRecordID is returned when a record or duplicate pair has an empty ID.
	ErrEmptyRecordID = errors.New("record id must not be empty")
)

// Store defines the interface for hybrid storage (In-memory + KV).
type Store interface {
	// PutRecord saves a record to the persistent store.
	PutRecord(record types.Record) error
	// GetRecord retrieves a record from the store.
	GetRecord(id string) (types.Record, error)
	// PutDuplicate marks two records as duplicates. A pair that was resolved
	// stays resolved when it is found again.
	PutDuplicate(result types.SimilarityResult) error
	// ListRecords returns a slice of records for processing.
	ListRecords() ([]types.Record, error)
	// GetDuplicates retrieves all found duplicates.
	GetDuplicates() ([]types.SimilarityResult, error)
	// Close simplifies resource management.
	Close() error
}

// duplicateKey returns a canonical key for an unordered record ID pair.
func duplicateKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + ":" + b
}

// resolvedBefore reports whether old is the same pair as result and was
// resolved. IDs can contain ":", so two different pairs can share a key.
func resolvedBefore(old, result types.SimilarityResult) bool {
	samePair := old.RecordA == result.RecordA && old.RecordB == result.RecordB ||
		old.RecordA == result.RecordB && old.RecordB == result.RecordA
	return old.Resolved && samePair
}

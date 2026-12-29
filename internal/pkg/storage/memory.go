package storage

import (
	"faro/internal/pkg/types"
	"fmt"
	"maps"
	"sync"
)

// MemoryStore is an in-memory implementation of the Store interface.
type MemoryStore struct {
	mu         sync.RWMutex
	records    map[string]types.Record
	duplicates map[string]types.SimilarityResult
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		records:    make(map[string]types.Record),
		duplicates: make(map[string]types.SimilarityResult),
	}
}

func (m *MemoryStore) PutRecord(record types.Record) error {
	if record.ID == "" {
		return ErrEmptyRecordID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	record.Attributes = maps.Clone(record.Attributes)
	m.records[record.ID] = record
	return nil
}

func (m *MemoryStore) GetRecord(id string) (types.Record, error) {
	if id == "" {
		return types.Record{}, ErrEmptyRecordID
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	record, ok := m.records[id]
	if !ok {
		return types.Record{}, fmt.Errorf("%w: %s", ErrRecordNotFound, id)
	}
	record.Attributes = maps.Clone(record.Attributes)
	return record, nil
}

func (m *MemoryStore) PutDuplicate(result types.SimilarityResult) error {
	if result.RecordA == "" || result.RecordB == "" {
		return ErrEmptyRecordID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := duplicateKey(result.RecordA, result.RecordB)
	result.Resolved = result.Resolved || resolvedBefore(m.duplicates[key], result)
	m.duplicates[key] = result
	return nil
}

func (m *MemoryStore) ListRecords() ([]types.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	records := make([]types.Record, 0, len(m.records))
	for _, r := range m.records {
		r.Attributes = maps.Clone(r.Attributes)
		records = append(records, r)
	}
	return records, nil
}

func (m *MemoryStore) GetDuplicates() ([]types.SimilarityResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	dups := make([]types.SimilarityResult, 0, len(m.duplicates))
	for _, d := range m.duplicates {
		dups = append(dups, d)
	}
	return dups, nil
}

func (m *MemoryStore) Close() error {
	return nil
}

package storage

import (
	"errors"
	"faro/internal/pkg/types"
	"testing"
)

func TestPutDuplicateCanonicalKey(t *testing.T) {
	stores := []struct {
		name string
		new  func(t *testing.T) Store
	}{
		{
			name: "MemoryStore",
			new: func(t *testing.T) Store {
				s := NewMemoryStore()
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
		{
			name: "BadgerStore",
			new: func(t *testing.T) Store {
				s, err := NewBadgerStore(t.TempDir())
				if err != nil {
					t.Fatalf("NewBadgerStore: %v", err)
				}
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
	}

	for _, tc := range stores {
		t.Run(tc.name+"/overwrite_reversed_pair", func(t *testing.T) {
			store := tc.new(t)

			first := types.SimilarityResult{
				RecordA:     "REC001",
				RecordB:     "REC002",
				Score:       0.90,
				Algorithm:   "Levenshtein",
				IsDuplicate: true,
			}
			updated := types.SimilarityResult{
				RecordA:     "REC002",
				RecordB:     "REC001",
				Score:       0.95,
				Algorithm:   "Levenshtein",
				IsDuplicate: true,
				Resolved:    true,
			}

			if err := store.PutDuplicate(first); err != nil {
				t.Fatalf("PutDuplicate(first): %v", err)
			}
			if err := store.PutDuplicate(updated); err != nil {
				t.Fatalf("PutDuplicate(updated): %v", err)
			}

			dups, err := store.GetDuplicates()
			if err != nil {
				t.Fatalf("GetDuplicates: %v", err)
			}
			if len(dups) != 1 {
				t.Fatalf("expected 1 duplicate entry, got %d: %+v", len(dups), dups)
			}
			if !dups[0].Resolved || dups[0].Score != updated.Score {
				t.Fatalf("expected updated entry %+v, got %+v", updated, dups[0])
			}
		})

		t.Run(tc.name+"/reverse_initial_order", func(t *testing.T) {
			store := tc.new(t)

			first := types.SimilarityResult{
				RecordA:     "REC002",
				RecordB:     "REC001",
				Score:       0.85,
				Algorithm:   "Levenshtein",
				IsDuplicate: true,
			}
			updated := types.SimilarityResult{
				RecordA:     "REC001",
				RecordB:     "REC002",
				Score:       0.85,
				Algorithm:   "Levenshtein",
				IsDuplicate: true,
				Resolved:    true,
			}

			if err := store.PutDuplicate(first); err != nil {
				t.Fatalf("PutDuplicate(first): %v", err)
			}
			if err := store.PutDuplicate(updated); err != nil {
				t.Fatalf("PutDuplicate(updated): %v", err)
			}

			dups, err := store.GetDuplicates()
			if err != nil {
				t.Fatalf("GetDuplicates: %v", err)
			}
			if len(dups) != 1 {
				t.Fatalf("expected 1 duplicate entry, got %d: %+v", len(dups), dups)
			}
			if !dups[0].Resolved {
				t.Fatalf("expected resolved entry, got %+v", dups[0])
			}
		})

		t.Run(tc.name+"/distinct_pairs_preserved", func(t *testing.T) {
			store := tc.new(t)

			p1 := types.SimilarityResult{RecordA: "REC001", RecordB: "REC002", Score: 0.9, IsDuplicate: true}
			p2 := types.SimilarityResult{RecordA: "REC001", RecordB: "REC003", Score: 0.88, IsDuplicate: true}

			if err := store.PutDuplicate(p1); err != nil {
				t.Fatalf("PutDuplicate(p1): %v", err)
			}
			if err := store.PutDuplicate(p2); err != nil {
				t.Fatalf("PutDuplicate(p2): %v", err)
			}

			dups, err := store.GetDuplicates()
			if err != nil {
				t.Fatalf("GetDuplicates: %v", err)
			}
			if len(dups) != 2 {
				t.Fatalf("expected 2 distinct duplicate entries, got %d: %+v", len(dups), dups)
			}
		})
	}
}

func TestStoreRecordNotFound(t *testing.T) {
	stores := []struct {
		name string
		new  func(t *testing.T) Store
	}{
		{
			name: "MemoryStore",
			new: func(t *testing.T) Store {
				s := NewMemoryStore()
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
		{
			name: "BadgerStore",
			new: func(t *testing.T) Store {
				s, err := NewBadgerStore(t.TempDir())
				if err != nil {
					t.Fatalf("NewBadgerStore: %v", err)
				}
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
	}

	for _, tc := range stores {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.new(t)
			_, err := store.GetRecord("MISSING")
			if !errors.Is(err, ErrRecordNotFound) {
				t.Fatalf("GetRecord(MISSING) error = %v, want errors.Is(ErrRecordNotFound)", err)
			}
		})
	}
}

func TestStoreValidation(t *testing.T) {
	stores := []struct {
		name string
		new  func(t *testing.T) Store
	}{
		{
			name: "MemoryStore",
			new: func(t *testing.T) Store {
				s := NewMemoryStore()
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
		{
			name: "BadgerStore",
			new: func(t *testing.T) Store {
				s, err := NewBadgerStore(t.TempDir())
				if err != nil {
					t.Fatalf("NewBadgerStore: %v", err)
				}
				t.Cleanup(func() { _ = s.Close() })
				return s
			},
		},
	}

	for _, tc := range stores {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.new(t)

			if err := store.PutRecord(types.Record{}); !errors.Is(err, ErrEmptyRecordID) {
				t.Errorf("PutRecord(empty ID) error = %v, want ErrEmptyRecordID", err)
			}
			if _, err := store.GetRecord(""); !errors.Is(err, ErrEmptyRecordID) {
				t.Errorf("GetRecord(empty ID) error = %v, want ErrEmptyRecordID", err)
			}
			if err := store.PutDuplicate(types.SimilarityResult{RecordA: "", RecordB: "B"}); !errors.Is(err, ErrEmptyRecordID) {
				t.Errorf("PutDuplicate(empty RecordA) error = %v, want ErrEmptyRecordID", err)
			}
			if err := store.PutDuplicate(types.SimilarityResult{RecordA: "A", RecordB: ""}); !errors.Is(err, ErrEmptyRecordID) {
				t.Errorf("PutDuplicate(empty RecordB) error = %v, want ErrEmptyRecordID", err)
			}
		})
	}
}

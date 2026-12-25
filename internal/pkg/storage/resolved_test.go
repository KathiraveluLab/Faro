package storage

import (
	"faro/internal/pkg/types"
	"sync"
	"testing"
)

func newTestStores(t *testing.T) map[string]Store {
	badger, err := NewBadgerStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewBadgerStore: %v", err)
	}
	t.Cleanup(func() { _ = badger.Close() })
	return map[string]Store{"MemoryStore": NewMemoryStore(), "BadgerStore": badger}
}

func onlyDuplicate(t *testing.T, store Store) types.SimilarityResult {
	t.Helper()
	dups, err := store.GetDuplicates()
	if err != nil {
		t.Fatalf("GetDuplicates: %v", err)
	}
	if len(dups) != 1 {
		t.Fatalf("got %d duplicates, want 1: %+v", len(dups), dups)
	}
	return dups[0]
}

func TestPutDuplicateKeepsResolved(t *testing.T) {
	for name, store := range newTestStores(t) {
		t.Run(name, func(t *testing.T) {
			steps := []struct {
				put          types.SimilarityResult
				wantResolved bool
			}{
				{types.SimilarityResult{RecordA: "R1", RecordB: "R2", Score: 0.90}, false},
				{types.SimilarityResult{RecordA: "R1", RecordB: "R2", Score: 0.91}, false},
				{types.SimilarityResult{RecordA: "R1", RecordB: "R2", Score: 0.91, Resolved: true}, true},
				// Workers report the pair again, in either order.
				{types.SimilarityResult{RecordA: "R1", RecordB: "R2", Score: 0.95}, true},
				{types.SimilarityResult{RecordA: "R2", RecordB: "R1", Score: 0.97}, true},
			}
			for i, step := range steps {
				if err := store.PutDuplicate(step.put); err != nil {
					t.Fatalf("step %d: PutDuplicate: %v", i, err)
				}
				got := onlyDuplicate(t, store)
				if got.Resolved != step.wantResolved || got.Score != step.put.Score {
					t.Fatalf("step %d: got %+v, want resolved = %v and score = %v", i, got, step.wantResolved, step.put.Score)
				}
			}

			// Another pair with one of the records is still open.
			if err := store.PutDuplicate(types.SimilarityResult{RecordA: "R1", RecordB: "R3"}); err != nil {
				t.Fatalf("PutDuplicate: %v", err)
			}
			dups, err := store.GetDuplicates()
			if err != nil {
				t.Fatalf("GetDuplicates: %v", err)
			}
			resolved := 0
			for _, d := range dups {
				if d.Resolved {
					resolved++
				}
			}
			if len(dups) != 2 || resolved != 1 {
				t.Fatalf("got %+v, want 2 pairs with 1 resolved", dups)
			}
		})
	}
}

func TestPutDuplicateKeepsResolvedConcurrently(t *testing.T) {
	for name, store := range newTestStores(t) {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			for i := 0; i < 40; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					// One of the 40 is the person resolving the pair.
					if err := store.PutDuplicate(types.SimilarityResult{RecordA: "R1", RecordB: "R2", Resolved: i == 20}); err != nil {
						t.Errorf("PutDuplicate: %v", err)
					}
				}()
			}
			wg.Wait()
			if !onlyDuplicate(t, store).Resolved {
				t.Fatal("the pair is no longer resolved")
			}
		})
	}
}

// IDs may contain ":", so these two pairs share the key "a:b:c".
func TestPutDuplicateResolvedStaysOnItsPair(t *testing.T) {
	for name, store := range newTestStores(t) {
		t.Run(name, func(t *testing.T) {
			if err := store.PutDuplicate(types.SimilarityResult{RecordA: "a", RecordB: "b:c", Resolved: true}); err != nil {
				t.Fatalf("PutDuplicate: %v", err)
			}
			if err := store.PutDuplicate(types.SimilarityResult{RecordA: "a:b", RecordB: "c"}); err != nil {
				t.Fatalf("PutDuplicate: %v", err)
			}
			dups, err := store.GetDuplicates()
			if err != nil {
				t.Fatalf("GetDuplicates: %v", err)
			}
			for _, d := range dups {
				if d.RecordA == "a:b" && d.Resolved {
					t.Fatalf("another pair's mark was used: %+v", d)
				}
			}
		})
	}
}

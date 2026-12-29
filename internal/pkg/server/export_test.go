package server

import (
	"encoding/csv"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"
)

func TestExportUsesStoredDuplicates(t *testing.T) {
	store := storage.NewMemoryStore()
	store.PutDuplicate(types.SimilarityResult{RecordA: "A1", RecordB: "A2", Score: 0.875, Algorithm: "Levenshtein", IsDuplicate: true, Metadata: `{"modality":"CT"}`})
	store.PutDuplicate(types.SimilarityResult{RecordA: "B1", RecordB: "B2", Score: 1, Algorithm: "Levenshtein", IsDuplicate: true, Resolved: true})
	store.PutDuplicate(types.SimilarityResult{RecordA: "C1", RecordB: "C2", Score: 1, Algorithm: "Levenshtein", PatientUnknown: true})

	rec := httptest.NewRecorder()
	NewServer(store).handleExport(rec, httptest.NewRequest(http.MethodGet, "/api/export", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	rows, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("empty CSV")
	}

	wantHeader := []string{"Record A", "Record B", "Similarity Score", "Algorithm", "Status", "Raw Metadata"}
	if !reflect.DeepEqual(rows[0], wantHeader) {
		t.Errorf("header = %q, want %q", rows[0], wantHeader)
	}

	// The store returns duplicates in map order.
	got := rows[1:]
	sort.Slice(got, func(i, j int) bool { return got[i][0] < got[j][0] })
	want := [][]string{
		{"A1", "A2", "87.50%", "Levenshtein", "Potential", `{"modality":"CT"}`},
		{"B1", "B2", "100.00%", "Levenshtein", "Resolved", ""},
		{"C1", "C2", "100.00%", "Levenshtein", "Patient unknown", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}

	for _, row := range rows[1:] {
		if row[0] == "REC001" || row[0] == "PAT001" {
			t.Errorf("hardcoded sample row still exported: %q", row)
		}
	}
}

type failingStore struct{ storage.Store }

func (failingStore) GetDuplicates() ([]types.SimilarityResult, error) {
	return nil, errors.New("store unavailable")
}

func TestExportStoreError(t *testing.T) {
	rec := httptest.NewRecorder()
	NewServer(failingStore{}).handleExport(rec, httptest.NewRequest(http.MethodGet, "/api/export", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

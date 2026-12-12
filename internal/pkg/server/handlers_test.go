package server

import (
	"encoding/json"
	"errors"
	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubStore struct {
	storage.Store
	listErr error
	getErr  error
	putErr  error
}

func (s stubStore) ListRecords() ([]types.Record, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.Store.ListRecords()
}

func (s stubStore) GetDuplicates() ([]types.SimilarityResult, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return s.Store.GetDuplicates()
}

func (s stubStore) PutDuplicate(res types.SimilarityResult) error {
	if s.putErr != nil {
		return s.putErr
	}
	return s.Store.PutDuplicate(res)
}

func TestHandlersReturn500OnStoreError(t *testing.T) {
	dbErr := errors.New("store unavailable")
	seededStore := storage.NewMemoryStore()
	_ = seededStore.PutDuplicate(types.SimilarityResult{
		RecordA:     "REC001",
		RecordB:     "REC002",
		Score:       0.9,
		Algorithm:   "Levenshtein",
		IsDuplicate: true,
	})

	tests := []struct {
		name    string
		store   storage.Store
		handler func(*Server) http.HandlerFunc
		method  string
		path    string
		body    string
	}{
		{
			name:    "stats_list_records_error",
			store:   stubStore{Store: storage.NewMemoryStore(), listErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleStats },
			method:  http.MethodGet,
			path:    "/api/stats",
		},
		{
			name:    "stats_get_duplicates_error",
			store:   stubStore{Store: storage.NewMemoryStore(), getErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleStats },
			method:  http.MethodGet,
			path:    "/api/stats",
		},
		{
			name:    "duplicates_get_error",
			store:   stubStore{Store: storage.NewMemoryStore(), getErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleDuplicates },
			method:  http.MethodGet,
			path:    "/api/duplicates",
		},
		{
			name:    "resolve_get_duplicates_error",
			store:   stubStore{Store: storage.NewMemoryStore(), getErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleResolve },
			method:  http.MethodPost,
			path:    "/api/resolve",
			body:    `{"record_a":"REC001","record_b":"REC002"}`,
		},
		{
			name:    "resolve_put_duplicate_error_existing",
			store:   stubStore{Store: seededStore, putErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleResolve },
			method:  http.MethodPost,
			path:    "/api/resolve",
			body:    `{"record_a":"REC001","record_b":"REC002"}`,
		},
		{
			name:    "resolve_put_duplicate_error_manual",
			store:   stubStore{Store: storage.NewMemoryStore(), putErr: dbErr},
			handler: func(s *Server) http.HandlerFunc { return s.handleResolve },
			method:  http.MethodPost,
			path:    "/api/resolve",
			body:    `{"record_a":"REC001","record_b":"REC002"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(tc.store)
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			tc.handler(srv)(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("%s returned status %d (body: %q), want 500", tc.path, rec.Code, strings.TrimSpace(rec.Body.String()))
			}
		})
	}
}

func TestJSONHandlersContentTypeAndPayload(t *testing.T) {
	store := storage.NewMemoryStore()
	_ = store.PutRecord(types.Record{ID: "REC001"})
	_ = store.PutRecord(types.Record{ID: "REC002"})
	_ = store.PutDuplicate(types.SimilarityResult{RecordA: "REC001", RecordB: "REC002", Score: 0.9, IsDuplicate: true})
	_ = store.PutDuplicate(types.SimilarityResult{RecordA: "REC003", RecordB: "REC004", Score: 0.95, IsDuplicate: true, Resolved: true})

	srv := NewServer(store)

	t.Run("stats", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.handleStats(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", ct)
		}
		var stats map[string]int
		if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
			t.Fatalf("unmarshal stats: %v", err)
		}
		if stats["total_records"] != 2 || stats["duplicates"] != 1 || stats["resolved"] != 1 {
			t.Fatalf("unexpected stats: %+v", stats)
		}
	})

	t.Run("duplicates", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.handleDuplicates(rec, httptest.NewRequest(http.MethodGet, "/api/duplicates", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", ct)
		}
		var dups []types.SimilarityResult
		if err := json.Unmarshal(rec.Body.Bytes(), &dups); err != nil {
			t.Fatalf("unmarshal duplicates: %v", err)
		}
		if len(dups) != 2 {
			t.Fatalf("len(dups) = %d, want 2", len(dups))
		}
	})

	t.Run("duplicates_empty_returns_json_array", func(t *testing.T) {
		badgerStore, err := storage.NewBadgerStore(t.TempDir())
		if err != nil {
			t.Fatalf("NewBadgerStore: %v", err)
		}
		defer badgerStore.Close()

		rec := httptest.NewRecorder()
		NewServer(badgerStore).handleDuplicates(rec, httptest.NewRequest(http.MethodGet, "/api/duplicates", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", ct)
		}
		if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
			t.Fatalf("body = %q, want []", body)
		}
	})
}

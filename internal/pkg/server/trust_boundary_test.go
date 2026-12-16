package server

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"

	"github.com/gorilla/websocket"
)

func postResolve(t *testing.T, srv *Server, contentType, body string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/resolve", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	srv.handleResolve(rec, req)
	return rec.Code
}

func storeWithPair(t *testing.T) storage.Store {
	t.Helper()
	store := storage.NewMemoryStore()
	if err := store.PutDuplicate(types.SimilarityResult{RecordA: "REC001", RecordB: "REC002", Score: 1, Algorithm: "Levenshtein", IsDuplicate: true}); err != nil {
		t.Fatal(err)
	}
	return store
}

func isResolved(t *testing.T, store storage.Store) bool {
	t.Helper()
	dups, err := store.GetDuplicates()
	if err != nil || len(dups) != 1 {
		t.Fatalf("GetDuplicates = %v, %v; want the one stored pair", dups, err)
	}
	return dups[0].Resolved
}

func TestResolveUnknownPairReturns404(t *testing.T) {
	store := storage.NewMemoryStore()
	code := postResolve(t, NewServer(store), "application/json", `{"record_a":"=HYPERLINK(\"https://example.com\",\"open\")","record_b":"NOT_A_RECORD"}`)
	if code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", code)
	}
	if dups, _ := store.GetDuplicates(); len(dups) != 0 {
		t.Errorf("store has %v, want nothing", dups)
	}
}

func TestResolveRejectsNonJSONContentType(t *testing.T) {
	store := storeWithPair(t)
	code := postResolve(t, NewServer(store), "text/plain", `{"record_a":"REC001","record_b":"REC002"}`)
	if code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", code)
	}
	if isResolved(t, store) {
		t.Error("pair was resolved by a text/plain request")
	}
}

func TestResolveStoredPair(t *testing.T) {
	store := storeWithPair(t)
	code := postResolve(t, NewServer(store), "application/json; charset=utf-8", `{"record_a":"REC002","record_b":"REC001"}`)
	if code != http.StatusOK {
		t.Errorf("status = %d, want 200", code)
	}
	if !isResolved(t, store) {
		t.Error("pair not marked resolved")
	}
}

func TestWebSocketChecksOrigin(t *testing.T) {
	srv := NewServer(nil)
	go srv.Hub.Run()
	ts := httptest.NewServer(http.HandlerFunc(srv.serveWs))
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://evil.example"}})
	if err == nil {
		conn.Close()
		t.Fatal("handshake from http://evil.example succeeded")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("handshake from http://evil.example: resp = %v, err = %v; want 403", resp, err)
	}
	resp.Body.Close()

	conn, _, err = websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {ts.URL}})
	if err != nil {
		t.Fatalf("same-origin handshake failed: %v", err)
	}
	conn.Close()
}

func TestExportNeutralisesFormulas(t *testing.T) {
	store := storage.NewMemoryStore()
	if err := store.PutDuplicate(types.SimilarityResult{RecordA: `=HYPERLINK("https://example.com","open")`, RecordB: "+1", Score: 0.5, Algorithm: "-1", IsDuplicate: true, Metadata: "@x"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	NewServer(store).handleExport(rec, httptest.NewRequest(http.MethodGet, "/api/export", nil))

	rows, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %q, err = %v; want header and one row", rows, err)
	}
	want := []string{`'=HYPERLINK("https://example.com","open")`, "'+1", "50.00%", "'-1", "Potential", "'@x"}
	if !reflect.DeepEqual(rows[1], want) {
		t.Errorf("row = %q, want %q", rows[1], want)
	}

	for in, want := range map[string]string{"\tx": "'\tx", "\rx": "'\rx", "": "", "REC001": "REC001", `{"modality":"CT"}`: `{"modality":"CT"}`} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

package server

import (
	"encoding/json"
	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func tryClientCount(h *Hub) (int, bool) {
	if !h.mu.TryLock() {
		return 0, false
	}
	defer h.mu.Unlock()
	return len(h.clients), true
}

func waitForClients(t *testing.T, h *Hub, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := tryClientCount(h); ok && n == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	n, ok := tryClientCount(h)
	if !ok {
		t.Fatalf("timed out waiting for %d hub clients (hub lock held)", want)
	}
	t.Fatalf("timed out waiting for %d hub clients, got %d", want, n)
}

func broadcastWithTimeout(t *testing.T, srv *Server, msg types.SimilarityResult) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		srv.BroadcastDiscovery(msg)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("BroadcastDiscovery deadlocked")
	}
}

func readDiscovery(t *testing.T, conn *websocket.Conn) types.SimilarityResult {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read broadcast message: %v", err)
	}
	var got types.SimilarityResult
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("unmarshal broadcast message: %v", err)
	}
	return got
}

func TestHubBroadcastRemovesDisconnectedClient(t *testing.T) {
	srv := NewServer(nil)
	go srv.Hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(srv.serveWs))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")

	deadConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial dead client: %v", err)
	}
	liveConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		deadConn.Close()
		t.Fatalf("dial live client: %v", err)
	}
	defer liveConn.Close()

	waitForClients(t, srv.Hub, 2)

	if err := deadConn.Close(); err != nil {
		t.Fatalf("close dead client: %v", err)
	}

	msg := types.SimilarityResult{
		RecordA:     "REC-1",
		RecordB:     "REC-2",
		Score:       0.95,
		Algorithm:   "Levenshtein",
		IsDuplicate: true,
	}

	// On loopback TCP, the first write after peer close may succeed before RST arrives.
	removed := false
	for i := 0; i < 10; i++ {
		broadcastWithTimeout(t, srv, msg)
		got := readDiscovery(t, liveConn)
		if got.RecordA != msg.RecordA || got.RecordB != msg.RecordB {
			t.Fatalf("unexpected broadcast payload: %+v", got)
		}
		if n, ok := tryClientCount(srv.Hub); ok && n == 1 {
			removed = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !removed {
		t.Fatal("expected disconnected client to be removed from hub")
	}

	// Verify the hub still accepts new connections and broadcasts after cleanup.
	newConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial new client after disconnect: %v", err)
	}
	defer newConn.Close()

	waitForClients(t, srv.Hub, 2)
	broadcastWithTimeout(t, srv, msg)

	if got := readDiscovery(t, liveConn); got.RecordA != msg.RecordA {
		t.Fatalf("live client got unexpected payload: %+v", got)
	}
	if got := readDiscovery(t, newConn); got.RecordA != msg.RecordA {
		t.Fatalf("new client got unexpected payload: %+v", got)
	}
}

func TestBroadcastDiscoveryWithoutHubDoesNotBlock(t *testing.T) {
	srv := NewServer(storage.NewMemoryStore())
	done := make(chan struct{})
	go func() {
		srv.BroadcastDiscovery(types.SimilarityResult{RecordA: "A", RecordB: "B", Score: 0.9, IsDuplicate: true})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("BroadcastDiscovery blocked when Hub.Run was not started")
	}

	srv.Hub.Stop()
	srv.Hub.Stop() // idempotent
}

func TestServerHandlerMultipleInstances(t *testing.T) {
	s1 := NewServer(storage.NewMemoryStore())
	s2 := NewServer(storage.NewMemoryStore())

	for i, h := range []http.Handler{s1.Handler(), s2.Handler()} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("server %d /api/stats status = %d, want 200", i+1, rec.Code)
		}
	}
}

func TestServerServesEmbeddedAssets(t *testing.T) {
	t.Chdir(t.TempDir())

	srv := NewServer(storage.NewMemoryStore())
	h := srv.Handler()

	tests := []struct {
		path        string
		wantSubType string
	}{
		{path: "/", wantSubType: "text/html"},
		{path: "/app.js", wantSubType: "javascript"},
		{path: "/style.css", wantSubType: "text/css"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", tc.path, rec.Code)
			}
			if rec.Body.Len() == 0 {
				t.Fatalf("GET %s returned empty body", tc.path)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.wantSubType) {
				t.Fatalf("GET %s Content-Type = %q, want substring %q", tc.path, ct, tc.wantSubType)
			}
		})
	}

	t.Run("/nonexistent.txt", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/nonexistent.txt", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /nonexistent.txt status = %d, want 404", rec.Code)
		}
	})
}

func TestHubStopClosesConnectedClients(t *testing.T) {
	srv := NewServer(storage.NewMemoryStore())
	go srv.Hub.Run()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial /ws: %v", err)
	}
	defer conn.Close()

	waitForClients(t, srv.Hub, 1)
	srv.Hub.Stop()

	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected ReadMessage to fail after Hub.Stop, got nil")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatalf("expected closed connection after Hub.Stop, got timeout: %v", err)
	}

	// Connecting after Hub.Stop should not block serveWs; server should close conn.
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		defer conn2.Close()
		_ = conn2.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, _, readErr := conn2.ReadMessage(); readErr == nil {
			t.Fatal("expected post-stop WebSocket connection to be closed")
		} else if ne, ok := readErr.(net.Error); ok && ne.Timeout() {
			t.Fatalf("expected post-stop WebSocket connection to be closed, got timeout: %v", readErr)
		}
	}
}

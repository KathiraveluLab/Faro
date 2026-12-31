package server

import (
	"encoding/csv"
	"encoding/json"
	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"
	"fmt"
	"github.com/gorilla/websocket"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

// Hub maintains the set of active clients and broadcasts messages to the clients.
type Hub struct {
	clients   map[*websocket.Conn]bool
	broadcast chan []byte
	register  chan *websocket.Conn
	done      chan struct{}
	stopOnce  sync.Once
	mu        sync.Mutex
}

func NewHub() *Hub {
	return &Hub{
		broadcast: make(chan []byte, 64),
		register:  make(chan *websocket.Conn),
		done:      make(chan struct{}),
		clients:   make(map[*websocket.Conn]bool),
	}
}

func (h *Hub) Run() {
	for {
		select {
		case <-h.done:
			h.mu.Lock()
			for client := range h.clients {
				_ = client.Close()
				delete(h.clients, client)
			}
			h.mu.Unlock()
			return
		case client := <-h.register:
			h.mu.Lock()
			h.clients[client] = true
			h.mu.Unlock()
		case message := <-h.broadcast:
			h.mu.Lock()
			for client := range h.clients {
				err := client.WriteMessage(websocket.TextMessage, message)
				if err != nil {
					delete(h.clients, client)
					client.Close()
				}
			}
			h.mu.Unlock()
		}
	}
}

// Stop signals the Hub goroutine to exit. It is safe to call multiple times.
func (h *Hub) Stop() {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		close(h.done)
	})
}

// Server handles HTTP and WebSocket traffic.
type Server struct {
	Store storage.Store
	Hub   *Hub
}

func NewServer(store storage.Store) *Server {
	return &Server{
		Store: store,
		Hub:   NewHub(),
	}
}

// Handler returns an HTTP handler with all dashboard and API routes registered
// on a dedicated ServeMux.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.serveWs)
	mux.HandleFunc("/api/stats", s.handleStats)
	mux.HandleFunc("/api/duplicates", s.handleDuplicates)
	mux.HandleFunc("/api/export", s.handleExport)
	mux.HandleFunc("/api/resolve", s.handleResolve)

	// Serve static files from the assets directory
	mux.Handle("/", http.FileServer(http.Dir("internal/pkg/server/assets")))
	return mux
}

func (s *Server) Start(addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(listener)
}

// Serve runs the dashboard on a listener that the caller has already bound.
func (s *Server) Serve(listener net.Listener) error {
	go s.Hub.Run()
	defer s.Hub.Stop()

	fmt.Printf("Faro Dashboard starting on %s\n", listener.Addr())
	return http.Serve(listener, s.Handler())
}

func (s *Server) serveWs(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	select {
	case s.Hub.register <- conn:
	case <-s.Hub.done:
		_ = conn.Close()
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "Failed to encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	records, err := s.Store.ListRecords()
	if err != nil {
		http.Error(w, "Failed to load records", http.StatusInternalServerError)
		return
	}
	dups, err := s.Store.GetDuplicates()
	if err != nil {
		http.Error(w, "Failed to load duplicates", http.StatusInternalServerError)
		return
	}

	var potential, resolved, unknown int
	for _, d := range dups {
		switch {
		case d.Resolved:
			resolved++
		case d.PatientUnknown:
			unknown++
		default:
			potential++
		}
	}

	writeJSON(w, map[string]interface{}{
		"total_records":   len(records),
		"duplicates":      potential,
		"patient_unknown": unknown,
		"resolved":        resolved,
	})
}

func (s *Server) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	dups, err := s.Store.GetDuplicates()
	if err != nil {
		http.Error(w, "Failed to load duplicates", http.StatusInternalServerError)
		return
	}
	if dups == nil {
		dups = []types.SimilarityResult{}
	}
	writeJSON(w, dups)
}

func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A form or text/plain POST needs no CORS preflight, so any site could send one.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}

	var req struct {
		RecordA string `json:"record_a"`
		RecordB string `json:"record_b"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	// Find and update the duplicate
	dups, err := s.Store.GetDuplicates()
	if err != nil {
		http.Error(w, "Failed to load duplicates", http.StatusInternalServerError)
		return
	}
	var found *types.SimilarityResult
	for _, d := range dups {
		if (d.RecordA == req.RecordA && d.RecordB == req.RecordB) ||
			(d.RecordA == req.RecordB && d.RecordB == req.RecordA) {
			found = &d
			break
		}
	}

	if found == nil {
		http.Error(w, "Pair not found", http.StatusNotFound)
		return
	}
	found.Resolved = true
	if err := s.Store.PutDuplicate(*found); err != nil {
		http.Error(w, "Failed to save duplicate resolution", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	dups, err := s.Store.GetDuplicates()
	if err != nil {
		http.Error(w, "Failed to load duplicates", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment;filename=faro_report.csv")

	writer := csv.NewWriter(w)
	defer writer.Flush()

	writer.Write([]string{"Record A", "Record B", "Similarity Score", "Algorithm", "Status", "Raw Metadata"})
	for _, d := range dups {
		status := "Potential"
		if d.Resolved {
			status = "Resolved"
		} else if d.PatientUnknown {
			status = "Patient unknown"
		}
		writer.Write([]string{csvSafe(d.RecordA), csvSafe(d.RecordB), fmt.Sprintf("%.2f%%", d.Score*100), csvSafe(d.Algorithm), status, csvSafe(d.Metadata)})
	}
}

// Excel and Sheets treat a cell starting with one of these as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// BroadcastDiscovery sends a new discovery event to all connected dashboards.
func (s *Server) BroadcastDiscovery(res types.SimilarityResult) {
	if s == nil || s.Hub == nil {
		return
	}
	data, err := json.Marshal(res)
	if err != nil {
		return
	}
	select {
	case s.Hub.broadcast <- data:
	case <-s.Hub.done:
	default:
	}
}

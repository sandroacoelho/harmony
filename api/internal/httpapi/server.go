// Package httpapi exposes the orchestrator's REST and WebSocket endpoints.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/sandroacoelho/harmony/pkg/task"
)

// Publisher publishes a task to the broker.
type Publisher interface {
	PublishTask(ctx context.Context, t task.Task) error
}

// Store is the subset of persistence the HTTP API needs.
type Store interface {
	CreateTask(task.Task)
	ListTasks() []task.Task
	ListWorkers() []task.WorkerInfo
}

// Hub broadcasts JSON messages to every connected WebSocket client. A single
// mutex serializes writes, since a gorilla/websocket connection is not safe for
// concurrent writers.
type Hub struct {
	mu      sync.Mutex
	clients map[*websocket.Conn]struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{clients: make(map[*websocket.Conn]struct{})} }

func (h *Hub) add(c *websocket.Conn) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) remove(c *websocket.Conn) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	_ = c.Close()
}

// Broadcast sends {kind, payload} to all connected clients.
func (h *Hub) Broadcast(kind string, payload any) {
	msg, err := json.Marshal(map[string]any{"kind": kind, "payload": payload})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if err := c.WriteMessage(websocket.TextMessage, msg); err != nil {
			delete(h.clients, c)
			_ = c.Close()
		}
	}
}

// TokenVerifier validates an OIDC bearer token and returns its subject. A nil
// verifier means authentication is disabled.
type TokenVerifier interface {
	Verify(ctx context.Context, raw string) (string, error)
}

// Server wires the store, publisher and hub into HTTP handlers.
type Server struct {
	store    Store
	pub      Publisher
	hub      *Hub
	cors     []string
	verifier TokenVerifier
	upgrader websocket.Upgrader
}

// New builds a Server. verifier may be nil to leave endpoints unauthenticated.
func New(store Store, pub Publisher, hub *Hub, corsOrigins []string, verifier TokenVerifier) *Server {
	return &Server{
		store:    store,
		pub:      pub,
		hub:      hub,
		cors:     trimCORS(corsOrigins),
		verifier: verifier,
		upgrader: websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
	}
}

// Routes returns the HTTP handler with all endpoints mounted.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/tasks", s.protect(s.listTasks))
	mux.HandleFunc("POST /api/tasks", s.protect(s.createTask))
	mux.HandleFunc("GET /api/workers", s.protect(s.listWorkers))
	mux.HandleFunc("GET /ws", s.protect(s.handleWS))
	return s.withCORS(mux)
}

type createTaskRequest struct {
	ClientID             string            `json:"client_id"`
	BoardID              string            `json:"board_id"`
	Title                string            `json:"title"`
	Harness              task.Harness      `json:"harness"`
	TargetRepository     string            `json:"target_repository"`
	Instruction          string            `json:"instruction"`
	Specialty            string            `json:"specialty"`
	System               string            `json:"system"`
	RequiredCapabilities []task.Capability `json:"required_capabilities"`
	CreatedBy            string            `json:"created_by"`
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Harness == "" || req.Instruction == "" || req.TargetRepository == "" {
		writeError(w, http.StatusBadRequest, "harness, target_repository and instruction are required")
		return
	}
	req = applyDefaults(req)

	now := time.Now().UTC()
	t := task.Task{
		ID:                   uuid.NewString(),
		ClientID:             req.ClientID,
		BoardID:              req.BoardID,
		Title:                req.Title,
		Harness:              req.Harness,
		TargetRepository:     req.TargetRepository,
		Instruction:          req.Instruction,
		RequiredCapabilities: req.RequiredCapabilities,
		Specialty:            req.Specialty,
		System:               req.System,
		Status:               task.StatusQueued,
		CreatedBy:            req.CreatedBy,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	s.store.CreateTask(t)
	if err := s.pub.PublishTask(r.Context(), t); err != nil {
		writeError(w, http.StatusBadGateway, "could not publish task: "+err.Error())
		return
	}
	s.hub.Broadcast("task", t)
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.ListTasks())
}

func (s *Server) listWorkers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.ListWorkers())
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.hub.add(conn)
	defer s.hub.remove(conn)
	// Send a snapshot so a new client renders immediately.
	_ = conn.WriteJSON(map[string]any{"kind": "snapshot", "payload": map[string]any{
		"tasks":   s.store.ListTasks(),
		"workers": s.store.ListWorkers(),
	}})
	// Block until the client disconnects.
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// applyDefaults fills in sensible defaults and guarantees the task requires at
// least the harness capability, so routing and rejection have something to act
// on.
func applyDefaults(req createTaskRequest) createTaskRequest {
	if req.ClientID == "" {
		req.ClientID = "default"
	}
	if req.BoardID == "" {
		req.BoardID = "default"
	}
	if req.Specialty == "" {
		req.Specialty = "general"
	}
	if req.System == "" {
		req.System = "general"
	}
	if req.CreatedBy == "" {
		req.CreatedBy = "ui"
	}
	harnessCap := task.Capability{Kind: "harness", Value: string(req.Harness)}
	if !slices.Contains(req.RequiredCapabilities, harnessCap) {
		req.RequiredCapabilities = append(req.RequiredCapabilities, harnessCap)
	}
	return req
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (slices.Contains(s.cors, origin) || slices.Contains(s.cors, "*")) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// protect wraps a handler with bearer-token verification when a verifier is
// configured; otherwise it is a no-op (open endpoint).
func (s *Server) protect(h http.HandlerFunc) http.HandlerFunc {
	if s.verifier == nil {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		raw := bearerToken(r)
		if raw == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		if _, err := s.verifier.Verify(r.Context(), raw); err != nil {
			writeError(w, http.StatusUnauthorized, "invalid token: "+err.Error())
			return
		}
		h(w, r)
	}
}

// bearerToken reads the token from the Authorization header, or from the
// access_token query parameter (used by the WebSocket, which cannot set headers).
func bearerToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return r.URL.Query().Get("access_token")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// trimCORS is a tiny helper kept for configuration parsing elsewhere.
func trimCORS(origins []string) []string {
	out := make([]string, 0, len(origins))
	for _, o := range origins {
		if o = strings.TrimSpace(o); o != "" {
			out = append(out, o)
		}
	}
	return out
}

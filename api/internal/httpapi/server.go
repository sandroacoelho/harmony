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
	"github.com/sandroacoelho/harmony/api/internal/auth"
	"github.com/sandroacoelho/harmony/pkg/board"
	"github.com/sandroacoelho/harmony/pkg/task"
)

// Publisher publishes a task to the broker.
type Publisher interface {
	PublishTask(ctx context.Context, t task.Task) error
}

// Store is the subset of persistence the HTTP API needs.
type Store interface {
	CreateTask(task.Task) error
	ListTasks() []task.Task
	ApplyEvent(task.Event) (task.Task, bool)
	ListWorkers() []task.WorkerInfo
	CreateClient(board.Client) error
	ListClients() []board.Client
	CreateBoard(board.Board) error
	ListBoards() []board.Board
	DeleteBoard(id string) error
}

// Hub broadcasts JSON messages to every connected WebSocket client. A single
// mutex serializes writes, since a gorilla/websocket connection is not safe for
// concurrent writers. Each connection carries an optional canSee predicate so a
// member only receives task updates for the clients it may access; a nil
// predicate (admin, or auth disabled) sees everything.
type Hub struct {
	mu      sync.Mutex
	clients map[*websocket.Conn]func(clientID string) bool
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{clients: make(map[*websocket.Conn]func(string) bool)}
}

func (h *Hub) add(c *websocket.Conn, canSee func(clientID string) bool) {
	h.mu.Lock()
	h.clients[c] = canSee
	h.mu.Unlock()
}

func (h *Hub) remove(c *websocket.Conn) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	_ = c.Close()
}

// Progress is a single live log line from a running task, broadcast but not
// persisted. It carries the client so it can be scoped like other payloads.
type Progress struct {
	TaskID   string    `json:"task_id"`
	ClientID string    `json:"client_id"`
	Worker   string    `json:"worker"`
	Line     string    `json:"line"`
	At       time.Time `json:"at"`
}

// Broadcast sends {kind, payload} to connected clients. Client-scoped payloads
// (task, board, client, progress) are only delivered to connections whose
// canSee predicate admits their client.
func (h *Hub) Broadcast(kind string, payload any) {
	msg, err := json.Marshal(map[string]any{"kind": kind, "payload": payload})
	if err != nil {
		return
	}
	clientID, scoped := "", false
	switch kind {
	case "task":
		if t, ok := payload.(task.Task); ok {
			clientID, scoped = t.ClientID, true
		}
	case "board", "board_deleted":
		if b, ok := payload.(board.Board); ok {
			clientID, scoped = b.ClientID, true
		}
	case "client":
		if c, ok := payload.(board.Client); ok {
			clientID, scoped = c.ID, true
		}
	case "progress":
		if p, ok := payload.(Progress); ok {
			clientID, scoped = p.ClientID, true
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, canSee := range h.clients {
		if scoped && canSee != nil && !canSee(clientID) {
			continue
		}
		if err := c.WriteMessage(websocket.TextMessage, msg); err != nil {
			delete(h.clients, c)
			_ = c.Close()
		}
	}
}

// TokenVerifier validates an OIDC bearer token and returns the caller's
// identity. A nil verifier means authentication is disabled.
type TokenVerifier interface {
	Verify(ctx context.Context, raw string) (*auth.Identity, error)
}

// ctxKey is the private type for context values set by this package.
type ctxKey int

const identityKey ctxKey = iota

// identityFrom returns the authenticated identity stored by protect, or nil
// when authentication is disabled.
func identityFrom(r *http.Request) *auth.Identity {
	id, _ := r.Context().Value(identityKey).(*auth.Identity)
	return id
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
	mux.HandleFunc("POST /api/tasks/{id}/notes", s.protect(s.addTaskNote))
	mux.HandleFunc("GET /api/workers", s.protect(s.listWorkers))
	mux.HandleFunc("GET /api/clients", s.protect(s.listClients))
	mux.HandleFunc("POST /api/clients", s.protect(s.createClient))
	mux.HandleFunc("GET /api/boards", s.protect(s.listBoards))
	mux.HandleFunc("POST /api/boards", s.protect(s.createBoard))
	mux.HandleFunc("DELETE /api/boards/{id}", s.protect(s.deleteBoard))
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
	// For a non-admin caller, default the client to their own when omitted, then
	// require that they may act on whichever client the task targets.
	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		if req.ClientID == "" && len(id.Clients) > 0 {
			req.ClientID = id.Clients[0]
		}
		if !id.CanAccessClient(req.ClientID) {
			writeError(w, http.StatusForbidden, "not allowed to create tasks for client "+req.ClientID)
			return
		}
		req.CreatedBy = id.Username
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

	if err := s.store.CreateTask(t); err != nil {
		writeError(w, http.StatusInternalServerError, "could not persist task: "+err.Error())
		return
	}
	if err := s.pub.PublishTask(r.Context(), t); err != nil {
		writeError(w, http.StatusBadGateway, "could not publish task: "+err.Error())
		return
	}
	s.hub.Broadcast("task", t)
	writeJSON(w, http.StatusCreated, t)
}

type addNoteRequest struct {
	Body string `json:"body"`
}

// addTaskNote appends a person's observation to a task. Workers add their own
// notes over the event stream; this is the human side.
func (s *Server) addTaskNote(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	var req addNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.Body = strings.TrimSpace(req.Body)
	if req.Body == "" {
		writeError(w, http.StatusBadRequest, "body is required")
		return
	}
	// Locate the task so the note can be authorized against its client.
	var found *task.Task
	for _, t := range s.store.ListTasks() {
		if t.ID == taskID {
			tt := t
			found = &tt
			break
		}
	}
	if found == nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	author := "anonymous"
	if id := identityFrom(r); id != nil {
		if !id.CanAccessClient(found.ClientID) {
			writeError(w, http.StatusForbidden, "not allowed to annotate this task")
			return
		}
		if id.Username != "" {
			author = id.Username
		}
	}
	note := task.Note{ID: uuid.NewString(), Author: author, Kind: task.NoteUser, Body: req.Body, At: time.Now().UTC()}
	t, ok := s.store.ApplyEvent(task.Event{Type: task.EventNote, TaskID: taskID, Note: &note, At: note.At})
	if !ok {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	s.hub.Broadcast("task", t)
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	tasks := s.store.ListTasks()
	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		visible := make([]task.Task, 0, len(tasks))
		for _, t := range tasks {
			if id.CanAccessClient(t.ClientID) {
				visible = append(visible, t)
			}
		}
		tasks = visible
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) listWorkers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.ListWorkers())
}

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	clients := s.store.ListClients()
	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		visible := make([]board.Client, 0, len(clients))
		for _, c := range clients {
			if id.CanAccessClient(c.ID) {
				visible = append(visible, c)
			}
		}
		clients = visible
	}
	writeJSON(w, http.StatusOK, clients)
}

type createClientRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	// Clients are tenants; only admins may create them.
	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		writeError(w, http.StatusForbidden, "only admins can create clients")
		return
	}
	var req createClientRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = slug(req.Name)
	}
	c := board.Client{ID: id, Name: req.Name, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateClient(c); err != nil {
		writeError(w, http.StatusInternalServerError, "could not persist client: "+err.Error())
		return
	}
	s.hub.Broadcast("client", c)
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) listBoards(w http.ResponseWriter, r *http.Request) {
	clientFilter := r.URL.Query().Get("client_id")
	id := identityFrom(r)
	boards := s.store.ListBoards()
	visible := make([]board.Board, 0, len(boards))
	for _, b := range boards {
		if clientFilter != "" && b.ClientID != clientFilter {
			continue
		}
		if id != nil && !id.IsAdmin() && !id.CanAccessClient(b.ClientID) {
			continue
		}
		visible = append(visible, b)
	}
	writeJSON(w, http.StatusOK, visible)
}

type createBoardRequest struct {
	ID       string `json:"id"`
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
}

func (s *Server) createBoard(w http.ResponseWriter, r *http.Request) {
	var req createBoardRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.ClientID = strings.TrimSpace(req.ClientID)
	req.Name = strings.TrimSpace(req.Name)

	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		if req.ClientID == "" && len(id.Clients) > 0 {
			req.ClientID = id.Clients[0]
		}
		if !id.CanAccessClient(req.ClientID) {
			writeError(w, http.StatusForbidden, "not allowed to create boards for client "+req.ClientID)
			return
		}
	}
	if req.ClientID == "" {
		writeError(w, http.StatusBadRequest, "client_id is required")
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	bt := board.Type(req.Type)
	if req.Type == "" {
		bt = board.TypeKanban
	}
	if !bt.Valid() {
		writeError(w, http.StatusBadRequest, "type must be kanban or scrum")
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = req.ClientID + "-" + slug(req.Name)
	}
	b := board.Board{ID: id, ClientID: req.ClientID, Name: req.Name, Type: bt, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateBoard(b); err != nil {
		writeError(w, http.StatusInternalServerError, "could not persist board: "+err.Error())
		return
	}
	s.hub.Broadcast("board", b)
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) deleteBoard(w http.ResponseWriter, r *http.Request) {
	// Only admins may delete boards.
	if caller := identityFrom(r); caller != nil && !caller.IsAdmin() {
		writeError(w, http.StatusForbidden, "only admins can delete boards")
		return
	}
	id := r.PathValue("id")
	// Look the board up first so the deletion can be broadcast scoped to its client.
	var deleted *board.Board
	for _, b := range s.store.ListBoards() {
		if b.ID == id {
			bb := b
			deleted = &bb
			break
		}
	}
	if deleted == nil {
		writeError(w, http.StatusNotFound, "board not found")
		return
	}
	if err := s.store.DeleteBoard(id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete board: "+err.Error())
		return
	}
	s.hub.Broadcast("board_deleted", *deleted)
	w.WriteHeader(http.StatusNoContent)
}

// slug turns a display name into a lowercase, dash-separated identifier.
func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = uuid.NewString()
	}
	return out
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// Members only see their own clients' tasks; admins (and auth-disabled) see all.
	var canSee func(string) bool
	if id := identityFrom(r); id != nil && !id.IsAdmin() {
		canSee = id.CanAccessClient
	}
	s.hub.add(conn, canSee)
	defer s.hub.remove(conn)
	// Send a snapshot so a new client renders immediately, scoped to what the
	// caller may see.
	tasks := s.store.ListTasks()
	boards := s.store.ListBoards()
	clients := s.store.ListClients()
	if canSee != nil {
		vt := make([]task.Task, 0, len(tasks))
		for _, t := range tasks {
			if canSee(t.ClientID) {
				vt = append(vt, t)
			}
		}
		tasks = vt
		vb := make([]board.Board, 0, len(boards))
		for _, b := range boards {
			if canSee(b.ClientID) {
				vb = append(vb, b)
			}
		}
		boards = vb
		vc := make([]board.Client, 0, len(clients))
		for _, c := range clients {
			if canSee(c.ID) {
				vc = append(vc, c)
			}
		}
		clients = vc
	}
	_ = conn.WriteJSON(map[string]any{"kind": "snapshot", "payload": map[string]any{
		"tasks":   tasks,
		"workers": s.store.ListWorkers(),
		"boards":  boards,
		"clients": clients,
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
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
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
		id, err := s.verifier.Verify(r.Context(), raw)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid token: "+err.Error())
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), identityKey, id))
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

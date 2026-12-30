// Package store holds orchestrator state. It ships an in-memory implementation
// and a Postgres-backed one; both satisfy Store.
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/sandroacoelho/harmony/pkg/board"
	"github.com/sandroacoelho/harmony/pkg/task"
)

// Store is the orchestrator state used by the API and the event loop.
type Store interface {
	CreateTask(task.Task) error
	ListTasks() []task.Task
	ListWorkers() []task.WorkerInfo
	SweepWorkers(ttl time.Duration, now time.Time) bool
	ApplyEvent(task.Event) (task.Task, bool)

	CreateClient(board.Client) error
	ListClients() []board.Client
	CreateBoard(board.Board) error
	ListBoards() []board.Board
	DeleteBoard(id string) error
}

// Seed upserts the demo catalog (clients and boards) so a fresh install has
// something to show. Upserts make it idempotent across restarts.
func Seed(s Store) error {
	clients, boards := DefaultCatalog()
	for _, c := range clients {
		if err := s.CreateClient(c); err != nil {
			return err
		}
	}
	for _, b := range boards {
		if err := s.CreateBoard(b); err != nil {
			return err
		}
	}
	return nil
}

// DefaultCatalog is the demo set of clients and boards (local development).
func DefaultCatalog() ([]board.Client, []board.Board) {
	now := time.Now().UTC()
	clients := []board.Client{
		{ID: "acme", Name: "Acme Corp", CreatedAt: now},
		{ID: "globex", Name: "Globex", CreatedAt: now},
		{ID: "default", Name: "Default", CreatedAt: now},
	}
	boards := []board.Board{
		{ID: "acme-web", ClientID: "acme", Name: "Acme Web", Type: board.TypeKanban, CreatedAt: now},
		{ID: "acme-sprint", ClientID: "acme", Name: "Acme Sprint", Type: board.TypeScrum, CreatedAt: now},
		{ID: "globex-main", ClientID: "globex", Name: "Globex", Type: board.TypeKanban, CreatedAt: now},
		{ID: "default", ClientID: "default", Name: "Default", Type: board.TypeKanban, CreatedAt: now},
	}
	return clients, boards
}

// maxRunLog bounds a task's persisted progress log so long runs cannot grow the
// stored task without limit; the newest lines are kept.
const maxRunLog = 100

// applyEventToTask mutates a task from a worker event: status, assigned worker,
// result and rejection bookkeeping. Shared by every Store implementation.
func applyEventToTask(t *task.Task, e task.Event) {
	t.UpdatedAt = time.Now()
	switch e.Type {
	case task.EventStarted:
		t.Status = task.StatusInProgress
		t.AssignedWorker = e.Worker
		t.RunLog = nil // a fresh attempt starts with an empty log
	case task.EventProgress:
		t.Status = task.StatusInProgress
		if e.Message != "" {
			t.RunLog = append(t.RunLog, task.RunStep{Worker: e.Worker, Line: e.Message, At: e.At})
			if n := len(t.RunLog); n > maxRunLog {
				t.RunLog = append([]task.RunStep(nil), t.RunLog[n-maxRunLog:]...)
			}
		}
	case task.EventCompleted:
		t.Status = task.StatusReview
		if e.Result != nil {
			t.Result = e.Result
		}
	case task.EventFailed:
		t.Status = task.StatusFailed
	case task.EventNote:
		if e.Note != nil {
			t.Notes = append(t.Notes, *e.Note)
		}
	case task.EventRejected:
		t.RejectionCount++
		if e.Status == task.StatusBlocked {
			t.Status = task.StatusBlocked
		} else {
			t.Status = task.StatusQueued
			t.AssignedWorker = ""
		}
	}
}

// applyWorkerEvent updates a workers map from a registration/heartbeat event.
// Shared by every Store implementation; the caller holds the lock.
func applyWorkerEvent(workers map[string]task.WorkerInfo, e task.Event) {
	switch e.Type {
	case task.EventRegistered:
		if e.WorkerInfo != nil {
			w := *e.WorkerInfo
			w.Name = e.Worker
			w.Online = true
			w.LastSeen = e.At
			workers[e.Worker] = w
		}
	case task.EventHeartbeat:
		w, ok := workers[e.Worker]
		if !ok && e.WorkerInfo != nil {
			w = *e.WorkerInfo
		}
		if e.WorkerInfo != nil {
			w.Busy = e.WorkerInfo.Busy
		}
		w.Name = e.Worker
		w.Online = true
		w.LastSeen = e.At
		workers[e.Worker] = w
	}
}

// sweepWorkers marks any online worker that has not reported within ttl as
// offline, and reports whether anything changed. The caller holds the lock.
func sweepWorkers(workers map[string]task.WorkerInfo, ttl time.Duration, now time.Time) bool {
	changed := false
	for name, w := range workers {
		if w.Online && now.Sub(w.LastSeen) > ttl {
			w.Online = false
			workers[name] = w
			changed = true
		}
	}
	return changed
}

// MemoryStore is a concurrency-safe in-memory store of tasks and workers.
type MemoryStore struct {
	mu      sync.RWMutex
	tasks   map[string]task.Task
	workers map[string]task.WorkerInfo
	clients map[string]board.Client
	boards  map[string]board.Board
}

// NewMemory returns an empty in-memory store.
func NewMemory() *MemoryStore {
	return &MemoryStore{
		tasks:   make(map[string]task.Task),
		workers: make(map[string]task.WorkerInfo),
		clients: make(map[string]board.Client),
		boards:  make(map[string]board.Board),
	}
}

// CreateClient upserts a client.
func (s *MemoryStore) CreateClient(c board.Client) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[c.ID] = c
	return nil
}

// ListClients returns all clients, by id.
func (s *MemoryStore) ListClients() []board.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]board.Client, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// CreateBoard upserts a board.
func (s *MemoryStore) CreateBoard(b board.Board) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boards[b.ID] = b
	return nil
}

// ListBoards returns all boards, by client then name.
func (s *MemoryStore) ListBoards() []board.Board {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]board.Board, 0, len(s.boards))
	for _, b := range s.boards {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ClientID != out[j].ClientID {
			return out[i].ClientID < out[j].ClientID
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// DeleteBoard removes a board; deleting an unknown board is a no-op.
func (s *MemoryStore) DeleteBoard(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.boards, id)
	return nil
}

// CreateTask stores a new task.
func (s *MemoryStore) CreateTask(t task.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[t.ID] = t
	return nil
}

// ListTasks returns all tasks, oldest first.
func (s *MemoryStore) ListTasks() []task.Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]task.Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// ListWorkers returns all known workers, by name.
func (s *MemoryStore) ListWorkers() []task.WorkerInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]task.WorkerInfo, 0, len(s.workers))
	for _, w := range s.workers {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SweepWorkers marks machines that have gone quiet past ttl as offline,
// returning true when at least one changed so the caller can broadcast.
func (s *MemoryStore) SweepWorkers(ttl time.Duration, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sweepWorkers(s.workers, ttl, now)
}

// ApplyEvent mutates state from a worker event and returns the updated task
// (when the event refers to a known task) so the caller can broadcast it.
func (s *MemoryStore) ApplyEvent(e task.Event) (task.Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	applyWorkerEvent(s.workers, e)

	if e.TaskID == "" {
		return task.Task{}, false
	}
	t, ok := s.tasks[e.TaskID]
	if !ok {
		return task.Task{}, false
	}
	applyEventToTask(&t, e)
	s.tasks[e.TaskID] = t
	return t, true
}

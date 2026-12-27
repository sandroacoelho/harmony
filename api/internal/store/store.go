// Package store holds orchestrator state. It ships an in-memory implementation
// and a Postgres-backed one; both satisfy Store.
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/sandroacoelho/harmony/pkg/task"
)

// Store is the orchestrator state used by the API and the event loop.
type Store interface {
	CreateTask(task.Task) error
	ListTasks() []task.Task
	ListWorkers() []task.WorkerInfo
	ApplyEvent(task.Event) (task.Task, bool)
}

// applyEventToTask mutates a task from a worker event: status, assigned worker,
// result and rejection bookkeeping. Shared by every Store implementation.
func applyEventToTask(t *task.Task, e task.Event) {
	t.UpdatedAt = time.Now()
	switch e.Type {
	case task.EventStarted:
		t.Status = task.StatusInProgress
		t.AssignedWorker = e.Worker
	case task.EventProgress:
		t.Status = task.StatusInProgress
	case task.EventCompleted:
		t.Status = task.StatusReview
		if e.Result != nil {
			t.Result = e.Result
		}
	case task.EventFailed:
		t.Status = task.StatusFailed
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
			workers[e.Worker] = *e.WorkerInfo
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
		workers[e.Worker] = w
	}
}

// MemoryStore is a concurrency-safe in-memory store of tasks and workers.
type MemoryStore struct {
	mu      sync.RWMutex
	tasks   map[string]task.Task
	workers map[string]task.WorkerInfo
}

// NewMemory returns an empty in-memory store.
func NewMemory() *MemoryStore {
	return &MemoryStore{
		tasks:   make(map[string]task.Task),
		workers: make(map[string]task.WorkerInfo),
	}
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

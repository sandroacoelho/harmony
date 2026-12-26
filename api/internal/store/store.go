// Package store holds orchestrator state. The skeleton ships an in-memory
// implementation; a Postgres implementation is the production target.
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/sandrocoelholtda/harmony/pkg/task"
)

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
func (s *MemoryStore) CreateTask(t task.Task) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[t.ID] = t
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

	switch e.Type {
	case task.EventRegistered:
		if e.WorkerInfo != nil {
			s.workers[e.Worker] = *e.WorkerInfo
		}
	case task.EventHeartbeat:
		w, ok := s.workers[e.Worker]
		if !ok && e.WorkerInfo != nil {
			w = *e.WorkerInfo
		}
		if e.WorkerInfo != nil {
			w.Busy = e.WorkerInfo.Busy
		}
		w.Name = e.Worker
		s.workers[e.Worker] = w
	}

	if e.TaskID == "" {
		return task.Task{}, false
	}
	t, ok := s.tasks[e.TaskID]
	if !ok {
		return task.Task{}, false
	}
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
	s.tasks[e.TaskID] = t
	return t, true
}

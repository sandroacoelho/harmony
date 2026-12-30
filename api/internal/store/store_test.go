package store

import (
	"testing"
	"time"

	"github.com/sandroacoelho/harmony/pkg/board"
	"github.com/sandroacoelho/harmony/pkg/task"
)

func TestMemoryTasksOrderedByCreatedAt(t *testing.T) {
	s := NewMemory()
	t0 := time.Now()
	_ = s.CreateTask(task.Task{ID: "b", CreatedAt: t0.Add(time.Second)})
	_ = s.CreateTask(task.Task{ID: "a", CreatedAt: t0})

	got := s.ListTasks()
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("ListTasks not ordered oldest-first: %+v", got)
	}
}

func TestApplyEventLifecycle(t *testing.T) {
	s := NewMemory()
	_ = s.CreateTask(task.Task{ID: "t1", Status: task.StatusQueued, CreatedAt: time.Now()})

	up, ok := s.ApplyEvent(task.Event{Type: task.EventStarted, TaskID: "t1", Worker: "w1"})
	if !ok || up.Status != task.StatusInProgress || up.AssignedWorker != "w1" {
		t.Fatalf("started: ok=%v status=%s worker=%s", ok, up.Status, up.AssignedWorker)
	}

	up, ok = s.ApplyEvent(task.Event{Type: task.EventCompleted, TaskID: "t1", Result: &task.Result{Branch: "b1"}})
	if !ok || up.Status != task.StatusReview || up.Result == nil || up.Result.Branch != "b1" {
		t.Fatalf("completed: ok=%v status=%s result=%+v", ok, up.Status, up.Result)
	}

	if _, ok := s.ApplyEvent(task.Event{Type: task.EventStarted, TaskID: "missing"}); ok {
		t.Fatal("event for unknown task should report not-found")
	}
}

func TestApplyEventRunLog(t *testing.T) {
	s := NewMemory()
	_ = s.CreateTask(task.Task{ID: "t1", Status: task.StatusQueued, CreatedAt: time.Now()})

	s.ApplyEvent(task.Event{Type: task.EventStarted, TaskID: "t1", Worker: "w1"})
	s.ApplyEvent(task.Event{Type: task.EventProgress, TaskID: "t1", Worker: "w1", Message: "step one"})
	up, _ := s.ApplyEvent(task.Event{Type: task.EventProgress, TaskID: "t1", Worker: "w1", Message: "step two"})
	if len(up.RunLog) != 2 || up.RunLog[0].Line != "step one" || up.RunLog[1].Line != "step two" {
		t.Fatalf("run log: %+v", up.RunLog)
	}

	// An empty progress message is ignored.
	up, _ = s.ApplyEvent(task.Event{Type: task.EventProgress, TaskID: "t1", Worker: "w1", Message: ""})
	if len(up.RunLog) != 2 {
		t.Fatalf("empty progress appended: %+v", up.RunLog)
	}

	// A fresh attempt resets the log.
	up, _ = s.ApplyEvent(task.Event{Type: task.EventStarted, TaskID: "t1", Worker: "w2"})
	if len(up.RunLog) != 0 {
		t.Fatalf("restart did not reset log: %+v", up.RunLog)
	}

	// The log is bounded to the newest lines.
	for i := 0; i < maxRunLog+10; i++ {
		up, _ = s.ApplyEvent(task.Event{Type: task.EventProgress, TaskID: "t1", Worker: "w2", Message: "line"})
	}
	if len(up.RunLog) != maxRunLog {
		t.Fatalf("run log not bounded: len=%d want=%d", len(up.RunLog), maxRunLog)
	}
}

func TestApplyEventRejectionRequeueThenBlock(t *testing.T) {
	s := NewMemory()
	_ = s.CreateTask(task.Task{ID: "t1", Status: task.StatusInProgress, AssignedWorker: "w1", CreatedAt: time.Now()})

	up, _ := s.ApplyEvent(task.Event{Type: task.EventRejected, TaskID: "t1", Worker: "w1"})
	if up.Status != task.StatusQueued || up.AssignedWorker != "" || up.RejectionCount != 1 {
		t.Fatalf("requeue: status=%s worker=%q count=%d", up.Status, up.AssignedWorker, up.RejectionCount)
	}

	up, _ = s.ApplyEvent(task.Event{Type: task.EventRejected, TaskID: "t1", Status: task.StatusBlocked})
	if up.Status != task.StatusBlocked || up.RejectionCount != 2 {
		t.Fatalf("block: status=%s count=%d", up.Status, up.RejectionCount)
	}
}

func TestWorkerRegisterAndHeartbeat(t *testing.T) {
	s := NewMemory()
	s.ApplyEvent(task.Event{Type: task.EventRegistered, Worker: "w1", WorkerInfo: &task.WorkerInfo{Name: "w1", OS: "linux"}})

	ws := s.ListWorkers()
	if len(ws) != 1 || ws[0].Name != "w1" || ws[0].Busy {
		t.Fatalf("after register: %+v", ws)
	}

	s.ApplyEvent(task.Event{Type: task.EventHeartbeat, Worker: "w1", WorkerInfo: &task.WorkerInfo{Busy: true}})
	if ws = s.ListWorkers(); !ws[0].Busy {
		t.Fatalf("heartbeat should mark worker busy: %+v", ws)
	}
}

func TestSweepWorkersMarksOffline(t *testing.T) {
	s := NewMemory()
	now := time.Now()
	s.ApplyEvent(task.Event{Type: task.EventRegistered, Worker: "w1", WorkerInfo: &task.WorkerInfo{Name: "w1"}, At: now})

	if ws := s.ListWorkers(); !ws[0].Online || !ws[0].LastSeen.Equal(now) {
		t.Fatalf("register should mark worker online with last-seen: %+v", ws)
	}

	// Still within the window: no change.
	if s.SweepWorkers(35*time.Second, now.Add(20*time.Second)) {
		t.Fatalf("worker within window should stay online")
	}
	if ws := s.ListWorkers(); !ws[0].Online {
		t.Fatalf("worker should still be online: %+v", ws)
	}

	// Past the window: swept offline, and reported as changed once.
	if !s.SweepWorkers(35*time.Second, now.Add(40*time.Second)) {
		t.Fatalf("stale worker should be swept offline")
	}
	if ws := s.ListWorkers(); ws[0].Online {
		t.Fatalf("worker should be offline after sweep: %+v", ws)
	}
	if s.SweepWorkers(35*time.Second, now.Add(90*time.Second)) {
		t.Fatalf("already-offline worker should not report a change")
	}

	// A fresh heartbeat brings it back online.
	s.ApplyEvent(task.Event{Type: task.EventHeartbeat, Worker: "w1", WorkerInfo: &task.WorkerInfo{}, At: now.Add(95 * time.Second)})
	if ws := s.ListWorkers(); !ws[0].Online {
		t.Fatalf("heartbeat should bring worker back online: %+v", ws)
	}
}

func TestCatalogCreateAndUpsert(t *testing.T) {
	s := NewMemory()
	_ = s.CreateClient(board.Client{ID: "acme", Name: "Acme"})
	_ = s.CreateBoard(board.Board{ID: "b1", ClientID: "acme", Name: "Web", Type: board.TypeKanban})

	if len(s.ListClients()) != 1 || len(s.ListBoards()) != 1 {
		t.Fatalf("expected 1 client and 1 board")
	}

	// Same id upserts rather than duplicating.
	_ = s.CreateBoard(board.Board{ID: "b1", ClientID: "acme", Name: "Web v2", Type: board.TypeScrum})
	boards := s.ListBoards()
	if len(boards) != 1 || boards[0].Name != "Web v2" || boards[0].Type != board.TypeScrum {
		t.Fatalf("upsert failed: %+v", boards)
	}

	// Delete removes it; deleting again is a no-op.
	if err := s.DeleteBoard("b1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(s.ListBoards()) != 0 {
		t.Fatalf("board not deleted")
	}
	if err := s.DeleteBoard("b1"); err != nil {
		t.Fatalf("deleting missing board should be a no-op, got %v", err)
	}
}

func TestSeedIdempotent(t *testing.T) {
	s := NewMemory()
	if err := Seed(s); err != nil {
		t.Fatalf("seed: %v", err)
	}
	clients := len(s.ListClients())
	boards := len(s.ListBoards())
	if clients == 0 || boards == 0 {
		t.Fatal("seed produced no catalog")
	}
	if err := Seed(s); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	if len(s.ListClients()) != clients || len(s.ListBoards()) != boards {
		t.Fatal("seed is not idempotent")
	}
}

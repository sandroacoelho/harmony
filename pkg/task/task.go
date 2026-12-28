// Package task defines the core contract shared across the UI, the
// orchestrator and the workers: tasks, their lifecycle, events and
// capabilities.
package task

import "time"

// Harness identifies the code-agent harness that executes a task.
type Harness string

const (
	HarnessClaude   Harness = "claude"
	HarnessOpencode Harness = "opencode"
	HarnessCodex    Harness = "codex"
)

// Status is the lifecycle state of a task, mirrored on the board.
type Status string

const (
	StatusBacklog    Status = "backlog"
	StatusQueued     Status = "queued"
	StatusAssigned   Status = "assigned"
	StatusInProgress Status = "in_progress"
	StatusReview     Status = "review"
	StatusDone       Status = "done"
	StatusBlocked    Status = "blocked"
	StatusFailed     Status = "failed"
)

// Result is produced when a task finishes.
type Result struct {
	Branch  string `json:"branch,omitempty"`
	PRURL   string `json:"pr_url,omitempty"`
	Summary string `json:"summary,omitempty"`
	Log     string `json:"log,omitempty"`
}

// NoteKind distinguishes who wrote a note.
type NoteKind string

const (
	// NoteUser is an observation written by a person in the UI.
	NoteUser NoteKind = "user"
	// NoteWorker is an implementation detail reported by a worker.
	NoteWorker NoteKind = "worker"
)

// Note is a free-text annotation on a task: an observation from a person or an
// implementation detail from the worker that ran it.
type Note struct {
	ID     string    `json:"id"`
	Author string    `json:"author"`
	Kind   NoteKind  `json:"kind"`
	Body   string    `json:"body"`
	At     time.Time `json:"at"`
}

// RunStep is a single progress line from the worker, persisted on the task so
// the run is still visible after the fact. The log is reset at the start of
// each attempt and bounded in length.
type RunStep struct {
	Worker string    `json:"worker"`
	Line   string    `json:"line"`
	At     time.Time `json:"at"`
}

// Task is the core unit of work. It carries explicit, self-contained
// instructions: which harness to run, the target repository, the instruction
// text and the capabilities a worker must have to run it.
type Task struct {
	ID                   string       `json:"id"`
	ClientID             string       `json:"client_id"`
	BoardID              string       `json:"board_id"`
	Title                string       `json:"title"`
	Harness              Harness      `json:"harness"`
	TargetRepository     string       `json:"target_repository"`
	Instruction          string       `json:"instruction"`
	RequiredCapabilities []Capability `json:"required_capabilities"`
	Specialty            string       `json:"specialty"`
	System               string       `json:"system"`
	Status               Status       `json:"status"`
	AssignedWorker       string       `json:"assigned_worker,omitempty"`
	Result               *Result      `json:"result,omitempty"`
	Notes                []Note       `json:"notes,omitempty"`
	RunLog               []RunStep    `json:"run_log,omitempty"`
	RejectionCount       int          `json:"rejection_count"`
	CreatedBy            string       `json:"created_by"`
	CreatedAt            time.Time    `json:"created_at"`
	UpdatedAt            time.Time    `json:"updated_at"`
}

// RoutingKey is the topic-exchange key used to distribute the task:
// "<client>.<specialty>.<system>". Empty segments fall back to "_" so the key
// stays well-formed for topic matching.
func (t Task) RoutingKey() string {
	return segment(t.ClientID) + "." + segment(t.Specialty) + "." + segment(t.System)
}

func segment(s string) string {
	if s == "" {
		return "_"
	}
	return s
}

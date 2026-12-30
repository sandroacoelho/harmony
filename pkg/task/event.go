package task

import "time"

// EventType enumerates the events workers publish about the team and tasks.
type EventType string

const (
	EventRegistered EventType = "registered"
	EventHeartbeat  EventType = "heartbeat"
	EventStarted    EventType = "started"
	EventProgress   EventType = "progress"
	EventCompleted  EventType = "completed"
	EventFailed     EventType = "failed"
	EventRejected   EventType = "rejected"
	// EventNote appends a note to a task (a worker's implementation detail, or a
	// person's observation applied by the API).
	EventNote EventType = "note"
)

// WorkerInfo describes a machine on the team.
type WorkerInfo struct {
	Name         string       `json:"name"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	Capabilities []Capability `json:"capabilities"`
	Busy         bool         `json:"busy"`
	// Online is false once a machine has missed heartbeats past the orchestrator's
	// grace window; LastSeen is the timestamp of its most recent register/heartbeat.
	Online   bool      `json:"online"`
	LastSeen time.Time `json:"last_seen"`
}

// Event is a message a worker sends back to the orchestrator. Every event
// carries the worker name; task-related events also carry the task ID for
// correlation.
type Event struct {
	Type       EventType    `json:"type"`
	TaskID     string       `json:"task_id,omitempty"`
	Worker     string       `json:"worker"`
	Status     Status       `json:"status,omitempty"`
	Message    string       `json:"message,omitempty"`
	Missing    []Capability `json:"missing,omitempty"`
	Result     *Result      `json:"result,omitempty"`
	Note       *Note        `json:"note,omitempty"`
	WorkerInfo *WorkerInfo  `json:"worker_info,omitempty"`
	At         time.Time    `json:"at"`
}

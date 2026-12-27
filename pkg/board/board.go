// Package board defines the tenant catalog: clients and their boards. Each
// board carries a workflow type (Kanban or Scrum), chosen per board, so the UI
// renders the right columns for whichever board is selected.
package board

import "time"

// Type is a board's workflow style.
type Type string

const (
	TypeKanban Type = "kanban"
	TypeScrum  Type = "scrum"
)

// Valid reports whether t is a known board type.
func (t Type) Valid() bool {
	return t == TypeKanban || t == TypeScrum
}

// Client is a tenant: boards and tasks belong to exactly one client.
type Client struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Board is a workflow view within a client, with its own Kanban/Scrum type.
type Board struct {
	ID        string    `json:"id"`
	ClientID  string    `json:"client_id"`
	Name      string    `json:"name"`
	Type      Type      `json:"type"`
	CreatedAt time.Time `json:"created_at"`
}

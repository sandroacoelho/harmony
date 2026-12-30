package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sandroacoelho/harmony/pkg/board"
	"github.com/sandroacoelho/harmony/pkg/task"
)

// PostgresStore persists tasks in PostgreSQL (each task as a JSONB document) so
// board state survives restarts. Workers stay in memory: they are ephemeral and
// re-register when they reconnect.
type PostgresStore struct {
	pool    *pgxpool.Pool
	mu      sync.RWMutex
	workers map[string]task.WorkerInfo
}

// NewPostgres connects to the database, ensures the schema and returns a store.
func NewPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	s := &PostgresStore{pool: pool, workers: make(map[string]task.WorkerInfo)}
	if err := s.ensureSchema(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *PostgresStore) ensureSchema(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS tasks (
    id         TEXT PRIMARY KEY,
    client_id  TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    data       JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS tasks_created_at_idx ON tasks (created_at);

CREATE TABLE IF NOT EXISTS clients (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS boards (
    id         TEXT PRIMARY KEY,
    client_id  TEXT NOT NULL,
    name       TEXT NOT NULL,
    type       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS boards_client_idx ON boards (client_id);`)
	if err != nil {
		return fmt.Errorf("ensure schema: %w", err)
	}
	return nil
}

// CreateClient upserts a client.
func (s *PostgresStore) CreateClient(c board.Client) error {
	_, err := s.pool.Exec(context.Background(), `
INSERT INTO clients (id, name, created_at) VALUES ($1, $2, $3)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`,
		c.ID, c.Name, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert client: %w", err)
	}
	return nil
}

// ListClients returns all clients, by id.
func (s *PostgresStore) ListClients() []board.Client {
	rows, err := s.pool.Query(context.Background(), `SELECT id, name, created_at FROM clients ORDER BY id`)
	if err != nil {
		log.Printf("store: list clients: %v", err)
		return nil
	}
	defer rows.Close()
	out := make([]board.Client, 0)
	for rows.Next() {
		var c board.Client
		if err := rows.Scan(&c.ID, &c.Name, &c.CreatedAt); err != nil {
			log.Printf("store: scan client: %v", err)
			continue
		}
		out = append(out, c)
	}
	return out
}

// CreateBoard upserts a board.
func (s *PostgresStore) CreateBoard(b board.Board) error {
	_, err := s.pool.Exec(context.Background(), `
INSERT INTO boards (id, client_id, name, type, created_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET client_id = EXCLUDED.client_id, name = EXCLUDED.name, type = EXCLUDED.type`,
		b.ID, b.ClientID, b.Name, string(b.Type), b.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert board: %w", err)
	}
	return nil
}

// ListBoards returns all boards, by client then name.
func (s *PostgresStore) ListBoards() []board.Board {
	rows, err := s.pool.Query(context.Background(), `SELECT id, client_id, name, type, created_at FROM boards ORDER BY client_id, name`)
	if err != nil {
		log.Printf("store: list boards: %v", err)
		return nil
	}
	defer rows.Close()
	out := make([]board.Board, 0)
	for rows.Next() {
		var b board.Board
		var typ string
		if err := rows.Scan(&b.ID, &b.ClientID, &b.Name, &typ, &b.CreatedAt); err != nil {
			log.Printf("store: scan board: %v", err)
			continue
		}
		b.Type = board.Type(typ)
		out = append(out, b)
	}
	return out
}

// DeleteBoard removes a board by id.
func (s *PostgresStore) DeleteBoard(id string) error {
	if _, err := s.pool.Exec(context.Background(), `DELETE FROM boards WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete board: %w", err)
	}
	return nil
}

// CreateTask upserts a task.
func (s *PostgresStore) CreateTask(t task.Task) error {
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("marshal task: %w", err)
	}
	_, err = s.pool.Exec(context.Background(), `
INSERT INTO tasks (id, client_id, created_at, updated_at, data)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE
   SET client_id = EXCLUDED.client_id,
       updated_at = EXCLUDED.updated_at,
       data = EXCLUDED.data`,
		t.ID, t.ClientID, t.CreatedAt, t.UpdatedAt, data)
	if err != nil {
		return fmt.Errorf("insert task: %w", err)
	}
	return nil
}

// ListTasks returns all tasks, oldest first.
func (s *PostgresStore) ListTasks() []task.Task {
	rows, err := s.pool.Query(context.Background(), `SELECT data FROM tasks ORDER BY created_at`)
	if err != nil {
		log.Printf("store: list tasks: %v", err)
		return nil
	}
	defer rows.Close()
	out := make([]task.Task, 0)
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			log.Printf("store: scan task: %v", err)
			continue
		}
		var t task.Task
		if err := json.Unmarshal(data, &t); err != nil {
			log.Printf("store: unmarshal task: %v", err)
			continue
		}
		out = append(out, t)
	}
	return out
}

// ListWorkers returns all known workers, by name.
func (s *PostgresStore) ListWorkers() []task.WorkerInfo {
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
func (s *PostgresStore) SweepWorkers(ttl time.Duration, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sweepWorkers(s.workers, ttl, now)
}

// ApplyEvent records a worker event (in memory) and, for a task event, updates
// the persisted task inside a transaction, returning it for broadcast.
func (s *PostgresStore) ApplyEvent(e task.Event) (task.Task, bool) {
	if e.Type == task.EventRegistered || e.Type == task.EventHeartbeat {
		s.mu.Lock()
		applyWorkerEvent(s.workers, e)
		s.mu.Unlock()
	}

	if e.TaskID == "" {
		return task.Task{}, false
	}

	ctx := context.Background()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		log.Printf("store: apply event begin: %v", err)
		return task.Task{}, false
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var data []byte
	err = tx.QueryRow(ctx, `SELECT data FROM tasks WHERE id = $1 FOR UPDATE`, e.TaskID).Scan(&data)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("store: apply event select: %v", err)
		}
		return task.Task{}, false
	}
	var t task.Task
	if err := json.Unmarshal(data, &t); err != nil {
		log.Printf("store: apply event unmarshal: %v", err)
		return task.Task{}, false
	}
	applyEventToTask(&t, e)

	nd, err := json.Marshal(t)
	if err != nil {
		log.Printf("store: apply event marshal: %v", err)
		return task.Task{}, false
	}
	if _, err := tx.Exec(ctx, `UPDATE tasks SET data = $2, updated_at = $3 WHERE id = $1`, t.ID, nd, t.UpdatedAt); err != nil {
		log.Printf("store: apply event update: %v", err)
		return task.Task{}, false
	}
	if err := tx.Commit(ctx); err != nil {
		log.Printf("store: apply event commit: %v", err)
		return task.Task{}, false
	}
	return t, true
}

// Close releases the connection pool.
func (s *PostgresStore) Close() { s.pool.Close() }

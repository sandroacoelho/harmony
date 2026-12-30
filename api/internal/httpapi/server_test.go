package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sandroacoelho/harmony/api/internal/auth"
	"github.com/sandroacoelho/harmony/api/internal/httpapi"
	"github.com/sandroacoelho/harmony/pkg/board"
	"github.com/sandroacoelho/harmony/pkg/task"
)

type fakeStore struct {
	tasks         []task.Task
	boards        []board.Board
	clients       []board.Client
	createdTasks  []task.Task
	createdBoards []board.Board
}

func (f *fakeStore) CreateTask(t task.Task) error {
	f.createdTasks = append(f.createdTasks, t)
	return nil
}
func (f *fakeStore) ListTasks() []task.Task { return f.tasks }
func (f *fakeStore) ApplyEvent(e task.Event) (task.Task, bool) {
	for i := range f.tasks {
		if f.tasks[i].ID == e.TaskID {
			if e.Type == task.EventNote && e.Note != nil {
				f.tasks[i].Notes = append(f.tasks[i].Notes, *e.Note)
			}
			return f.tasks[i], true
		}
	}
	return task.Task{}, false
}
func (f *fakeStore) ListWorkers() []task.WorkerInfo    { return nil }
func (f *fakeStore) SweepWorkers(time.Duration, time.Time) bool { return false }
func (f *fakeStore) CreateClient(c board.Client) error { f.clients = append(f.clients, c); return nil }
func (f *fakeStore) ListClients() []board.Client       { return f.clients }
func (f *fakeStore) CreateBoard(b board.Board) error {
	f.createdBoards = append(f.createdBoards, b)
	return nil
}
func (f *fakeStore) ListBoards() []board.Board { return f.boards }
func (f *fakeStore) DeleteBoard(id string) error {
	kept := f.boards[:0]
	for _, b := range f.boards {
		if b.ID != id {
			kept = append(kept, b)
		}
	}
	f.boards = kept
	return nil
}

type fakePublisher struct{ published []task.Task }

func (f *fakePublisher) PublishTask(_ context.Context, t task.Task) error {
	f.published = append(f.published, t)
	return nil
}

type fakeVerifier struct{ byToken map[string]*auth.Identity }

func (f *fakeVerifier) Verify(_ context.Context, raw string) (*auth.Identity, error) {
	if id, ok := f.byToken[raw]; ok {
		return id, nil
	}
	return nil, errors.New("invalid token")
}

func newTestServer() http.Handler {
	store := &fakeStore{
		tasks:   []task.Task{{ID: "1", ClientID: "acme"}, {ID: "2", ClientID: "globex"}},
		clients: []board.Client{{ID: "acme"}, {ID: "globex"}},
		boards:  []board.Board{{ID: "acme-web", ClientID: "acme"}, {ID: "globex-main", ClientID: "globex"}},
	}
	ver := &fakeVerifier{byToken: map[string]*auth.Identity{
		"member-acme": {Username: "sandro", Roles: []string{"member"}, Clients: []string{"acme"}},
		"admin":       {Username: "maria", Roles: []string{"admin"}},
	}}
	return httpapi.New(store, &fakePublisher{}, httpapi.NewHub(), []string{"*"}, ver).Routes()
}

func do(t *testing.T, h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestHealthzOpen(t *testing.T) {
	if rr := do(t, newTestServer(), http.MethodGet, "/healthz", "", ""); rr.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", rr.Code)
	}
}

func TestTasksRequireToken(t *testing.T) {
	if rr := do(t, newTestServer(), http.MethodGet, "/api/tasks", "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", rr.Code)
	}
	if rr := do(t, newTestServer(), http.MethodGet, "/api/tasks", "bogus", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", rr.Code)
	}
}

func TestListTasksScopedByClient(t *testing.T) {
	h := newTestServer()

	rr := do(t, h, http.MethodGet, "/api/tasks", "member-acme", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("member tasks = %d", rr.Code)
	}
	var memberTasks []task.Task
	_ = json.Unmarshal(rr.Body.Bytes(), &memberTasks)
	if len(memberTasks) != 1 || memberTasks[0].ClientID != "acme" {
		t.Fatalf("member should see only acme tasks, got %+v", memberTasks)
	}

	rr = do(t, h, http.MethodGet, "/api/tasks", "admin", "")
	var adminTasks []task.Task
	_ = json.Unmarshal(rr.Body.Bytes(), &adminTasks)
	if len(adminTasks) != 2 {
		t.Fatalf("admin should see all tasks, got %d", len(adminTasks))
	}
}

func TestAddTaskNote(t *testing.T) {
	h := newTestServer()

	// A member annotates a task of their own client.
	rr := do(t, h, http.MethodPost, "/api/tasks/1/notes", "member-acme", `{"body":"Looks good"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("member note on acme task = %d, want 201", rr.Code)
	}
	var got task.Task
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if len(got.Notes) != 1 || got.Notes[0].Body != "Looks good" || got.Notes[0].Author != "sandro" || got.Notes[0].Kind != task.NoteUser {
		t.Fatalf("unexpected note: %+v", got.Notes)
	}

	// A member cannot annotate another client's task.
	if rr := do(t, h, http.MethodPost, "/api/tasks/2/notes", "member-acme", `{"body":"x"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("member note on globex task = %d, want 403", rr.Code)
	}
	// Empty body is rejected.
	if rr := do(t, h, http.MethodPost, "/api/tasks/1/notes", "admin", `{"body":"  "}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty note = %d, want 400", rr.Code)
	}
	// Unknown task is a 404.
	if rr := do(t, h, http.MethodPost, "/api/tasks/nope/notes", "admin", `{"body":"x"}`); rr.Code != http.StatusNotFound {
		t.Fatalf("note on missing task = %d, want 404", rr.Code)
	}
}

func TestCreateTaskClientAuthorization(t *testing.T) {
	h := newTestServer()
	body := func(client string) string {
		return `{"client_id":"` + client + `","harness":"claude","target_repository":"r","instruction":"i"}`
	}

	if rr := do(t, h, http.MethodPost, "/api/tasks", "member-acme", body("globex")); rr.Code != http.StatusForbidden {
		t.Fatalf("member creating for globex = %d, want 403", rr.Code)
	}
	if rr := do(t, h, http.MethodPost, "/api/tasks", "member-acme", body("acme")); rr.Code != http.StatusCreated {
		t.Fatalf("member creating for acme = %d, want 201", rr.Code)
	}
}

func TestListBoardsScopedByClient(t *testing.T) {
	h := newTestServer()
	rr := do(t, h, http.MethodGet, "/api/boards", "member-acme", "")
	var boards []board.Board
	_ = json.Unmarshal(rr.Body.Bytes(), &boards)
	if len(boards) != 1 || boards[0].ClientID != "acme" {
		t.Fatalf("member should see only acme boards, got %+v", boards)
	}
}

func TestCreateClientAdminOnly(t *testing.T) {
	h := newTestServer()
	if rr := do(t, h, http.MethodPost, "/api/clients", "member-acme", `{"name":"Nope"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("member creating client = %d, want 403", rr.Code)
	}
	if rr := do(t, h, http.MethodPost, "/api/clients", "admin", `{"name":"Initech"}`); rr.Code != http.StatusCreated {
		t.Fatalf("admin creating client = %d, want 201", rr.Code)
	}
}

func TestDeleteBoardAdminOnly(t *testing.T) {
	h := newTestServer()

	if rr := do(t, h, http.MethodDelete, "/api/boards/acme-web", "member-acme", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("member deleting board = %d, want 403", rr.Code)
	}
	if rr := do(t, h, http.MethodDelete, "/api/boards/does-not-exist", "admin", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("admin deleting missing board = %d, want 404", rr.Code)
	}
	if rr := do(t, h, http.MethodDelete, "/api/boards/acme-web", "admin", ""); rr.Code != http.StatusNoContent {
		t.Fatalf("admin deleting board = %d, want 204", rr.Code)
	}
}

func TestCreateBoardValidation(t *testing.T) {
	h := newTestServer()
	if rr := do(t, h, http.MethodPost, "/api/boards", "member-acme", `{"name":"Bad","type":"waterfall"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid board type = %d, want 400", rr.Code)
	}
	if rr := do(t, h, http.MethodPost, "/api/boards", "member-acme", `{"name":"Good","type":"scrum"}`); rr.Code != http.StatusCreated {
		t.Fatalf("valid board = %d, want 201", rr.Code)
	}
	if rr := do(t, h, http.MethodPost, "/api/boards", "member-acme", `{"client_id":"globex","name":"X","type":"kanban"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("member board for globex = %d, want 403", rr.Code)
	}
}

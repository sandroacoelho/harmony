package runner

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandroacoelho/harmony/pkg/task"
)

// gitOrSkip skips the test when git is unavailable (the real runner shells out
// to it).
func gitOrSkip(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

func initBareOrigin(t *testing.T) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "--bare", origin).CombinedOutput(); err != nil {
		t.Fatalf("init bare origin: %v: %s", err, out)
	}
	return origin
}

func TestRealRunnerCommitsAndPushes(t *testing.T) {
	gitOrSkip(t)
	origin := initBareOrigin(t)

	r := Runner{
		Simulate: false,
		Push:     true,
		WorkRoot: t.TempDir(),
		// Stub harness: produce a file change. The appended instruction becomes an
		// ignored positional argument to the shell.
		Harness: map[task.Harness][]string{
			task.HarnessClaude: {"sh", "-c", "echo generated > out.txt"},
		},
	}
	tk := task.Task{
		ID:               "abcdef123456",
		Harness:          task.HarnessClaude,
		TargetRepository: origin,
		Instruction:      "add a file",
		Title:            "Add out.txt",
	}

	res, err := r.Run(context.Background(), tk, map[string]string{"github_token": "x"}, func(string) {})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Branch != "harmony/abcdef12" {
		t.Fatalf("branch = %q, want harmony/abcdef12", res.Branch)
	}
	if !strings.Contains(res.Summary, "pushed") {
		t.Fatalf("summary = %q, want it to mention pushed", res.Summary)
	}

	// The branch must now exist in the origin repository.
	if out, err := exec.Command("git", "-C", origin, "rev-parse", "--verify", "refs/heads/harmony/abcdef12").CombinedOutput(); err != nil {
		t.Fatalf("branch not pushed to origin: %v: %s", err, out)
	}
}

func TestRealRunnerNoChanges(t *testing.T) {
	gitOrSkip(t)
	origin := initBareOrigin(t)

	r := Runner{
		Simulate: false,
		WorkRoot: t.TempDir(),
		Harness: map[task.Harness][]string{
			task.HarnessClaude: {"true"}, // produces no change
		},
	}
	tk := task.Task{ID: "deadbeef0000", Harness: task.HarnessClaude, TargetRepository: origin, Instruction: "noop"}

	res, err := r.Run(context.Background(), tk, nil, func(string) {})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(res.Summary, "no changes") {
		t.Fatalf("summary = %q, want no changes", res.Summary)
	}
}

func TestResolveRepoURL(t *testing.T) {
	cases := map[string]string{
		"github.com/acme/web":       "https://github.com/acme/web",
		"https://example.com/x.git": "https://example.com/x.git",
		"/tmp/local/repo":           "/tmp/local/repo",
		"git@github.com:acme/web":   "git@github.com:acme/web",
	}
	for in, want := range cases {
		if got := resolveRepoURL(in, "https://"); got != want {
			t.Errorf("resolveRepoURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCredsEnvUppercases(t *testing.T) {
	env := credsEnv(map[string]string{"github_token": "abc"})
	if len(env) != 1 || env[0] != "GITHUB_TOKEN=abc" {
		t.Fatalf("credsEnv = %v, want [GITHUB_TOKEN=abc]", env)
	}
}

func TestSimulatedStillWorks(t *testing.T) {
	r := Runner{Simulate: true}
	res, err := r.Run(context.Background(), task.Task{ID: "abcdef123456"}, nil, func(string) {})
	if err != nil || res.Branch != "harmony/abcdef12" {
		t.Fatalf("simulated run: err=%v branch=%q", err, res.Branch)
	}
}

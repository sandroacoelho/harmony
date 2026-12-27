// Package runner executes a task's harness. It ships a simulated runner (fake
// progress, no side effects) and a real runner that clones the target
// repository, invokes the installed harness binary (claude / opencode / codex)
// on a fresh branch, and commits whatever the harness produced.
package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sandroacoelho/harmony/pkg/task"
)

// Runner executes tasks. When Simulate is true it fakes the work with progress
// lines instead of invoking a real harness.
type Runner struct {
	Simulate bool
	// RepoBase prefixes a target repository that is not already a URL or path,
	// e.g. "https://" turns "github.com/acme/web" into "https://github.com/acme/web".
	RepoBase string
	// Push, when true, pushes the work branch to origin after committing.
	Push bool
	// WorkRoot is the base directory for per-task workspaces (default: temp dir).
	WorkRoot string
	// Harness overrides the argv used to invoke a harness (mainly for tests);
	// nil uses the built-in defaults.
	Harness map[task.Harness][]string
	// Git is the git binary to use (default: "git").
	Git string
}

// Run executes the task, reporting each step through the progress callback, and
// returns a result on success. creds holds the client-scoped credentials fetched
// from the registry; the real runner injects them into the harness environment
// (as uppercased env vars), while the simulated runner only reports how many
// were supplied (never their values).
func (r Runner) Run(ctx context.Context, t task.Task, creds map[string]string, progress func(line string)) (task.Result, error) {
	if !r.Simulate {
		return r.runReal(ctx, t, creds, progress)
	}

	steps := []string{
		fmt.Sprintf("preparing workspace for %s", t.TargetRepository),
		fmt.Sprintf("injecting %d credential(s) into environment", len(creds)),
		fmt.Sprintf("invoking %s harness", t.Harness),
		"applying changes from instruction",
		"running checks",
	}
	for _, step := range steps {
		select {
		case <-ctx.Done():
			return task.Result{}, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
		progress(step)
	}

	return task.Result{
		Branch:  "harmony/" + shortID(t.ID),
		Summary: "simulated run completed",
		Log:     "all steps completed (simulated)",
	}, nil
}

// runReal clones the target repo, runs the harness on a new branch and commits
// its output.
func (r Runner) runReal(ctx context.Context, t task.Task, creds map[string]string, progress func(string)) (task.Result, error) {
	git := r.Git
	if git == "" {
		git = "git"
	}
	root := r.WorkRoot
	if root == "" {
		root = os.TempDir()
	}
	work, err := os.MkdirTemp(root, "harmony-"+shortID(t.ID)+"-")
	if err != nil {
		return task.Result{}, fmt.Errorf("create workspace: %w", err)
	}
	defer os.RemoveAll(work)

	repo := resolveRepoURL(t.TargetRepository, r.RepoBase)
	progress("cloning " + repo)
	if out, err := r.run(ctx, "", nil, progress, git, "clone", repo, work); err != nil {
		return task.Result{}, fmt.Errorf("git clone: %w: %s", err, tail(out))
	}

	branch := "harmony/" + shortID(t.ID)
	if out, err := r.run(ctx, work, nil, progress, git, "checkout", "-b", branch); err != nil {
		return task.Result{}, fmt.Errorf("git checkout: %w: %s", err, tail(out))
	}

	argv, err := r.harnessArgv(t.Harness)
	if err != nil {
		return task.Result{}, err
	}
	argv = append(argv, t.Instruction)
	env := append(os.Environ(), credsEnv(creds)...)
	progress(fmt.Sprintf("invoking %s harness", t.Harness))
	hlog, err := r.run(ctx, work, env, progress, argv[0], argv[1:]...)
	if err != nil {
		return task.Result{}, fmt.Errorf("harness %s: %w: %s", t.Harness, err, tail(hlog))
	}

	if out, err := r.run(ctx, work, nil, progress, git, "add", "-A"); err != nil {
		return task.Result{}, fmt.Errorf("git add: %w: %s", err, tail(out))
	}
	status, err := r.run(ctx, work, nil, func(string) {}, git, "status", "--porcelain")
	if err != nil {
		return task.Result{}, fmt.Errorf("git status: %w: %s", err, tail(status))
	}

	committed := false
	if strings.TrimSpace(status) != "" {
		msg := "harmony: " + commitTitle(t)
		if out, err := r.run(ctx, work, nil, progress, git,
			"-c", "user.email=worker@harmony.local",
			"-c", "user.name=Harmony Worker",
			"-c", "commit.gpgsign=false",
			"commit", "-m", msg); err != nil {
			return task.Result{}, fmt.Errorf("git commit: %w: %s", err, tail(out))
		}
		committed = true
	} else {
		progress("harness produced no changes")
	}

	if committed && r.Push {
		progress("pushing " + branch)
		if out, err := r.run(ctx, work, env, progress, git, "push", "-u", "origin", branch); err != nil {
			return task.Result{}, fmt.Errorf("git push: %w: %s", err, tail(out))
		}
	}

	summary := "no changes produced"
	if committed {
		summary = "committed to " + branch
		if r.Push {
			summary += " and pushed"
		}
	}
	return task.Result{Branch: branch, Summary: summary, Log: tail(hlog)}, nil
}

// harnessArgv returns the command used to invoke a harness, honoring an override
// and otherwise the built-in default (verifying the binary is on PATH).
func (r Runner) harnessArgv(h task.Harness) ([]string, error) {
	if argv, ok := r.Harness[h]; ok && len(argv) > 0 {
		return append([]string(nil), argv...), nil
	}
	var argv []string
	switch h {
	case task.HarnessClaude:
		argv = []string{"claude", "-p"}
	case task.HarnessOpencode:
		argv = []string{"opencode", "run"}
	case task.HarnessCodex:
		argv = []string{"codex", "exec"}
	default:
		return nil, fmt.Errorf("unknown harness %q", h)
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil, fmt.Errorf("harness %q not installed (%s not found in PATH)", h, argv[0])
	}
	return argv, nil
}

// run executes a command, streaming its output line by line to progress and
// returning the full captured output.
func (r Runner) run(ctx context.Context, dir string, env []string, progress func(string), name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	var buf bytes.Buffer
	lw := &lineWriter{emit: progress}
	cmd.Stdout = io.MultiWriter(&buf, lw)
	cmd.Stderr = io.MultiWriter(&buf, lw)
	err := cmd.Run()
	lw.flush()
	return buf.String(), err
}

// lineWriter splits written bytes into lines and emits each non-empty line.
type lineWriter struct {
	buf  []byte
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.line(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.line(w.buf)
		w.buf = nil
	}
}

func (w *lineWriter) line(b []byte) {
	if s := strings.TrimRight(string(b), "\r"); s != "" {
		w.emit(s)
	}
}

// resolveRepoURL turns a bare "host/owner/repo" into a clone URL using base,
// leaving an explicit URL or filesystem path untouched.
func resolveRepoURL(repo, base string) string {
	if repo == "" {
		return repo
	}
	if strings.Contains(repo, "://") || strings.HasPrefix(repo, "/") ||
		strings.HasPrefix(repo, "git@") || strings.HasPrefix(repo, "file:") {
		return repo
	}
	if base == "" {
		base = "https://"
	}
	return base + repo
}

// credsEnv renders credentials as uppercased KEY=value environment entries, so a
// credential named "github_token" reaches the harness as GITHUB_TOKEN.
func credsEnv(creds map[string]string) []string {
	out := make([]string, 0, len(creds))
	for k, v := range creds {
		out = append(out, strings.ToUpper(k)+"="+v)
	}
	return out
}

func commitTitle(t task.Task) string {
	if t.Title != "" {
		return t.Title
	}
	line := t.Instruction
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 60 {
		line = line[:60]
	}
	if line == "" {
		line = "task " + shortID(t.ID)
	}
	return line
}

// tail keeps the last portion of a long log so results stay bounded.
func tail(s string) string {
	const max = 2000
	if len(s) <= max {
		return s
	}
	return "…" + s[len(s)-max:]
}

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

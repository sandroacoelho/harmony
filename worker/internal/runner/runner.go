// Package runner executes a task's harness. The walking skeleton ships a
// simulated runner; a real runner will invoke the installed harness binary
// (claude / opencode / codex) in the target repository.
package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/sandroacoelho/harmony/pkg/task"
)

// Runner executes tasks. When Simulate is true it fakes the work with progress
// lines instead of invoking a real harness.
type Runner struct {
	Simulate bool
}

// Run executes the task, reporting each step through the progress callback, and
// returns a result on success. creds holds the client-scoped credentials fetched
// from the registry; a real runner injects them into the harness environment,
// while the simulated runner only reports how many were supplied (never their
// values).
func (r Runner) Run(ctx context.Context, t task.Task, creds map[string]string, progress func(line string)) (task.Result, error) {
	if !r.Simulate {
		// A real harness invocation is the next increment. Until then, be honest
		// rather than pretend to run one.
		return task.Result{}, fmt.Errorf("real harness execution not implemented yet; set HARMONY_SIMULATE=true")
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

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

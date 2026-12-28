// Command worker turns a machine into a member of the Harmony team: it
// self-registers its capabilities, binds to the routing patterns it can serve,
// and executes one task at a time with a harness. Tasks whose required
// capabilities it lacks are rejected (and requeued) before acknowledgement.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sandroacoelho/harmony/pkg/mq"
	"github.com/sandroacoelho/harmony/pkg/task"
	"github.com/sandroacoelho/harmony/worker/internal/runner"
	"github.com/sandroacoelho/harmony/worker/internal/vault"
)

func main() {
	amqpURL := env("HARMONY_AMQP_URL", "amqp://harmony:harmony@localhost:5672/")
	name := env("HARMONY_WORKER_NAME", defaultName())
	simulate := env("HARMONY_SIMULATE", "true") == "true"

	caps := task.ParseCapabilities(env("HARMONY_CAPABILITIES", "harness=claude"))
	// OS and architecture are always part of a worker's capabilities, so a task
	// can require a specific platform.
	caps = append(caps,
		task.Capability{Kind: "os", Value: runtime.GOOS},
		task.Capability{Kind: "arch", Value: runtime.GOARCH},
	)
	capSet := task.NewCapabilitySet(caps)

	broker := mustConnect(amqpURL)
	defer broker.Close()
	if err := broker.DeclareTopology(); err != nil {
		log.Fatalf("declare topology: %v", err)
	}

	info := task.WorkerInfo{Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, Capabilities: caps}
	ctx := context.Background()
	if err := broker.PublishEvent(ctx, task.Event{Type: task.EventRegistered, Worker: name, WorkerInfo: &info, At: time.Now()}); err != nil {
		log.Printf("register: %v", err)
	}
	log.Printf("worker %q joined the team (os=%s arch=%s) with %d capabilities", name, runtime.GOOS, runtime.GOARCH, len(caps))

	go heartbeat(broker, info)

	patterns := bindingPatterns(caps)
	log.Printf("binding to routing patterns: %v", patterns)
	tasks, err := broker.ConsumeTasks(name, patterns)
	if err != nil {
		log.Fatalf("consume tasks: %v", err)
	}

	run := runner.Runner{
		Simulate: simulate,
		RepoBase: env("HARMONY_REPO_BASE", "https://"),
		Push:     env("HARMONY_PUSH", "false") == "true",
		WorkRoot: env("HARMONY_WORK_ROOT", ""),
	}
	if !simulate {
		log.Printf("real harness execution enabled (repo_base=%s push=%v)", run.RepoBase, run.Push)
	}
	vc := newVault()
	for d := range tasks {
		handle(broker, name, capSet, run, vc, d)
	}
}

// newVault builds the OpenBao client when the integration is enabled, otherwise
// returns nil (the worker then runs without fetching credentials).
func newVault() *vault.Client {
	if env("HARMONY_OPENBAO_ENABLED", "false") != "true" {
		return nil
	}
	cfg := vault.Config{
		Addr:         env("HARMONY_OPENBAO_ADDR", "http://localhost:8200"),
		Mount:        env("HARMONY_OPENBAO_KV_MOUNT", "secret"),
		Mode:         env("HARMONY_OPENBAO_AUTH", "token"),
		Token:        env("HARMONY_OPENBAO_TOKEN", ""),
		TokenURL:     env("HARMONY_OIDC_TOKEN_URL", ""),
		ClientID:     env("HARMONY_OIDC_CLIENT_ID", ""),
		ClientSecret: env("HARMONY_OIDC_CLIENT_SECRET", ""),
		Role:         env("HARMONY_OPENBAO_JWT_ROLE", "harmony-worker"),
	}
	log.Printf("OpenBao integration enabled (addr=%s mount=%s auth=%s)", cfg.Addr, cfg.Mount, cfg.Mode)
	return vault.New(cfg)
}

// handle validates capabilities, then either rejects/requeues the task or runs
// it, reporting events throughout.
func handle(b *mq.Broker, name string, capSet task.CapabilitySet, run runner.Runner, vc *vault.Client, d mq.TaskDelivery) {
	ctx := context.Background()
	t := d.Task

	if missing := capSet.Missing(t.RequiredCapabilities); len(missing) > 0 {
		reason := "missing capabilities: " + joinCaps(missing)
		t.RejectionCount++
		if t.RejectionCount >= mq.MaxRejections {
			log.Printf("task %s dead-lettered: %s", shortID(t.ID), reason)
			_ = b.PublishEvent(ctx, task.Event{Type: task.EventRejected, TaskID: t.ID, Worker: name, Status: task.StatusBlocked, Message: "no capable worker: " + reason, Missing: missing, At: time.Now()})
			_ = b.DeadLetter(ctx, t)
		} else {
			log.Printf("task %s rejected (%d/%d): %s", shortID(t.ID), t.RejectionCount, mq.MaxRejections, reason)
			_ = b.PublishEvent(ctx, task.Event{Type: task.EventRejected, TaskID: t.ID, Worker: name, Message: reason, Missing: missing, At: time.Now()})
			_ = b.PublishTask(ctx, t) // requeue carrying the updated rejection count
		}
		_ = d.Ack()
		return
	}

	log.Printf("task %s started", shortID(t.ID))
	_ = b.PublishEvent(ctx, task.Event{Type: task.EventStarted, TaskID: t.ID, Worker: name, Status: task.StatusInProgress, At: time.Now()})

	// Fetch client-scoped credentials from the registry before executing. The
	// worker is capable (harness matches) but cannot run without them, so a
	// fetch failure is a task failure, not a capability rejection.
	var creds map[string]string
	if vc != nil {
		cr, err := vc.FetchClientCredentials(ctx, t.ClientID)
		if err != nil {
			log.Printf("task %s failed: credential fetch: %v", shortID(t.ID), err)
			_ = b.PublishEvent(ctx, task.Event{Type: task.EventFailed, TaskID: t.ID, Worker: name, Status: task.StatusFailed, Message: "credential fetch failed: " + err.Error(), At: time.Now()})
			_ = d.Ack()
			return
		}
		creds = cr.Values
		msg := fmt.Sprintf("fetched %d credential(s) %v for client %q from OpenBao", len(creds), cr.Keys(), t.ClientID)
		if cr.LeaseDuration > 0 {
			msg += fmt.Sprintf(" (lease %ds)", cr.LeaseDuration)
		}
		log.Printf("task %s: %s", shortID(t.ID), msg)
		_ = b.PublishEvent(ctx, task.Event{Type: task.EventProgress, TaskID: t.ID, Worker: name, Message: msg, At: time.Now()})
	}

	res, err := run.Run(ctx, t, creds, func(line string) {
		_ = b.PublishEvent(ctx, task.Event{Type: task.EventProgress, TaskID: t.ID, Worker: name, Message: line, At: time.Now()})
	})
	if err != nil {
		log.Printf("task %s failed: %v", shortID(t.ID), err)
		workerNote(ctx, b, t.ID, name, "Run failed: "+err.Error())
		_ = b.PublishEvent(ctx, task.Event{Type: task.EventFailed, TaskID: t.ID, Worker: name, Status: task.StatusFailed, Message: err.Error(), At: time.Now()})
	} else {
		log.Printf("task %s completed", shortID(t.ID))
		workerNote(ctx, b, t.ID, name, implementationDetail(res))
		_ = b.PublishEvent(ctx, task.Event{Type: task.EventCompleted, TaskID: t.ID, Worker: name, Status: task.StatusReview, Result: &res, At: time.Now()})
	}
	_ = d.Ack()
}

// workerNote publishes an implementation-detail note from the worker onto the
// task, so it shows up in the task's thread alongside human observations.
func workerNote(ctx context.Context, b *mq.Broker, taskID, worker, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	note := task.Note{ID: uuid.NewString(), Author: worker, Kind: task.NoteWorker, Body: body, At: time.Now()}
	_ = b.PublishEvent(ctx, task.Event{Type: task.EventNote, TaskID: taskID, Worker: worker, Note: &note, At: note.At})
}

// implementationDetail renders a worker's result as a readable note body.
func implementationDetail(res task.Result) string {
	var parts []string
	if res.Summary != "" {
		parts = append(parts, res.Summary)
	}
	if res.Branch != "" {
		parts = append(parts, "Branch: "+res.Branch)
	}
	if res.PRURL != "" {
		parts = append(parts, "PR: "+res.PRURL)
	}
	detail := strings.Join(parts, "\n")
	if res.Log != "" {
		if detail != "" {
			detail += "\n\n"
		}
		detail += res.Log
	}
	if detail == "" {
		detail = "Completed with no changes."
	}
	return detail
}

// bindingPatterns derives topic bindings from the worker's client capabilities.
// A worker with client=<x> capabilities binds "<x>.#"; one with none serves all
// clients ("#").
func bindingPatterns(caps []task.Capability) []string {
	var patterns []string
	for _, c := range caps {
		if c.Kind == "client" {
			patterns = append(patterns, c.Value+".#")
		}
	}
	if len(patterns) == 0 {
		patterns = []string{"#"}
	}
	return patterns
}

func heartbeat(b *mq.Broker, info task.WorkerInfo) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		hb := info
		_ = b.PublishEvent(context.Background(), task.Event{Type: task.EventHeartbeat, Worker: info.Name, WorkerInfo: &hb, At: time.Now()})
	}
}

func mustConnect(url string) *mq.Broker {
	for i := 0; i < 30; i++ {
		b, err := mq.Connect(url)
		if err == nil {
			return b
		}
		log.Printf("waiting for broker (attempt %d): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	log.Fatal("could not connect to broker")
	return nil
}

func joinCaps(caps []task.Capability) string {
	parts := make([]string, 0, len(caps))
	for _, c := range caps {
		parts = append(parts, c.String())
	}
	return strings.Join(parts, ", ")
}

func shortID(id string) string {
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

func defaultName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return fmt.Sprintf("worker-%d", time.Now().Unix())
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

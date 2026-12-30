// Command api is the Harmony orchestrator: it exposes REST + WebSocket, publishes
// tasks to RabbitMQ and consumes worker events to keep board state live.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sandroacoelho/harmony/api/internal/auth"
	"github.com/sandroacoelho/harmony/api/internal/httpapi"
	"github.com/sandroacoelho/harmony/api/internal/store"
	"github.com/sandroacoelho/harmony/pkg/mq"
	"github.com/sandroacoelho/harmony/pkg/task"
)

func main() {
	amqpURL := env("HARMONY_AMQP_URL", "amqp://harmony:harmony@localhost:5672/")
	addr := env("HARMONY_API_ADDR", ":8080")
	corsOrigins := strings.Split(env("HARMONY_CORS_ORIGINS", "http://localhost:5173"), ",")

	broker := mustConnect(amqpURL)
	defer broker.Close()
	if err := broker.DeclareTopology(); err != nil {
		log.Fatalf("declare topology: %v", err)
	}

	var st store.Store
	if dsn := env("HARMONY_DATABASE_URL", ""); dsn != "" {
		st = mustPostgres(dsn)
		log.Printf("task store: postgres")
	} else {
		st = store.NewMemory()
		log.Printf("task store: in-memory")
	}
	if err := store.Seed(st); err != nil {
		log.Printf("seed catalog: %v", err)
	}
	hub := httpapi.NewHub()

	events, err := broker.ConsumeEvents()
	if err != nil {
		log.Fatalf("consume events: %v", err)
	}
	go func() {
		for e := range events {
			if t, ok := st.ApplyEvent(e); ok {
				// A progress event appends to the task's persisted RunLog, so the
				// task broadcast streams the running log live and survives reload.
				hub.Broadcast("task", t)
			}
			if e.Type == task.EventRegistered || e.Type == task.EventHeartbeat {
				hub.Broadcast("workers", st.ListWorkers())
			}
		}
	}()

	// Workers heartbeat every 10s; mark a machine offline once it has missed a
	// few in a row, and broadcast so the fleet view reflects it without a task
	// event to piggyback on.
	go func() {
		const staleAfter = 35 * time.Second
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if st.SweepWorkers(staleAfter, time.Now()) {
				hub.Broadcast("workers", st.ListWorkers())
			}
		}
	}()

	var verifier httpapi.TokenVerifier
	if issuer := env("HARMONY_OIDC_ISSUER", ""); issuer != "" {
		verifier = mustVerifier(issuer, env("HARMONY_OIDC_DISCOVERY_URL", ""))
		log.Printf("OIDC auth enabled (issuer=%s)", issuer)
	}

	srv := httpapi.New(st, broker, hub, corsOrigins, verifier)
	log.Printf("orchestrator API listening on %s", addr)
	if err := http.ListenAndServe(addr, srv.Routes()); err != nil {
		log.Fatal(err)
	}
}

// mustConnect retries so the orchestrator can start before RabbitMQ is ready.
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

// mustPostgres builds the Postgres store, retrying so the API can start before
// the database is ready.
func mustPostgres(dsn string) store.Store {
	for i := 0; i < 30; i++ {
		s, err := store.NewPostgres(context.Background(), dsn)
		if err == nil {
			return s
		}
		log.Printf("waiting for postgres (attempt %d): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	log.Fatal("could not connect to postgres")
	return nil
}

// mustVerifier builds the OIDC verifier, retrying so the API can start before
// Keycloak is ready.
func mustVerifier(issuer, discovery string) httpapi.TokenVerifier {
	for i := 0; i < 30; i++ {
		v, err := auth.New(context.Background(), issuer, discovery)
		if err == nil {
			return v
		}
		log.Printf("waiting for OIDC issuer (attempt %d): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	log.Fatal("could not initialize OIDC verifier")
	return nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Command api is the Harmony orchestrator: it exposes REST + WebSocket, publishes
// tasks to RabbitMQ and consumes worker events to keep board state live.
package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sandrocoelholtda/harmony/api/internal/httpapi"
	"github.com/sandrocoelholtda/harmony/api/internal/store"
	"github.com/sandrocoelholtda/harmony/pkg/mq"
	"github.com/sandrocoelholtda/harmony/pkg/task"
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

	st := store.NewMemory()
	hub := httpapi.NewHub()

	events, err := broker.ConsumeEvents()
	if err != nil {
		log.Fatalf("consume events: %v", err)
	}
	go func() {
		for e := range events {
			if t, ok := st.ApplyEvent(e); ok {
				hub.Broadcast("task", t)
			}
			if e.Type == task.EventRegistered || e.Type == task.EventHeartbeat {
				hub.Broadcast("workers", st.ListWorkers())
			}
		}
	}()

	srv := httpapi.New(st, broker, hub, corsOrigins)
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

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

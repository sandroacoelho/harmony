// Package mq centralizes the RabbitMQ topology and the publish/consume helpers
// shared by the orchestrator and the workers, so both agree on exchange names,
// routing and the dead-letter policy.
package mq

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sandrocoelholtda/harmony/pkg/task"
)

const (
	// TasksExchange is the topic exchange tasks are published to. Routing key:
	// "<client>.<specialty>.<system>".
	TasksExchange = "harmony.tasks"
	// EventsExchange is the fanout exchange workers publish events to.
	EventsExchange = "harmony.events"
	// EventsQueue is the orchestrator's queue bound to EventsExchange.
	EventsQueue = "harmony.events.q"
	// DLXExchange collects tasks that no capable worker could run.
	DLXExchange = "harmony.tasks.dlx"
	// DLQQueue is the dead-letter queue bound to DLXExchange.
	DLQQueue = "harmony.tasks.blocked"

	// MaxRejections bounds how many times a task may be requeued after a
	// capability rejection before it is dead-lettered as blocked.
	MaxRejections = 5
)

// Broker wraps an AMQP connection. It uses one channel for publishing (guarded
// by a mutex, since an AMQP channel is not safe for concurrent use) and one for
// consuming/acking.
type Broker struct {
	conn  *amqp.Connection
	pub   *amqp.Channel
	con   *amqp.Channel
	pubMu sync.Mutex
}

// Connect dials the broker and opens the publish and consume channels.
func Connect(url string) (*Broker, error) {
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, err
	}
	pub, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	con, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Broker{conn: conn, pub: pub, con: con}, nil
}

// Close releases the channels and connection.
func (b *Broker) Close() {
	if b.pub != nil {
		_ = b.pub.Close()
	}
	if b.con != nil {
		_ = b.con.Close()
	}
	if b.conn != nil {
		_ = b.conn.Close()
	}
}

// DeclareTopology declares the exchanges, the events queue and the dead-letter
// queue. It is idempotent and safe to call from every component.
func (b *Broker) DeclareTopology() error {
	if err := b.pub.ExchangeDeclare(TasksExchange, "topic", true, false, false, false, nil); err != nil {
		return err
	}
	if err := b.pub.ExchangeDeclare(EventsExchange, "fanout", true, false, false, false, nil); err != nil {
		return err
	}
	if err := b.pub.ExchangeDeclare(DLXExchange, "fanout", true, false, false, false, nil); err != nil {
		return err
	}
	if _, err := b.pub.QueueDeclare(EventsQueue, true, false, false, false, nil); err != nil {
		return err
	}
	if err := b.pub.QueueBind(EventsQueue, "", EventsExchange, false, nil); err != nil {
		return err
	}
	if _, err := b.pub.QueueDeclare(DLQQueue, true, false, false, false, nil); err != nil {
		return err
	}
	return b.pub.QueueBind(DLQQueue, "", DLXExchange, false, nil)
}

// PublishTask publishes a task to the topic exchange with its routing key.
func (b *Broker) PublishTask(ctx context.Context, t task.Task) error {
	return b.publish(ctx, TasksExchange, t.RoutingKey(), t, t.ID)
}

// PublishEvent publishes a worker event to the events exchange.
func (b *Broker) PublishEvent(ctx context.Context, e task.Event) error {
	return b.publish(ctx, EventsExchange, "", e, "")
}

// DeadLetter sends a task to the dead-letter exchange (blocked).
func (b *Broker) DeadLetter(ctx context.Context, t task.Task) error {
	return b.publish(ctx, DLXExchange, "", t, t.ID)
}

func (b *Broker) publish(ctx context.Context, exchange, key string, v any, msgID string) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b.pubMu.Lock()
	defer b.pubMu.Unlock()
	return b.pub.PublishWithContext(ctx, exchange, key, false, false, amqp.Publishing{
		ContentType:  "application/json",
		Body:         body,
		DeliveryMode: amqp.Persistent,
		MessageId:    msgID,
		Timestamp:    time.Now(),
	})
}

// ConsumeEvents returns a channel of worker events (used by the orchestrator).
// Events are auto-acked.
func (b *Broker) ConsumeEvents() (<-chan task.Event, error) {
	deliveries, err := b.con.Consume(EventsQueue, "", true, false, false, false, nil)
	if err != nil {
		return nil, err
	}
	out := make(chan task.Event)
	go func() {
		defer close(out)
		for d := range deliveries {
			var e task.Event
			if json.Unmarshal(d.Body, &e) == nil {
				out <- e
			}
		}
	}()
	return out, nil
}

// TaskDelivery is a received task plus its acknowledgement handle.
type TaskDelivery struct {
	Task     task.Task
	delivery amqp.Delivery
}

// Ack acknowledges the delivery. It must be called from the single goroutine
// that ranges over the ConsumeTasks channel.
func (d TaskDelivery) Ack() error { return d.delivery.Ack(false) }

// ConsumeTasks declares this worker's queue, binds it to the given routing
// patterns, sets prefetch=1 and returns a channel of task deliveries.
func (b *Broker) ConsumeTasks(workerName string, patterns []string) (<-chan TaskDelivery, error) {
	q, err := b.con.QueueDeclare("harmony.worker."+workerName, false, true, false, false, nil)
	if err != nil {
		return nil, err
	}
	for _, p := range patterns {
		if err := b.con.QueueBind(q.Name, p, TasksExchange, false, nil); err != nil {
			return nil, err
		}
	}
	if err := b.con.Qos(1, 0, false); err != nil {
		return nil, err
	}
	deliveries, err := b.con.Consume(q.Name, "", false, false, false, false, nil)
	if err != nil {
		return nil, err
	}
	out := make(chan TaskDelivery)
	go func() {
		defer close(out)
		for d := range deliveries {
			var t task.Task
			if err := json.Unmarshal(d.Body, &t); err != nil {
				_ = d.Nack(false, false)
				continue
			}
			out <- TaskDelivery{Task: t, delivery: d}
		}
	}()
	return out, nil
}

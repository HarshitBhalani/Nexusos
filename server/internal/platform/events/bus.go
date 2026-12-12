// Package events defines real-time user event envelopes and the Redis Pub/Sub
// fan-out bus used by SSE streams across API instances.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Event is pushed over Redis Pub/Sub and streamed to connected SSE clients.
type Event struct {
	ID         uuid.UUID  `json:"id"`
	Seq        int64      `json:"seq"`
	TenantID   uuid.UUID  `json:"tenant_id"`
	UserID     uuid.UUID  `json:"user_id"`
	Type       string     `json:"type"`
	Severity   string     `json:"severity"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	EntityType string     `json:"entity_type,omitempty"`
	EntityID   *uuid.UUID `json:"entity_id,omitempty"`
	Link       string     `json:"link,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Bus publishes and subscribes to per-user real-time events.
type Bus interface {
	Publish(ctx context.Context, ev Event) error
	Subscribe(ctx context.Context, tenantID, userID uuid.UUID) (<-chan Event, func())
}

// Channel returns the Redis Pub/Sub channel name for a tenant user.
func Channel(tenantID, userID uuid.UUID) string {
	return fmt.Sprintf("nexusos:events:%s:%s", tenantID.String(), userID.String())
}

// RedisBus fans out events across API processes via Redis Pub/Sub.
type RedisBus struct {
	client *redis.Client
}

// NewRedisBus constructs a Redis Pub/Sub event bus.
func NewRedisBus(client *redis.Client) *RedisBus {
	return &RedisBus{client: client}
}

func (b *RedisBus) Publish(ctx context.Context, ev Event) error {
	if b == nil || b.client == nil {
		return nil
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, Channel(ev.TenantID, ev.UserID), raw).Err()
}

// Subscribe opens a Pub/Sub subscription for (tenantID, userID) and waits until
// Redis confirms the subscription is active before returning, avoiding races in
// callers that publish right after subscribing.
func (b *RedisBus) Subscribe(ctx context.Context, tenantID, userID uuid.UUID) (<-chan Event, func()) {
	ch := make(chan Event, 32)
	if b == nil || b.client == nil {
		close(ch)
		return ch, func() {}
	}
	subCtx, cancel := context.WithCancel(ctx)
	pubsub := b.client.Subscribe(subCtx, Channel(tenantID, userID))
	// Wait briefly for the subscription confirmation so subsequent publishes arrive cleanly.
	_, _ = pubsub.Receive(subCtx)

	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			_ = pubsub.Close()
		})
	}

	go func() {
		defer close(ch)
		defer stop()
		msgCh := pubsub.Channel()
		for {
			select {
			case <-subCtx.Done():
				return
			case msg, ok := <-msgCh:
				if !ok {
					return
				}
				var ev Event
				if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
					continue
				}
				select {
				case ch <- ev:
				case <-subCtx.Done():
					return
				}
			}
		}
	}()

	return ch, stop
}

// Package jobs defines background task types and the enqueue API used by
// services. Services depend on the Enqueuer interface, not on Asynq.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

// Task types (namespaced module:action, doc 04).
const (
	TypeEmailSend              = "email:send"
	TypeMaintenanceAuthCleanup = "maintenance:auth_cleanup"
	TypeMaintenanceAuditParts  = "maintenance:audit_partitions"
	// TypeOrdersReservationExpiry releases lapsed stock reservations (R1).
	TypeOrdersReservationExpiry = "orders:reservation_expiry"
	// TypeQuotationsExpiry marks sent/approved quotations past valid_until as expired.
	TypeQuotationsExpiry = "quotations:expiry"
	// TypeFinanceFYClose executes financial year closing and computes carry-forward summary.
	TypeFinanceFYClose = "finance:fy_close"
	// TypeOutboxDispatch delivers pending outbox_events as notifications and SSE events.
	TypeOutboxDispatch = "events:outbox_dispatch"
)

// Queues (doc 02 §6).
const (
	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueBulk     = "bulk"
)

// Email is the payload of TypeEmailSend.
type Email struct {
	To       string            `json:"to"`
	Template string            `json:"template"`
	Data     map[string]string `json:"data"`
}

type Enqueuer interface {
	EnqueueEmail(ctx context.Context, e Email) error
}

// AsynqEnqueuer enqueues tasks on Redis via Asynq.
type AsynqEnqueuer struct{ Client *asynq.Client }

// EnqueueEmail queues an email on the critical queue. Payloads can contain
// one-time codes, so completed tasks are not retained (Retention 0) and the
// task expires before the code would.
func (e AsynqEnqueuer) EnqueueEmail(ctx context.Context, m Email) error {
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = e.Client.EnqueueContext(ctx, asynq.NewTask(TypeEmailSend, payload),
		asynq.Queue(QueueCritical),
		asynq.MaxRetry(5),
		asynq.Timeout(30*time.Second),
		asynq.Deadline(time.Now().Add(10*time.Minute)),
	)
	if err != nil {
		return fmt.Errorf("enqueue email: %w", err)
	}
	return nil
}

// RedisOpt converts a redis:// URL for Asynq.
func RedisOpt(url string) (asynq.RedisConnOpt, error) {
	return asynq.ParseRedisURI(url)
}

// EnqueueBulk queues a tenant data job (imports, exports) on the bulk queue.
// taskID makes enqueueing idempotent: a task already queued or running with
// the same ID is not queued again.
func (e AsynqEnqueuer) EnqueueBulk(ctx context.Context, taskType string, payload any, taskID string) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = e.Client.EnqueueContext(ctx, asynq.NewTask(taskType, b),
		asynq.Queue(QueueBulk),
		asynq.TaskID(taskID),
		asynq.MaxRetry(3),
		asynq.Timeout(30*time.Minute),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("enqueue %s: %w", taskType, err)
	}
	return nil
}

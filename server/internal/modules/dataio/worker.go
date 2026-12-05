package dataio

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"
)

// Register adds the import/export task handlers to a worker mux. A task
// that fails on its last retry marks its job failed (Abandon), so no job is
// left "validating", "committing" or "running".
func (s *Service) Register(mux *asynq.ServeMux, log *slog.Logger) {
	for _, tt := range []string{TaskImportValidate, TaskImportCommit, TaskExportRun} {
		mux.HandleFunc(tt, func(ctx context.Context, t *asynq.Task) error {
			var task Task
			if err := json.Unmarshal(t.Payload(), &task); err != nil {
				return fmt.Errorf("decode payload: %w: %w", err, asynq.SkipRetry)
			}
			err := s.Run(ctx, t.Type(), task)
			if err == nil {
				return nil
			}
			retried, _ := asynq.GetRetryCount(ctx)
			maxRetry, _ := asynq.GetMaxRetry(ctx)
			if retried >= maxRetry {
				if aerr := s.Abandon(context.WithoutCancel(ctx), t.Type(), task); aerr != nil {
					log.ErrorContext(ctx, "abandon job", "job_id", task.JobID, "error", aerr)
				}
			}
			return err
		})
	}
}

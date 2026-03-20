package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/publisher"
	"autocontentuploadai/internal/store"

	"github.com/google/uuid"
)

type Scheduler struct {
	store         store.Store
	publisher     *publisher.Router
	pollInterval  time.Duration
	batchSize     int
	maxAttempts   int
	logger        *slog.Logger
	now           func() time.Time
	backoffPolicy func(int) time.Duration
}

func New(st store.Store, router *publisher.Router, pollInterval time.Duration, batchSize, maxAttempts int, logger *slog.Logger) *Scheduler {
	return &Scheduler{
		store:        st,
		publisher:    router,
		pollInterval: pollInterval,
		batchSize:    batchSize,
		maxAttempts:  maxAttempts,
		logger:       logger,
		now:          time.Now,
		backoffPolicy: func(attempt int) time.Duration {
			return time.Duration(attempt) * 5 * time.Minute
		},
	}
}

func (s *Scheduler) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		if err := s.RunOnce(ctx); err != nil {
			s.logger.Error("scheduler iteration failed", "error", err)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Scheduler) RunOnce(ctx context.Context) error {
	lockToken := uuid.NewString()
	bundles, err := s.store.AcquireDueJobs(ctx, s.now(), s.batchSize, lockToken)
	if err != nil {
		return err
	}
	for _, bundle := range bundles {
		if err := s.processBundle(ctx, bundle); err != nil {
			s.logger.Error("failed to process job", "job_id", bundle.Job.ID, "error", err)
		}
	}
	return nil
}

func (s *Scheduler) processBundle(ctx context.Context, bundle domain.JobBundle) error {
	req := domain.PublishRequest{
		Workspace: bundle.Workspace,
		Post:      bundle.Post,
		Channel:   bundle.Channel,
		Job:       bundle.Job,
	}

	result, err := s.publisher.Publish(ctx, req)
	if err != nil {
		attempts := bundle.Job.Attempts + 1
		terminal := attempts >= s.maxAttempts
		nextAttemptAt := s.now().Add(s.backoffPolicy(attempts))
		if markErr := s.store.MarkJobFailure(ctx, bundle.Job.ID, attempts, nextAttemptAt, err.Error(), terminal); markErr != nil {
			return fmt.Errorf("publish error: %v; mark failure error: %w", err, markErr)
		}
		return err
	}

	return s.store.MarkJobSuccess(ctx, bundle.Job.ID, map[string]any{
		"remote_id": result.RemoteID,
		"status":    result.Status,
		"metadata":  result.Metadata,
	})
}

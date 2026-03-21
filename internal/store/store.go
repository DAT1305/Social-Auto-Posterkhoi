package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"autocontentuploadai/internal/domain"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type Store interface {
	Ping(context.Context) error
	EnsureWorkspace(context.Context, string, string) (domain.Workspace, error)
	GetWorkspaceByName(context.Context, string) (domain.Workspace, error)
	GetChatMemory(context.Context, string, string) (domain.ChatMemory, error)
	UpsertChatMemory(context.Context, domain.ChatMemory) (domain.ChatMemory, error)
	DeleteChatMemory(context.Context, string, string) error
	UpsertChannel(context.Context, domain.Channel) (domain.Channel, error)
	ListChannels(context.Context, string) ([]domain.Channel, error)
	ListActiveChannels(context.Context, string) ([]domain.Channel, error)
	GetChannel(context.Context, string) (domain.Channel, error)
	CreateRecurringRule(context.Context, domain.RecurringRule, []string) (domain.RecurringRule, error)
	ListRecurringRules(context.Context, string) ([]domain.RecurringRule, error)
	AcquireDueRecurringRules(context.Context, time.Time, int, string) ([]domain.RecurringRule, error)
	MaterializeRecurringRule(context.Context, domain.RecurringRule, time.Time, domain.ScheduledPost) (domain.ScheduledPost, []domain.PublishJob, error)
	ReleaseRecurringRule(context.Context, string, string, string) error
	CreateScheduledPost(context.Context, domain.ScheduledPost, []string) (domain.ScheduledPost, []domain.PublishJob, error)
	ListScheduledPosts(context.Context, string, int) ([]domain.ScheduledPost, error)
	ListRecentPublishedPosts(context.Context, string, int) ([]domain.ScheduledPost, error)
	ListPendingJobs(context.Context, string, int) ([]domain.PublishJob, error)
	UpsertSourceRule(context.Context, domain.SourceRule) (domain.SourceRule, error)
	ListSourceRules(context.Context, string) ([]domain.SourceRule, error)
	ListEnabledSourceRulesByChat(context.Context, string, string) ([]domain.SourceRule, error)
	UpsertFacebookSourceRule(context.Context, domain.FacebookSourceRule) (domain.FacebookSourceRule, error)
	ListFacebookSourceRules(context.Context, string) ([]domain.FacebookSourceRule, error)
	AcquireDueFacebookSourceRules(context.Context, time.Time, int, string) ([]domain.FacebookSourceRule, error)
	AdvanceFacebookSourceRule(context.Context, string, string, time.Time, string, string) error
	ReleaseFacebookSourceRule(context.Context, string, string, string, time.Time) error
	CreateSourceEvent(context.Context, domain.SourceEvent) (domain.SourceEvent, bool, error)
	MarkSourceEventProcessed(context.Context, string, string) error
	MarkSourceEventFailed(context.Context, string, string) error
	AcquireDueJobs(context.Context, time.Time, int, string) ([]domain.JobBundle, error)
	MarkJobSuccess(context.Context, string, map[string]any) error
	MarkJobFailure(context.Context, string, int, time.Time, string, bool) error
	GetJob(context.Context, string) (domain.PublishJob, error)
	RetryJob(context.Context, string, time.Time) error
	CancelPost(context.Context, string) error
	CreateAgentRun(context.Context, domain.AgentRun) (domain.AgentRun, error)
	CompleteAgentRun(context.Context, string, string, string, map[string]any, time.Time) error
}

type PostgresStore struct {
	db *sql.DB
}

func NewPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := db.PingContext(ctx); err != nil {
		return nil, err
	}

	return &PostgresStore{db: db}, nil
}

func (s *PostgresStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *PostgresStore) EnsureWorkspace(ctx context.Context, name, timezone string) (domain.Workspace, error) {
	query := `
		INSERT INTO workspaces (id, name, timezone)
		VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE
		SET timezone = EXCLUDED.timezone, updated_at = NOW()
		RETURNING id, name, timezone, auto_schedule_enabled, created_at, updated_at`

	row := s.db.QueryRowContext(ctx, query, uuid.NewString(), name, timezone)
	return scanWorkspace(row)
}

func (s *PostgresStore) GetWorkspaceByName(ctx context.Context, name string) (domain.Workspace, error) {
	query := `SELECT id, name, timezone, auto_schedule_enabled, created_at, updated_at FROM workspaces WHERE name = $1`
	row := s.db.QueryRowContext(ctx, query, name)
	return scanWorkspace(row)
}

func (s *PostgresStore) GetChatMemory(ctx context.Context, workspaceID, chatID string) (domain.ChatMemory, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, chat_id, last_telegram_ref, notes, facts, preferences, created_at, updated_at
		FROM chat_memories
		WHERE workspace_id = $1 AND chat_id = $2
	`, workspaceID, chatID)
	memory, err := scanChatMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ChatMemory{}, ErrNotFound
	}
	return memory, err
}

func (s *PostgresStore) UpsertChatMemory(ctx context.Context, memory domain.ChatMemory) (domain.ChatMemory, error) {
	if memory.ID == "" {
		memory.ID = uuid.NewString()
	}
	factsJSON, err := toJSON(memory.Facts)
	if err != nil {
		return domain.ChatMemory{}, err
	}
	prefsJSON, err := toJSON(memory.Preferences)
	if err != nil {
		return domain.ChatMemory{}, err
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO chat_memories (id, workspace_id, chat_id, last_telegram_ref, notes, facts, preferences)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (workspace_id, chat_id) DO UPDATE
		SET last_telegram_ref = EXCLUDED.last_telegram_ref,
		    notes = EXCLUDED.notes,
		    facts = EXCLUDED.facts,
		    preferences = EXCLUDED.preferences,
		    updated_at = NOW()
		RETURNING id, workspace_id, chat_id, last_telegram_ref, notes, facts, preferences, created_at, updated_at
	`, memory.ID, memory.WorkspaceID, memory.ChatID, memory.LastTelegramRef, memory.Notes, factsJSON, prefsJSON)
	return scanChatMemory(row)
}

func (s *PostgresStore) DeleteChatMemory(ctx context.Context, workspaceID, chatID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_memories WHERE workspace_id = $1 AND chat_id = $2`, workspaceID, chatID)
	return err
}

func (s *PostgresStore) UpsertChannel(ctx context.Context, channel domain.Channel) (domain.Channel, error) {
	if channel.ID == "" {
		channel.ID = uuid.NewString()
	}
	if channel.Status == "" {
		channel.Status = "active"
	}
	configJSON, err := toJSON(channel.Config)
	if err != nil {
		return domain.Channel{}, err
	}

	query := `
		INSERT INTO channels (id, workspace_id, kind, name, external_id, status, config)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (workspace_id, kind, external_id) DO UPDATE
		SET name = EXCLUDED.name, status = EXCLUDED.status, config = EXCLUDED.config, updated_at = NOW()
		RETURNING id, workspace_id, kind, name, external_id, status, config, created_at, updated_at`

	row := s.db.QueryRowContext(ctx, query,
		channel.ID, channel.WorkspaceID, channel.Kind, channel.Name, channel.ExternalID, channel.Status, configJSON,
	)
	return scanChannel(row)
}

func (s *PostgresStore) ListChannels(ctx context.Context, workspaceID string) ([]domain.Channel, error) {
	query := `SELECT id, workspace_id, kind, name, external_id, status, config, created_at, updated_at FROM channels WHERE workspace_id = $1 ORDER BY created_at DESC`
	return s.listChannels(ctx, query, workspaceID)
}

func (s *PostgresStore) ListActiveChannels(ctx context.Context, workspaceID string) ([]domain.Channel, error) {
	query := `SELECT id, workspace_id, kind, name, external_id, status, config, created_at, updated_at FROM channels WHERE workspace_id = $1 AND status = 'active' ORDER BY created_at DESC`
	return s.listChannels(ctx, query, workspaceID)
}

func (s *PostgresStore) listChannels(ctx context.Context, query string, args ...any) ([]domain.Channel, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var channels []domain.Channel
	for rows.Next() {
		channel, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

func (s *PostgresStore) GetChannel(ctx context.Context, channelID string) (domain.Channel, error) {
	query := `SELECT id, workspace_id, kind, name, external_id, status, config, created_at, updated_at FROM channels WHERE id = $1`
	row := s.db.QueryRowContext(ctx, query, channelID)
	return scanChannel(row)
}

func (s *PostgresStore) CreateRecurringRule(ctx context.Context, rule domain.RecurringRule, targetChannelIDs []string) (domain.RecurringRule, error) {
	if rule.ID == "" {
		rule.ID = uuid.NewString()
	}
	if rule.Status == "" {
		rule.Status = domain.RecurringRuleStatusActive
	}
	imageJSON, err := toJSON(rule.ImageURLs)
	if err != nil {
		return domain.RecurringRule{}, err
	}
	metaJSON, err := toJSON(rule.Metadata)
	if err != nil {
		return domain.RecurringRule{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.RecurringRule{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		INSERT INTO recurring_rules (id, workspace_id, name, cron_expr, timezone, status, title, body, image_urls, metadata, next_run_at, last_run_at, last_error, lock_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, '')
		RETURNING id, workspace_id, name, cron_expr, timezone, status, title, body, image_urls, metadata, next_run_at, last_run_at, last_error, locked_at, lock_token, created_at, updated_at
	`, rule.ID, rule.WorkspaceID, rule.Name, rule.CronExpr, rule.Timezone, rule.Status, rule.Title, rule.Body, imageJSON, metaJSON, rule.NextRunAt, rule.LastRunAt, rule.LastError)
	created, err := scanRecurringRule(row)
	if err != nil {
		return domain.RecurringRule{}, err
	}

	for _, channelID := range targetChannelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recurring_rule_targets (rule_id, channel_id) VALUES ($1, $2)`, created.ID, channelID); err != nil {
			return domain.RecurringRule{}, err
		}
		created.TargetChannelIDs = append(created.TargetChannelIDs, channelID)
	}

	if err := tx.Commit(); err != nil {
		return domain.RecurringRule{}, err
	}
	return created, nil
}

func (s *PostgresStore) ListRecurringRules(ctx context.Context, workspaceID string) ([]domain.RecurringRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, name, cron_expr, timezone, status, title, body, image_urls, metadata, next_run_at, last_run_at, last_error, locked_at, lock_token, created_at, updated_at
		FROM recurring_rules
		WHERE workspace_id = $1
		ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []domain.RecurringRule
	for rows.Next() {
		rule, err := scanRecurringRule(rows)
		if err != nil {
			return nil, err
		}
		targets, err := s.listRecurringRuleTargets(ctx, rule.ID)
		if err != nil {
			return nil, err
		}
		rule.TargetChannelIDs = targets
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *PostgresStore) AcquireDueRecurringRules(ctx context.Context, now time.Time, batchSize int, lockToken string) ([]domain.RecurringRule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id
		FROM recurring_rules
		WHERE status = 'active'
		  AND next_run_at <= $1
		  AND (locked_at IS NULL OR locked_at < $2)
		ORDER BY next_run_at ASC
		LIMIT $3
		FOR UPDATE SKIP LOCKED
	`, now, now.Add(-5*time.Minute), batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}

	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `
			UPDATE recurring_rules
			SET locked_at = $2, lock_token = $3, updated_at = NOW()
			WHERE id = $1
		`, id, now, lockToken); err != nil {
			return nil, err
		}
	}

	bundleRows, err := tx.QueryContext(ctx, `
		SELECT id, workspace_id, name, cron_expr, timezone, status, title, body, image_urls, metadata, next_run_at, last_run_at, last_error, locked_at, lock_token, created_at, updated_at
		FROM recurring_rules
		WHERE lock_token = $1
		ORDER BY next_run_at ASC
	`, lockToken)
	if err != nil {
		return nil, err
	}

	var rules []domain.RecurringRule
	for bundleRows.Next() {
		rule, err := scanRecurringRule(bundleRows)
		if err != nil {
			_ = bundleRows.Close()
			return nil, err
		}
		rules = append(rules, rule)
	}
	if err := bundleRows.Err(); err != nil {
		_ = bundleRows.Close()
		return nil, err
	}
	if err := bundleRows.Close(); err != nil {
		return nil, err
	}

	for idx := range rules {
		targets, err := s.listRecurringRuleTargetsTx(ctx, tx, rules[idx].ID)
		if err != nil {
			return nil, err
		}
		rules[idx].TargetChannelIDs = targets
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return rules, nil
}

func (s *PostgresStore) MaterializeRecurringRule(ctx context.Context, rule domain.RecurringRule, nextRunAt time.Time, post domain.ScheduledPost) (domain.ScheduledPost, []domain.PublishJob, error) {
	if post.ID == "" {
		post.ID = uuid.NewString()
	}
	if post.Status == "" {
		post.Status = domain.PostStatusScheduled
	}
	imageJSON, err := toJSON(post.ImageURLs)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	metaJSON, err := toJSON(post.Metadata)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		INSERT INTO scheduled_posts (id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at, created_at, updated_at, canceled_at
	`, post.ID, post.WorkspaceID, post.Source, post.Status, post.Title, post.Body, imageJSON, metaJSON, post.ScheduledAt)
	createdPost, err := scanScheduledPost(row)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	jobs := make([]domain.PublishJob, 0, len(rule.TargetChannelIDs))
	for _, channelID := range rule.TargetChannelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO post_targets (post_id, channel_id) VALUES ($1, $2)`, createdPost.ID, channelID); err != nil {
			return domain.ScheduledPost{}, nil, err
		}
		job := domain.PublishJob{
			ID:            uuid.NewString(),
			PostID:        createdPost.ID,
			ChannelID:     channelID,
			Status:        domain.JobStatusPending,
			Attempts:      0,
			NextAttemptAt: createdPost.ScheduledAt,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO publish_jobs (id, post_id, channel_id, status, attempts, next_attempt_at)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, job.ID, job.PostID, job.ChannelID, job.Status, job.Attempts, job.NextAttemptAt); err != nil {
			return domain.ScheduledPost{}, nil, err
		}
		jobs = append(jobs, job)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE recurring_rules
		SET last_run_at = $2, next_run_at = $3, last_error = '', locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE id = $1
	`, rule.ID, createdPost.ScheduledAt, nextRunAt); err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	if err := tx.Commit(); err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	return createdPost, jobs, nil
}

func (s *PostgresStore) ReleaseRecurringRule(ctx context.Context, ruleID, lockToken, lastError string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE recurring_rules
		SET last_error = $3, locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE id = $1 AND lock_token = $2
	`, ruleID, lockToken, lastError)
	return err
}

func (s *PostgresStore) CreateScheduledPost(ctx context.Context, post domain.ScheduledPost, targetChannelIDs []string) (domain.ScheduledPost, []domain.PublishJob, error) {
	if post.ID == "" {
		post.ID = uuid.NewString()
	}
	if post.Source == "" {
		post.Source = domain.PostSourceAgent
	}
	if post.Status == "" {
		post.Status = domain.PostStatusScheduled
	}

	imageJSON, err := toJSON(post.ImageURLs)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	metaJSON, err := toJSON(post.Metadata)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	postQuery := `
		INSERT INTO scheduled_posts (id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at, created_at, updated_at, canceled_at`

	row := tx.QueryRowContext(ctx, postQuery,
		post.ID, post.WorkspaceID, post.Source, post.Status, post.Title, post.Body, imageJSON, metaJSON, post.ScheduledAt,
	)
	createdPost, err := scanScheduledPost(row)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	jobs := make([]domain.PublishJob, 0, len(targetChannelIDs))
	for _, channelID := range targetChannelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO post_targets (post_id, channel_id) VALUES ($1, $2)`, createdPost.ID, channelID); err != nil {
			return domain.ScheduledPost{}, nil, err
		}

		job := domain.PublishJob{
			ID:            uuid.NewString(),
			PostID:        createdPost.ID,
			ChannelID:     channelID,
			Status:        domain.JobStatusPending,
			Attempts:      0,
			NextAttemptAt: createdPost.ScheduledAt,
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO publish_jobs (id, post_id, channel_id, status, attempts, next_attempt_at)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, job.ID, job.PostID, job.ChannelID, job.Status, job.Attempts, job.NextAttemptAt); err != nil {
			return domain.ScheduledPost{}, nil, err
		}
		jobs = append(jobs, job)
	}

	if err := tx.Commit(); err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	return createdPost, jobs, nil
}

func (s *PostgresStore) ListScheduledPosts(ctx context.Context, workspaceID string, limit int) ([]domain.ScheduledPost, error) {
	query := `
		SELECT id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at, created_at, updated_at, canceled_at
		FROM scheduled_posts
		WHERE workspace_id = $1
		ORDER BY scheduled_at ASC
		LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []domain.ScheduledPost
	for rows.Next() {
		post, err := scanScheduledPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}
	return posts, rows.Err()
}

func (s *PostgresStore) ListRecentPublishedPosts(ctx context.Context, workspaceID string, limit int) ([]domain.ScheduledPost, error) {
	query := `
		SELECT id, workspace_id, source, status, title, body, image_urls, metadata, scheduled_at, created_at, updated_at, canceled_at
		FROM scheduled_posts
		WHERE workspace_id = $1 AND status = 'published'
		ORDER BY updated_at DESC, scheduled_at DESC
		LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []domain.ScheduledPost
	for rows.Next() {
		post, err := scanScheduledPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}
	return posts, rows.Err()
}

func (s *PostgresStore) ListPendingJobs(ctx context.Context, workspaceID string, limit int) ([]domain.PublishJob, error) {
	query := `
		SELECT j.id, j.post_id, j.channel_id, j.status, j.attempts, j.next_attempt_at, j.last_error, j.provider_response, j.locked_at, j.lock_token, j.created_at, j.updated_at, j.completed_at
		FROM publish_jobs j
		INNER JOIN scheduled_posts p ON p.id = j.post_id
		WHERE p.workspace_id = $1 AND j.status IN ('pending', 'publishing')
		ORDER BY j.next_attempt_at ASC
		LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []domain.PublishJob
	for rows.Next() {
		job, err := scanPublishJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (s *PostgresStore) UpsertSourceRule(ctx context.Context, rule domain.SourceRule) (domain.SourceRule, error) {
	if rule.ID == "" {
		rule.ID = uuid.NewString()
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO telegram_source_rules (id, workspace_id, source_chat_id, source_chat_name, source_chat_type, target_channel_id, rewrite_prompt, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (workspace_id, source_chat_id, target_channel_id) DO UPDATE
		SET source_chat_name = EXCLUDED.source_chat_name,
		    source_chat_type = EXCLUDED.source_chat_type,
		    rewrite_prompt = EXCLUDED.rewrite_prompt,
		    enabled = EXCLUDED.enabled,
		    updated_at = NOW()
		RETURNING id, workspace_id, source_chat_id, source_chat_name, source_chat_type, target_channel_id, rewrite_prompt, enabled, created_at, updated_at
	`, rule.ID, rule.WorkspaceID, rule.SourceChatID, rule.SourceChatName, rule.SourceChatType, rule.TargetChannelID, rule.RewritePrompt, rule.Enabled)
	return scanSourceRule(row)
}

func (s *PostgresStore) ListSourceRules(ctx context.Context, workspaceID string) ([]domain.SourceRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, source_chat_id, source_chat_name, source_chat_type, target_channel_id, rewrite_prompt, enabled, created_at, updated_at
		FROM telegram_source_rules
		WHERE workspace_id = $1
		ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []domain.SourceRule
	for rows.Next() {
		rule, err := scanSourceRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *PostgresStore) ListEnabledSourceRulesByChat(ctx context.Context, workspaceID, sourceChatID string) ([]domain.SourceRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, source_chat_id, source_chat_name, source_chat_type, target_channel_id, rewrite_prompt, enabled, created_at, updated_at
		FROM telegram_source_rules
		WHERE workspace_id = $1 AND source_chat_id = $2 AND enabled = TRUE
		ORDER BY created_at ASC
	`, workspaceID, sourceChatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []domain.SourceRule
	for rows.Next() {
		rule, err := scanSourceRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *PostgresStore) UpsertFacebookSourceRule(ctx context.Context, rule domain.FacebookSourceRule) (domain.FacebookSourceRule, error) {
	if rule.ID == "" {
		rule.ID = uuid.NewString()
	}
	if rule.PollIntervalSeconds <= 0 {
		rule.PollIntervalSeconds = 180
	}
	if rule.NextPollAt.IsZero() {
		rule.NextPollAt = time.Now().UTC()
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO facebook_source_rules (
			id, workspace_id, source_page_ref, source_page_name, target_channel_id, rewrite_prompt,
			poll_interval_seconds, enabled, next_poll_at, last_seen_post_id, last_error, lock_token
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, '')
		ON CONFLICT (workspace_id, source_page_ref, target_channel_id) DO UPDATE
		SET source_page_name = EXCLUDED.source_page_name,
		    rewrite_prompt = EXCLUDED.rewrite_prompt,
		    poll_interval_seconds = EXCLUDED.poll_interval_seconds,
		    enabled = EXCLUDED.enabled,
		    updated_at = NOW()
		RETURNING id, workspace_id, source_page_ref, source_page_name, target_channel_id, rewrite_prompt,
		          poll_interval_seconds, enabled, next_poll_at, last_seen_post_id, last_error,
		          locked_at, lock_token, created_at, updated_at
	`, rule.ID, rule.WorkspaceID, rule.SourcePageRef, rule.SourcePageName, rule.TargetChannelID, rule.RewritePrompt, rule.PollIntervalSeconds, rule.Enabled, rule.NextPollAt, rule.LastSeenPostID, rule.LastError)
	return scanFacebookSourceRule(row)
}

func (s *PostgresStore) ListFacebookSourceRules(ctx context.Context, workspaceID string) ([]domain.FacebookSourceRule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, source_page_ref, source_page_name, target_channel_id, rewrite_prompt,
		       poll_interval_seconds, enabled, next_poll_at, last_seen_post_id, last_error,
		       locked_at, lock_token, created_at, updated_at
		FROM facebook_source_rules
		WHERE workspace_id = $1
		ORDER BY created_at DESC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []domain.FacebookSourceRule
	for rows.Next() {
		rule, err := scanFacebookSourceRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *PostgresStore) AcquireDueFacebookSourceRules(ctx context.Context, now time.Time, batchSize int, lockToken string) ([]domain.FacebookSourceRule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id
		FROM facebook_source_rules
		WHERE enabled = TRUE
		  AND next_poll_at <= $1
		  AND (locked_at IS NULL OR locked_at < $2)
		ORDER BY next_poll_at ASC
		LIMIT $3
		FOR UPDATE SKIP LOCKED
	`, now, now.Add(-5*time.Minute), batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}

	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `
			UPDATE facebook_source_rules
			SET locked_at = $2, lock_token = $3, updated_at = NOW()
			WHERE id = $1
		`, id, now, lockToken); err != nil {
			return nil, err
		}
	}

	bundleRows, err := tx.QueryContext(ctx, `
		SELECT id, workspace_id, source_page_ref, source_page_name, target_channel_id, rewrite_prompt,
		       poll_interval_seconds, enabled, next_poll_at, last_seen_post_id, last_error,
		       locked_at, lock_token, created_at, updated_at
		FROM facebook_source_rules
		WHERE lock_token = $1
		ORDER BY next_poll_at ASC
	`, lockToken)
	if err != nil {
		return nil, err
	}
	defer bundleRows.Close()

	var rules []domain.FacebookSourceRule
	for bundleRows.Next() {
		rule, err := scanFacebookSourceRule(bundleRows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	if err := bundleRows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return rules, nil
}

func (s *PostgresStore) AdvanceFacebookSourceRule(ctx context.Context, ruleID, lockToken string, nextPollAt time.Time, lastSeenPostID, lastError string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE facebook_source_rules
		SET next_poll_at = $3,
		    last_seen_post_id = COALESCE(NULLIF($4, ''), last_seen_post_id),
		    last_error = $5,
		    locked_at = NULL,
		    lock_token = '',
		    updated_at = NOW()
		WHERE id = $1 AND lock_token = $2
	`, ruleID, lockToken, nextPollAt, strings.TrimSpace(lastSeenPostID), strings.TrimSpace(lastError))
	return err
}

func (s *PostgresStore) ReleaseFacebookSourceRule(ctx context.Context, ruleID, lockToken, lastError string, nextPollAt time.Time) error {
	if nextPollAt.IsZero() {
		nextPollAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE facebook_source_rules
		SET next_poll_at = $3,
		    last_error = $4,
		    locked_at = NULL,
		    lock_token = '',
		    updated_at = NOW()
		WHERE id = $1 AND lock_token = $2
	`, ruleID, lockToken, nextPollAt, strings.TrimSpace(lastError))
	return err
}

func (s *PostgresStore) CreateSourceEvent(ctx context.Context, event domain.SourceEvent) (domain.SourceEvent, bool, error) {
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	if event.Status == "" {
		event.Status = "seen"
	}
	imageJSON, err := toJSON(event.ImageRefs)
	if err != nil {
		return domain.SourceEvent{}, false, err
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO telegram_source_events (id, rule_id, source_chat_id, source_message_id, source_text, image_refs, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (rule_id, source_message_id) DO NOTHING
		RETURNING id, rule_id, source_chat_id, source_message_id, source_text, image_refs, status, scheduled_post_id, last_error, created_at, updated_at
	`, event.ID, event.RuleID, event.SourceChatID, event.SourceMessageID, event.SourceText, imageJSON, event.Status)

	created, err := scanSourceEvent(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SourceEvent{}, false, nil
		}
		return domain.SourceEvent{}, false, err
	}
	return created, true, nil
}

func (s *PostgresStore) MarkSourceEventProcessed(ctx context.Context, eventID, postID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE telegram_source_events
		SET status = 'scheduled', scheduled_post_id = $2, last_error = '', updated_at = NOW()
		WHERE id = $1
	`, eventID, postID)
	return err
}

func (s *PostgresStore) MarkSourceEventFailed(ctx context.Context, eventID, lastError string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE telegram_source_events
		SET status = 'failed', last_error = $2, updated_at = NOW()
		WHERE id = $1
	`, eventID, lastError)
	return err
}

func (s *PostgresStore) AcquireDueJobs(ctx context.Context, now time.Time, batchSize int, lockToken string) ([]domain.JobBundle, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	selectQuery := `
		SELECT id
		FROM publish_jobs
		WHERE status IN ('pending', 'publishing')
		  AND next_attempt_at <= $1
		  AND (locked_at IS NULL OR locked_at < $2)
		ORDER BY next_attempt_at ASC
		LIMIT $3
		FOR UPDATE SKIP LOCKED`

	rows, err := tx.QueryContext(ctx, selectQuery, now, now.Add(-5*time.Minute), batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		jobIDs = append(jobIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(jobIDs) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}

	for _, jobID := range jobIDs {
		if _, err := tx.ExecContext(ctx, `
			UPDATE publish_jobs
			SET status = $2, locked_at = $3, lock_token = $4, updated_at = NOW()
			WHERE id = $1
		`, jobID, domain.JobStatusPublishing, now, lockToken); err != nil {
			return nil, err
		}
	}

	query := `
		SELECT
			w.id, w.name, w.timezone, w.auto_schedule_enabled, w.created_at, w.updated_at,
			p.id, p.workspace_id, p.source, p.status, p.title, p.body, p.image_urls, p.metadata, p.scheduled_at, p.created_at, p.updated_at, p.canceled_at,
			c.id, c.workspace_id, c.kind, c.name, c.external_id, c.status, c.config, c.created_at, c.updated_at,
			j.id, j.post_id, j.channel_id, j.status, j.attempts, j.next_attempt_at, j.last_error, j.provider_response, j.locked_at, j.lock_token, j.created_at, j.updated_at, j.completed_at
		FROM publish_jobs j
		INNER JOIN scheduled_posts p ON p.id = j.post_id
		INNER JOIN channels c ON c.id = j.channel_id
		INNER JOIN workspaces w ON w.id = p.workspace_id
		WHERE j.lock_token = $1
		ORDER BY j.next_attempt_at ASC`

	bundlesRows, err := tx.QueryContext(ctx, query, lockToken)
	if err != nil {
		return nil, err
	}
	defer bundlesRows.Close()

	var bundles []domain.JobBundle
	for bundlesRows.Next() {
		bundle, err := scanJobBundle(bundlesRows)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, bundle)
	}
	if err := bundlesRows.Err(); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return bundles, nil
}

func (s *PostgresStore) MarkJobSuccess(ctx context.Context, jobID string, providerResponse map[string]any) error {
	responseJSON, err := toJSON(providerResponse)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE publish_jobs
		SET status = $2, provider_response = $3, completed_at = NOW(), locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE id = $1
	`, jobID, domain.JobStatusPublished, responseJSON); err != nil {
		return err
	}

	if err := s.refreshPostStatusTx(ctx, tx, jobID); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *PostgresStore) MarkJobFailure(ctx context.Context, jobID string, attempts int, nextAttemptAt time.Time, lastError string, terminal bool) error {
	status := domain.JobStatusPending
	if terminal {
		status = domain.JobStatusFailed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE publish_jobs
		SET status = $2, attempts = $3, next_attempt_at = $4, last_error = $5, locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE id = $1
	`, jobID, status, attempts, nextAttemptAt, lastError); err != nil {
		return err
	}

	if err := s.refreshPostStatusTx(ctx, tx, jobID); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *PostgresStore) GetJob(ctx context.Context, jobID string) (domain.PublishJob, error) {
	query := `SELECT id, post_id, channel_id, status, attempts, next_attempt_at, last_error, provider_response, locked_at, lock_token, created_at, updated_at, completed_at FROM publish_jobs WHERE id = $1`
	row := s.db.QueryRowContext(ctx, query, jobID)
	return scanPublishJob(row)
}

func (s *PostgresStore) RetryJob(ctx context.Context, jobID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE publish_jobs
		SET status = $2, next_attempt_at = $3, last_error = '', locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE id = $1
	`, jobID, domain.JobStatusPending, at)
	return err
}

func (s *PostgresStore) CancelPost(ctx context.Context, postID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE scheduled_posts
		SET status = $2, canceled_at = NOW(), updated_at = NOW()
		WHERE id = $1
	`, postID, domain.PostStatusCanceled); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE publish_jobs
		SET status = $2, locked_at = NULL, lock_token = '', updated_at = NOW()
		WHERE post_id = $1 AND status IN ('pending', 'publishing')
	`, postID, domain.JobStatusFailed); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *PostgresStore) CreateAgentRun(ctx context.Context, run domain.AgentRun) (domain.AgentRun, error) {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}

	metaJSON, err := toJSON(run.ResponseMetadata)
	if err != nil {
		return domain.AgentRun{}, err
	}

	query := `
		INSERT INTO agent_runs (id, workspace_id, brief, model, status, response_content, response_metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, workspace_id, brief, model, status, response_content, response_metadata, created_at, completed_at`
	row := s.db.QueryRowContext(ctx, query,
		run.ID, run.WorkspaceID, run.Brief, run.Model, run.Status, run.ResponseContent, metaJSON,
	)
	return scanAgentRun(row)
}

func (s *PostgresStore) CompleteAgentRun(ctx context.Context, runID, status, content string, metadata map[string]any, completedAt time.Time) error {
	metaJSON, err := toJSON(metadata)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE agent_runs
		SET status = $2, response_content = $3, response_metadata = $4, completed_at = $5
		WHERE id = $1
	`, runID, status, content, metaJSON, completedAt)
	return err
}

func (s *PostgresStore) refreshPostStatusTx(ctx context.Context, tx *sql.Tx, jobID string) error {
	var postID string
	if err := tx.QueryRowContext(ctx, `SELECT post_id FROM publish_jobs WHERE id = $1`, jobID).Scan(&postID); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `SELECT status FROM publish_jobs WHERE post_id = $1`, postID)
	if err != nil {
		return err
	}
	defer rows.Close()

	hasFailed := false
	allPublished := true
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			return err
		}
		if status != domain.JobStatusPublished {
			allPublished = false
		}
		if status == domain.JobStatusFailed {
			hasFailed = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	nextStatus := domain.PostStatusScheduled
	switch {
	case allPublished:
		nextStatus = domain.PostStatusPublished
	case hasFailed:
		nextStatus = domain.PostStatusFailed
	}

	_, err = tx.ExecContext(ctx, `UPDATE scheduled_posts SET status = $2, updated_at = NOW() WHERE id = $1`, postID, nextStatus)
	return err
}

func (s *PostgresStore) listRecurringRuleTargets(ctx context.Context, ruleID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT channel_id FROM recurring_rule_targets WHERE rule_id = $1 ORDER BY channel_id`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecurringRuleTargets(rows)
}

func (s *PostgresStore) listRecurringRuleTargetsTx(ctx context.Context, tx *sql.Tx, ruleID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT channel_id FROM recurring_rule_targets WHERE rule_id = $1 ORDER BY channel_id`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecurringRuleTargets(rows)
}

func scanRecurringRuleTargets(rows *sql.Rows) ([]string, error) {
	var targets []string
	for rows.Next() {
		var channelID string
		if err := rows.Scan(&channelID); err != nil {
			return nil, err
		}
		targets = append(targets, channelID)
	}
	return targets, rows.Err()
}

func scanWorkspace(scanner interface{ Scan(...any) error }) (domain.Workspace, error) {
	var item domain.Workspace
	err := scanner.Scan(&item.ID, &item.Name, &item.Timezone, &item.AutoScheduleEnabled, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func scanChannel(scanner interface{ Scan(...any) error }) (domain.Channel, error) {
	var item domain.Channel
	var rawConfig []byte
	err := scanner.Scan(&item.ID, &item.WorkspaceID, &item.Kind, &item.Name, &item.ExternalID, &item.Status, &rawConfig, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return domain.Channel{}, err
	}
	if err := fromJSON(rawConfig, &item.Config); err != nil {
		return domain.Channel{}, err
	}
	return item, nil
}

func scanScheduledPost(scanner interface{ Scan(...any) error }) (domain.ScheduledPost, error) {
	var item domain.ScheduledPost
	var rawImages, rawMeta []byte
	err := scanner.Scan(&item.ID, &item.WorkspaceID, &item.Source, &item.Status, &item.Title, &item.Body, &rawImages, &rawMeta, &item.ScheduledAt, &item.CreatedAt, &item.UpdatedAt, &item.CanceledAt)
	if err != nil {
		return domain.ScheduledPost{}, err
	}
	if err := fromJSON(rawImages, &item.ImageURLs); err != nil {
		return domain.ScheduledPost{}, err
	}
	if err := fromJSON(rawMeta, &item.Metadata); err != nil {
		return domain.ScheduledPost{}, err
	}
	return item, nil
}

func scanPublishJob(scanner interface{ Scan(...any) error }) (domain.PublishJob, error) {
	var item domain.PublishJob
	var rawResponse []byte
	err := scanner.Scan(&item.ID, &item.PostID, &item.ChannelID, &item.Status, &item.Attempts, &item.NextAttemptAt, &item.LastError, &rawResponse, &item.LockedAt, &item.LockToken, &item.CreatedAt, &item.UpdatedAt, &item.CompletedAt)
	if err != nil {
		return domain.PublishJob{}, err
	}
	if err := fromJSON(rawResponse, &item.ProviderResponse); err != nil {
		return domain.PublishJob{}, err
	}
	return item, nil
}

func scanAgentRun(scanner interface{ Scan(...any) error }) (domain.AgentRun, error) {
	var item domain.AgentRun
	var rawMeta []byte
	err := scanner.Scan(&item.ID, &item.WorkspaceID, &item.Brief, &item.Model, &item.Status, &item.ResponseContent, &rawMeta, &item.CreatedAt, &item.CompletedAt)
	if err != nil {
		return domain.AgentRun{}, err
	}
	if err := fromJSON(rawMeta, &item.ResponseMetadata); err != nil {
		return domain.AgentRun{}, err
	}
	return item, nil
}

func scanSourceRule(scanner interface{ Scan(...any) error }) (domain.SourceRule, error) {
	var item domain.SourceRule
	err := scanner.Scan(&item.ID, &item.WorkspaceID, &item.SourceChatID, &item.SourceChatName, &item.SourceChatType, &item.TargetChannelID, &item.RewritePrompt, &item.Enabled, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func scanSourceEvent(scanner interface{ Scan(...any) error }) (domain.SourceEvent, error) {
	var item domain.SourceEvent
	var rawImages []byte
	err := scanner.Scan(&item.ID, &item.RuleID, &item.SourceChatID, &item.SourceMessageID, &item.SourceText, &rawImages, &item.Status, &item.ScheduledPostID, &item.LastError, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return domain.SourceEvent{}, err
	}
	if err := fromJSON(rawImages, &item.ImageRefs); err != nil {
		return domain.SourceEvent{}, err
	}
	return item, nil
}

func scanFacebookSourceRule(scanner interface{ Scan(...any) error }) (domain.FacebookSourceRule, error) {
	var item domain.FacebookSourceRule
	err := scanner.Scan(
		&item.ID,
		&item.WorkspaceID,
		&item.SourcePageRef,
		&item.SourcePageName,
		&item.TargetChannelID,
		&item.RewritePrompt,
		&item.PollIntervalSeconds,
		&item.Enabled,
		&item.NextPollAt,
		&item.LastSeenPostID,
		&item.LastError,
		&item.LockedAt,
		&item.LockToken,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	return item, err
}

func scanChatMemory(scanner interface{ Scan(...any) error }) (domain.ChatMemory, error) {
	var item domain.ChatMemory
	var rawFacts, rawPrefs []byte
	err := scanner.Scan(&item.ID, &item.WorkspaceID, &item.ChatID, &item.LastTelegramRef, &item.Notes, &rawFacts, &rawPrefs, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return domain.ChatMemory{}, err
	}
	if err := fromJSON(rawFacts, &item.Facts); err != nil {
		return domain.ChatMemory{}, err
	}
	if err := fromJSON(rawPrefs, &item.Preferences); err != nil {
		return domain.ChatMemory{}, err
	}
	return item, nil
}

func scanRecurringRule(scanner interface{ Scan(...any) error }) (domain.RecurringRule, error) {
	var item domain.RecurringRule
	var rawImages, rawMeta []byte
	err := scanner.Scan(
		&item.ID,
		&item.WorkspaceID,
		&item.Name,
		&item.CronExpr,
		&item.Timezone,
		&item.Status,
		&item.Title,
		&item.Body,
		&rawImages,
		&rawMeta,
		&item.NextRunAt,
		&item.LastRunAt,
		&item.LastError,
		&item.LockedAt,
		&item.LockToken,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.RecurringRule{}, err
	}
	if err := fromJSON(rawImages, &item.ImageURLs); err != nil {
		return domain.RecurringRule{}, err
	}
	if err := fromJSON(rawMeta, &item.Metadata); err != nil {
		return domain.RecurringRule{}, err
	}
	return item, nil
}

func scanJobBundle(scanner interface{ Scan(...any) error }) (domain.JobBundle, error) {
	var bundle domain.JobBundle
	var rawImages, rawPostMeta, rawChannelConfig, rawResponse []byte
	err := scanner.Scan(
		&bundle.Workspace.ID, &bundle.Workspace.Name, &bundle.Workspace.Timezone, &bundle.Workspace.AutoScheduleEnabled, &bundle.Workspace.CreatedAt, &bundle.Workspace.UpdatedAt,
		&bundle.Post.ID, &bundle.Post.WorkspaceID, &bundle.Post.Source, &bundle.Post.Status, &bundle.Post.Title, &bundle.Post.Body, &rawImages, &rawPostMeta, &bundle.Post.ScheduledAt, &bundle.Post.CreatedAt, &bundle.Post.UpdatedAt, &bundle.Post.CanceledAt,
		&bundle.Channel.ID, &bundle.Channel.WorkspaceID, &bundle.Channel.Kind, &bundle.Channel.Name, &bundle.Channel.ExternalID, &bundle.Channel.Status, &rawChannelConfig, &bundle.Channel.CreatedAt, &bundle.Channel.UpdatedAt,
		&bundle.Job.ID, &bundle.Job.PostID, &bundle.Job.ChannelID, &bundle.Job.Status, &bundle.Job.Attempts, &bundle.Job.NextAttemptAt, &bundle.Job.LastError, &rawResponse, &bundle.Job.LockedAt, &bundle.Job.LockToken, &bundle.Job.CreatedAt, &bundle.Job.UpdatedAt, &bundle.Job.CompletedAt,
	)
	if err != nil {
		return domain.JobBundle{}, err
	}
	if err := fromJSON(rawImages, &bundle.Post.ImageURLs); err != nil {
		return domain.JobBundle{}, err
	}
	if err := fromJSON(rawPostMeta, &bundle.Post.Metadata); err != nil {
		return domain.JobBundle{}, err
	}
	if err := fromJSON(rawChannelConfig, &bundle.Channel.Config); err != nil {
		return domain.JobBundle{}, err
	}
	if err := fromJSON(rawResponse, &bundle.Job.ProviderResponse); err != nil {
		return domain.JobBundle{}, err
	}
	return bundle, nil
}

func toJSON(value any) ([]byte, error) {
	if value == nil {
		return []byte("{}"), nil
	}
	switch typed := value.(type) {
	case []string:
		if len(typed) == 0 {
			return []byte("[]"), nil
		}
	case map[string]any:
		if len(typed) == 0 {
			return []byte("{}"), nil
		}
	}
	return json.Marshal(value)
}

func fromJSON(raw []byte, dst any) error {
	if len(raw) == 0 {
		switch typed := dst.(type) {
		case *[]string:
			*typed = []string{}
			return nil
		case *map[string]any:
			*typed = map[string]any{}
			return nil
		default:
			return nil
		}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("unmarshal json: %w", err)
	}
	return nil
}

var ErrNotFound = errors.New("not found")

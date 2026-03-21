package domain

import "time"

const (
	ChannelKindTelegram         = "telegram"
	ChannelKindFacebookPage     = "facebook_page"
	ChannelKindFacebookGroup    = "facebook_group"
	ChannelKindFacebookPersonal = "facebook_personal"

	PostSourceAgent = "agent"

	PostStatusScheduled = "scheduled"
	PostStatusPublished = "published"
	PostStatusFailed    = "failed"
	PostStatusCanceled  = "canceled"

	JobStatusPending    = "pending"
	JobStatusPublishing = "publishing"
	JobStatusPublished  = "published"
	JobStatusFailed     = "failed"

	AgentRunStatusRunning   = "running"
	AgentRunStatusCompleted = "completed"
	AgentRunStatusFailed    = "failed"

	RecurringRuleStatusActive   = "active"
	RecurringRuleStatusPaused   = "paused"
	RecurringRuleStatusDisabled = "disabled"
)

type Workspace struct {
	ID                  string
	Name                string
	Timezone            string
	AutoScheduleEnabled bool
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type Channel struct {
	ID          string
	WorkspaceID string
	Kind        string
	Name        string
	ExternalID  string
	Status      string
	Config      map[string]any
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type ScheduledPost struct {
	ID          string
	WorkspaceID string
	Source      string
	Status      string
	Title       string
	Body        string
	ImageURLs   []string
	Metadata    map[string]any
	ScheduledAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CanceledAt  *time.Time
}

type PublishJob struct {
	ID               string
	PostID           string
	ChannelID        string
	Status           string
	Attempts         int
	NextAttemptAt    time.Time
	LastError        string
	ProviderResponse map[string]any
	LockedAt         *time.Time
	LockToken        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	CompletedAt      *time.Time
}

type AgentRun struct {
	ID               string
	WorkspaceID      string
	Brief            string
	Model            string
	Status           string
	ResponseContent  string
	ResponseMetadata map[string]any
	CreatedAt        time.Time
	CompletedAt      *time.Time
}

type SourceRule struct {
	ID              string
	WorkspaceID     string
	SourceChatID    string
	SourceChatName  string
	SourceChatType  string
	TargetChannelID string
	RewritePrompt   string
	Enabled         bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type SourceEvent struct {
	ID              string
	RuleID          string
	SourceChatID    string
	SourceMessageID int64
	SourceText      string
	ImageRefs       []string
	Status          string
	ScheduledPostID *string
	LastError       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type FacebookSourceRule struct {
	ID                  string
	WorkspaceID         string
	SourcePageRef       string
	SourcePageName      string
	TargetChannelID     string
	RewritePrompt       string
	PollIntervalSeconds int
	Enabled             bool
	NextPollAt          time.Time
	LastSeenPostID      string
	LastError           string
	LockedAt            *time.Time
	LockToken           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type ChatMemory struct {
	ID              string
	WorkspaceID     string
	ChatID          string
	LastTelegramRef string
	Notes           string
	Facts           []string
	Preferences     map[string]any
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type RecurringRule struct {
	ID               string
	WorkspaceID      string
	Name             string
	CronExpr         string
	Timezone         string
	Status           string
	Title            string
	Body             string
	ImageURLs        []string
	Metadata         map[string]any
	TargetChannelIDs []string
	NextRunAt        time.Time
	LastRunAt        *time.Time
	LastError        string
	LockedAt         *time.Time
	LockToken        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type JobBundle struct {
	Workspace Workspace
	Post      ScheduledPost
	Channel   Channel
	Job       PublishJob
}

type PostPlan struct {
	Title            string         `json:"title"`
	Body             string         `json:"body"`
	ImageURLs        []string       `json:"image_urls"`
	TargetChannelIDs []string       `json:"target_channel_ids"`
	ScheduledAt      string         `json:"scheduled_at"`
	Metadata         map[string]any `json:"metadata"`
}

type PublishRequest struct {
	Workspace Workspace
	Post      ScheduledPost
	Channel   Channel
	Job       PublishJob
}

type PublishResult struct {
	RemoteID string         `json:"remote_id"`
	Status   string         `json:"status"`
	Metadata map[string]any `json:"metadata"`
}

type RewrittenPost struct {
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	ImageURLs []string       `json:"image_urls"`
	Metadata  map[string]any `json:"metadata"`
}

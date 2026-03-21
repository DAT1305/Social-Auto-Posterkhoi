package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/publisher"
)

func TestRunOnceMarksSuccess(t *testing.T) {
	st := &fakeStore{
		bundles: []domain.JobBundle{
			{
				Channel: domain.Channel{ID: "ch_1", Kind: domain.ChannelKindTelegram, ExternalID: "-1001"},
				Job:     domain.PublishJob{ID: "job_1"},
				Post:    domain.ScheduledPost{ID: "post_1", Body: "hello"},
			},
		},
	}
	pub := &fakePublisher{result: domain.PublishResult{RemoteID: "remote_1", Status: "published"}}
	s := New(st, publisher.NewRouter(pub, pub, pub), time.Second, 10, 3, slog.Default())

	if err := s.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}
	if st.markedSuccess != "job_1" {
		t.Fatalf("expected success for job_1, got %s", st.markedSuccess)
	}
}

func TestRunOnceRetriesFailure(t *testing.T) {
	st := &fakeStore{
		bundles: []domain.JobBundle{
			{
				Channel: domain.Channel{ID: "ch_1", Kind: domain.ChannelKindTelegram, ExternalID: "-1001"},
				Job:     domain.PublishJob{ID: "job_1", Attempts: 1},
				Post:    domain.ScheduledPost{ID: "post_1", Body: "hello"},
			},
		},
	}
	pub := &fakePublisher{err: fmt.Errorf("boom")}
	s := New(st, publisher.NewRouter(pub, pub, pub), time.Second, 10, 3, slog.Default())
	s.now = func() time.Time { return time.Date(2026, 3, 18, 10, 0, 0, 0, time.UTC) }

	if err := s.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}
	if st.markedFailure.jobID != "job_1" {
		t.Fatalf("expected failure for job_1, got %#v", st.markedFailure)
	}
	if st.markedFailure.attempts != 2 {
		t.Fatalf("expected attempts=2, got %d", st.markedFailure.attempts)
	}
}

type fakePublisher struct {
	result domain.PublishResult
	err    error
}

func (p *fakePublisher) Publish(context.Context, domain.PublishRequest) (domain.PublishResult, error) {
	if p.err != nil {
		return domain.PublishResult{}, p.err
	}
	return p.result, nil
}

type fakeStore struct {
	bundles       []domain.JobBundle
	markedSuccess string
	markedFailure struct {
		jobID    string
		attempts int
	}
}

func (f *fakeStore) Ping(context.Context) error { return nil }
func (f *fakeStore) EnsureWorkspace(context.Context, string, string) (domain.Workspace, error) {
	return domain.Workspace{}, nil
}
func (f *fakeStore) GetWorkspaceByName(context.Context, string) (domain.Workspace, error) {
	return domain.Workspace{}, nil
}
func (f *fakeStore) GetChatMemory(context.Context, string, string) (domain.ChatMemory, error) {
	return domain.ChatMemory{}, nil
}
func (f *fakeStore) UpsertChatMemory(context.Context, domain.ChatMemory) (domain.ChatMemory, error) {
	return domain.ChatMemory{}, nil
}
func (f *fakeStore) DeleteChatMemory(context.Context, string, string) error { return nil }
func (f *fakeStore) UpsertChannel(context.Context, domain.Channel) (domain.Channel, error) {
	return domain.Channel{}, nil
}
func (f *fakeStore) ListChannels(context.Context, string) ([]domain.Channel, error) { return nil, nil }
func (f *fakeStore) ListActiveChannels(context.Context, string) ([]domain.Channel, error) {
	return nil, nil
}
func (f *fakeStore) GetChannel(context.Context, string) (domain.Channel, error) {
	return domain.Channel{}, nil
}
func (f *fakeStore) CreateRecurringRule(context.Context, domain.RecurringRule, []string) (domain.RecurringRule, error) {
	return domain.RecurringRule{}, nil
}
func (f *fakeStore) ListRecurringRules(context.Context, string) ([]domain.RecurringRule, error) {
	return nil, nil
}
func (f *fakeStore) AcquireDueRecurringRules(context.Context, time.Time, int, string) ([]domain.RecurringRule, error) {
	return nil, nil
}
func (f *fakeStore) MaterializeRecurringRule(context.Context, domain.RecurringRule, time.Time, domain.ScheduledPost) (domain.ScheduledPost, []domain.PublishJob, error) {
	return domain.ScheduledPost{}, nil, nil
}
func (f *fakeStore) ReleaseRecurringRule(context.Context, string, string, string) error { return nil }
func (f *fakeStore) CreateScheduledPost(context.Context, domain.ScheduledPost, []string) (domain.ScheduledPost, []domain.PublishJob, error) {
	return domain.ScheduledPost{}, nil, nil
}
func (f *fakeStore) ListScheduledPosts(context.Context, string, int) ([]domain.ScheduledPost, error) {
	return nil, nil
}
func (f *fakeStore) ListRecentPublishedPosts(context.Context, string, int) ([]domain.ScheduledPost, error) {
	return nil, nil
}
func (f *fakeStore) ListPendingJobs(context.Context, string, int) ([]domain.PublishJob, error) {
	return nil, nil
}
func (f *fakeStore) UpsertSourceRule(context.Context, domain.SourceRule) (domain.SourceRule, error) {
	return domain.SourceRule{}, nil
}
func (f *fakeStore) UpsertFacebookSourceRule(context.Context, domain.FacebookSourceRule) (domain.FacebookSourceRule, error) {
	return domain.FacebookSourceRule{}, nil
}
func (f *fakeStore) ListSourceRules(context.Context, string) ([]domain.SourceRule, error) {
	return nil, nil
}
func (f *fakeStore) ListFacebookSourceRules(context.Context, string) ([]domain.FacebookSourceRule, error) {
	return nil, nil
}
func (f *fakeStore) ListEnabledSourceRulesByChat(context.Context, string, string) ([]domain.SourceRule, error) {
	return nil, nil
}
func (f *fakeStore) AcquireDueFacebookSourceRules(context.Context, time.Time, int, string) ([]domain.FacebookSourceRule, error) {
	return nil, nil
}
func (f *fakeStore) AdvanceFacebookSourceRule(context.Context, string, string, time.Time, string, string) error {
	return nil
}
func (f *fakeStore) ReleaseFacebookSourceRule(context.Context, string, string, string, time.Time) error {
	return nil
}
func (f *fakeStore) CreateSourceEvent(context.Context, domain.SourceEvent) (domain.SourceEvent, bool, error) {
	return domain.SourceEvent{}, false, nil
}
func (f *fakeStore) MarkSourceEventProcessed(context.Context, string, string) error { return nil }
func (f *fakeStore) MarkSourceEventFailed(context.Context, string, string) error    { return nil }
func (f *fakeStore) AcquireDueJobs(context.Context, time.Time, int, string) ([]domain.JobBundle, error) {
	return f.bundles, nil
}
func (f *fakeStore) MarkJobSuccess(_ context.Context, jobID string, _ map[string]any) error {
	f.markedSuccess = jobID
	return nil
}
func (f *fakeStore) MarkJobFailure(_ context.Context, jobID string, attempts int, _ time.Time, _ string, _ bool) error {
	f.markedFailure.jobID = jobID
	f.markedFailure.attempts = attempts
	return nil
}
func (f *fakeStore) GetJob(context.Context, string) (domain.PublishJob, error) {
	return domain.PublishJob{}, nil
}
func (f *fakeStore) RetryJob(context.Context, string, time.Time) error { return nil }
func (f *fakeStore) CancelPost(context.Context, string) error          { return nil }
func (f *fakeStore) CreateAgentRun(context.Context, domain.AgentRun) (domain.AgentRun, error) {
	return domain.AgentRun{}, nil
}
func (f *fakeStore) CompleteAgentRun(context.Context, string, string, string, map[string]any, time.Time) error {
	return nil
}

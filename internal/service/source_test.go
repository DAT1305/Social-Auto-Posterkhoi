package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/store"
)

func TestProcessTelegramSourceMessageDedupesAndSchedules(t *testing.T) {
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"title":"Rewritten","body":"Noi dung da rewrite","image_urls":["file_1"],"metadata":{"mode":"rewrite"}}`,
					},
				},
			},
		})
	}))
	defer agentServer.Close()

	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
		rules: []domain.SourceRule{
			{
				ID:              "rule_1",
				WorkspaceID:     "ws_1",
				SourceChatID:    "-100source",
				SourceChatName:  "STEAM ACCOUNT",
				SourceChatType:  "channel",
				TargetChannelID: "target_1",
				Enabled:         true,
			},
		},
		channels: map[string]domain.Channel{
			"target_1": {
				ID:         "target_1",
				Kind:       domain.ChannelKindTelegram,
				Name:       "my-target",
				ExternalID: "7092158902",
			},
		},
	}

	svc := NewAdminService(st, agent.NewClient(agentServer.URL, "key", "model", 5*time.Second, ""), nil, nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)
	svc.defaultScheduleNow = func() time.Time {
		return time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	}

	count, err := svc.ProcessTelegramSourceMessage(context.Background(), "-100source", "STEAM ACCOUNT", "channel", 101, "nguon", []string{"file_1"})
	if err != nil {
		t.Fatalf("ProcessTelegramSourceMessage returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 scheduled post, got %d", count)
	}
	if st.createdPost.Body != "Noi dung da rewrite" {
		t.Fatalf("unexpected created post body %q", st.createdPost.Body)
	}
	if len(st.createdTargetIDs) != 1 || st.createdTargetIDs[0] != "target_1" {
		t.Fatalf("unexpected target ids %#v", st.createdTargetIDs)
	}

	count, err = svc.ProcessTelegramSourceMessage(context.Background(), "-100source", "STEAM ACCOUNT", "channel", 101, "nguon", []string{"file_1"})
	if err != nil {
		t.Fatalf("second ProcessTelegramSourceMessage returned error: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected deduped second call to schedule 0 posts, got %d", count)
	}
}

type sourceTestStore struct {
	workspace        domain.Workspace
	rules            []domain.SourceRule
	channels         map[string]domain.Channel
	memories         map[string]domain.ChatMemory
	seenEvents       map[string]bool
	createdPost      domain.ScheduledPost
	createdTargetIDs []string
}

func (s *sourceTestStore) Ping(context.Context) error { return nil }
func (s *sourceTestStore) EnsureWorkspace(context.Context, string, string) (domain.Workspace, error) {
	return s.workspace, nil
}
func (s *sourceTestStore) GetWorkspaceByName(context.Context, string) (domain.Workspace, error) {
	return s.workspace, nil
}
func (s *sourceTestStore) GetChatMemory(_ context.Context, workspaceID, chatID string) (domain.ChatMemory, error) {
	if s.memories == nil {
		return domain.ChatMemory{}, store.ErrNotFound
	}
	key := workspaceID + ":" + chatID
	memory, ok := s.memories[key]
	if !ok {
		return domain.ChatMemory{}, store.ErrNotFound
	}
	return memory, nil
}
func (s *sourceTestStore) UpsertChatMemory(_ context.Context, memory domain.ChatMemory) (domain.ChatMemory, error) {
	if s.memories == nil {
		s.memories = map[string]domain.ChatMemory{}
	}
	key := memory.WorkspaceID + ":" + memory.ChatID
	s.memories[key] = memory
	return memory, nil
}
func (s *sourceTestStore) DeleteChatMemory(_ context.Context, workspaceID, chatID string) error {
	if s.memories != nil {
		delete(s.memories, workspaceID+":"+chatID)
	}
	return nil
}
func (s *sourceTestStore) UpsertChannel(context.Context, domain.Channel) (domain.Channel, error) {
	return domain.Channel{}, nil
}
func (s *sourceTestStore) ListChannels(context.Context, string) ([]domain.Channel, error) {
	return nil, nil
}
func (s *sourceTestStore) ListActiveChannels(context.Context, string) ([]domain.Channel, error) {
	return nil, nil
}
func (s *sourceTestStore) GetChannel(_ context.Context, channelID string) (domain.Channel, error) {
	return s.channels[channelID], nil
}
func (s *sourceTestStore) CreateRecurringRule(context.Context, domain.RecurringRule, []string) (domain.RecurringRule, error) {
	return domain.RecurringRule{}, nil
}
func (s *sourceTestStore) ListRecurringRules(context.Context, string) ([]domain.RecurringRule, error) {
	return nil, nil
}
func (s *sourceTestStore) AcquireDueRecurringRules(context.Context, time.Time, int, string) ([]domain.RecurringRule, error) {
	return nil, nil
}
func (s *sourceTestStore) MaterializeRecurringRule(context.Context, domain.RecurringRule, time.Time, domain.ScheduledPost) (domain.ScheduledPost, []domain.PublishJob, error) {
	return domain.ScheduledPost{}, nil, nil
}
func (s *sourceTestStore) ReleaseRecurringRule(context.Context, string, string, string) error {
	return nil
}
func (s *sourceTestStore) CreateScheduledPost(_ context.Context, post domain.ScheduledPost, targetIDs []string) (domain.ScheduledPost, []domain.PublishJob, error) {
	s.createdPost = post
	s.createdPost.ID = "post_1"
	s.createdTargetIDs = append([]string{}, targetIDs...)
	return s.createdPost, []domain.PublishJob{{ID: "job_1"}}, nil
}
func (s *sourceTestStore) ListScheduledPosts(context.Context, string, int) ([]domain.ScheduledPost, error) {
	return nil, nil
}
func (s *sourceTestStore) ListRecentPublishedPosts(context.Context, string, int) ([]domain.ScheduledPost, error) {
	return nil, nil
}
func (s *sourceTestStore) ListPendingJobs(context.Context, string, int) ([]domain.PublishJob, error) {
	return nil, nil
}
func (s *sourceTestStore) UpsertSourceRule(context.Context, domain.SourceRule) (domain.SourceRule, error) {
	return domain.SourceRule{}, nil
}
func (s *sourceTestStore) UpsertFacebookSourceRule(context.Context, domain.FacebookSourceRule) (domain.FacebookSourceRule, error) {
	return domain.FacebookSourceRule{}, nil
}
func (s *sourceTestStore) ListSourceRules(context.Context, string) ([]domain.SourceRule, error) {
	return s.rules, nil
}
func (s *sourceTestStore) ListFacebookSourceRules(context.Context, string) ([]domain.FacebookSourceRule, error) {
	return nil, nil
}
func (s *sourceTestStore) ListEnabledSourceRulesByChat(_ context.Context, _ string, sourceChatID string) ([]domain.SourceRule, error) {
	var out []domain.SourceRule
	for _, rule := range s.rules {
		if rule.SourceChatID == sourceChatID && rule.Enabled {
			out = append(out, rule)
		}
	}
	return out, nil
}
func (s *sourceTestStore) AcquireDueFacebookSourceRules(context.Context, time.Time, int, string) ([]domain.FacebookSourceRule, error) {
	return nil, nil
}
func (s *sourceTestStore) AdvanceFacebookSourceRule(context.Context, string, string, time.Time, string, string) error {
	return nil
}
func (s *sourceTestStore) ReleaseFacebookSourceRule(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s *sourceTestStore) CreateSourceEvent(_ context.Context, event domain.SourceEvent) (domain.SourceEvent, bool, error) {
	if s.seenEvents == nil {
		s.seenEvents = map[string]bool{}
	}
	key := event.RuleID + ":" + string(rune(event.SourceMessageID))
	if s.seenEvents[key] {
		return domain.SourceEvent{}, false, nil
	}
	s.seenEvents[key] = true
	event.ID = "event_1"
	return event, true, nil
}
func (s *sourceTestStore) MarkSourceEventProcessed(context.Context, string, string) error { return nil }
func (s *sourceTestStore) MarkSourceEventFailed(context.Context, string, string) error    { return nil }
func (s *sourceTestStore) AcquireDueJobs(context.Context, time.Time, int, string) ([]domain.JobBundle, error) {
	return nil, nil
}
func (s *sourceTestStore) MarkJobSuccess(context.Context, string, map[string]any) error { return nil }
func (s *sourceTestStore) MarkJobFailure(context.Context, string, int, time.Time, string, bool) error {
	return nil
}
func (s *sourceTestStore) GetJob(context.Context, string) (domain.PublishJob, error) {
	return domain.PublishJob{}, nil
}
func (s *sourceTestStore) RetryJob(context.Context, string, time.Time) error { return nil }
func (s *sourceTestStore) CancelPost(context.Context, string) error          { return nil }
func (s *sourceTestStore) CreateAgentRun(context.Context, domain.AgentRun) (domain.AgentRun, error) {
	return domain.AgentRun{}, nil
}
func (s *sourceTestStore) CompleteAgentRun(context.Context, string, string, string, map[string]any, time.Time) error {
	return nil
}

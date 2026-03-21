package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/facebookops"
	"autocontentuploadai/internal/notebooklmops"
	"autocontentuploadai/internal/recurrence"
	"autocontentuploadai/internal/store"
	"autocontentuploadai/internal/telegramops"
	"autocontentuploadai/internal/timing"
	"autocontentuploadai/internal/websearch"

	"github.com/google/uuid"
)

type AdminService struct {
	store              store.Store
	agent              *agent.Client
	defaultWorkspace   string
	defaultTimezone    string
	defaultScheduleNow func() time.Time
	sourceRewriteDelay time.Duration
	telegramOps        *telegramops.Client
	webSearch          *websearch.Client
	notebookLM         *notebooklmops.Client
	facebookOps        *facebookops.Client
	projectSkillsDir   string
	systemSkillsDir    string
}

type ChatResult struct {
	Reply           string
	LastTelegramRef string
}

var (
	telegramLinkPattern = regexp.MustCompile(`(?i)https?://t\.me/[A-Za-z0-9_+/]+`)
	telegramAtPattern   = regexp.MustCompile(`@[A-Za-z0-9_]{3,}`)
	urlPattern          = regexp.MustCompile(`https?://[^\s<>()"]+`)
	htmlAnchorPattern   = regexp.MustCompile(`(?is)<a\s+href="([^"]+)"[^>]*>.*?</a>`)
)

func NewAdminService(st store.Store, agentClient *agent.Client, telegramOpsClient *telegramops.Client, webSearchClient *websearch.Client, notebookLMClient *notebooklmops.Client, facebookOpsClient *facebookops.Client, defaultWorkspace, defaultTimezone string, sourceRewriteDelay time.Duration) *AdminService {
	return &AdminService{
		store:              st,
		agent:              agentClient,
		telegramOps:        telegramOpsClient,
		webSearch:          webSearchClient,
		notebookLM:         notebookLMClient,
		facebookOps:        facebookOpsClient,
		defaultWorkspace:   defaultWorkspace,
		defaultTimezone:    defaultTimezone,
		defaultScheduleNow: time.Now,
		sourceRewriteDelay: sourceRewriteDelay,
	}
}

func (s *AdminService) EnsureWorkspace(ctx context.Context) (domain.Workspace, error) {
	return s.store.EnsureWorkspace(ctx, s.defaultWorkspace, s.defaultTimezone)
}

func (s *AdminService) WorkspaceStatus(ctx context.Context) (domain.Workspace, []domain.Channel, []domain.PublishJob, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return domain.Workspace{}, nil, nil, err
	}
	channels, err := s.store.ListChannels(ctx, workspace.ID)
	if err != nil {
		return domain.Workspace{}, nil, nil, err
	}
	jobs, err := s.store.ListPendingJobs(ctx, workspace.ID, 10)
	if err != nil {
		return domain.Workspace{}, nil, nil, err
	}
	return workspace, channels, jobs, nil
}

func (s *AdminService) Queue(ctx context.Context, limit int) ([]domain.ScheduledPost, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return nil, err
	}
	return s.store.ListScheduledPosts(ctx, workspace.ID, limit)
}

func (s *AdminService) ConnectTelegramChannel(ctx context.Context, name, chatID string) (domain.Channel, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.Channel{}, err
	}
	return s.store.UpsertChannel(ctx, domain.Channel{
		WorkspaceID: workspace.ID,
		Kind:        domain.ChannelKindTelegram,
		Name:        name,
		ExternalID:  chatID,
		Config:      map[string]any{},
	})
}

func (s *AdminService) EnsureTelegramChatConnected(ctx context.Context, chatID, preferredName string) (domain.Channel, error) {
	name := strings.TrimSpace(preferredName)
	if name == "" {
		name = "telegram-" + chatID
	}
	return s.ConnectTelegramChannel(ctx, name, chatID)
}

func (s *AdminService) ConnectFacebookPage(ctx context.Context, name, targetID, tokenEnvKey string) (domain.Channel, error) {
	return s.connectFacebookGraph(ctx, domain.ChannelKindFacebookPage, name, targetID, tokenEnvKey)
}

func (s *AdminService) ConnectFacebookGroup(ctx context.Context, name, targetID, tokenEnvKey string) (domain.Channel, error) {
	return s.connectFacebookGraph(ctx, domain.ChannelKindFacebookGroup, name, targetID, tokenEnvKey)
}

func (s *AdminService) connectFacebookGraph(ctx context.Context, kind, name, targetID, tokenEnvKey string) (domain.Channel, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.Channel{}, err
	}
	return s.store.UpsertChannel(ctx, domain.Channel{
		WorkspaceID: workspace.ID,
		Kind:        kind,
		Name:        name,
		ExternalID:  targetID,
		Config: map[string]any{
			"token_env_key": tokenEnvKey,
		},
	})
}

func (s *AdminService) ConnectFacebookPersonal(ctx context.Context, name, profileID string) (domain.Channel, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.Channel{}, err
	}
	return s.store.UpsertChannel(ctx, domain.Channel{
		WorkspaceID: workspace.ID,
		Kind:        domain.ChannelKindFacebookPersonal,
		Name:        name,
		ExternalID:  profileID,
		Config:      map[string]any{},
	})
}

func (s *AdminService) CreateRecurringPostRule(ctx context.Context, name, cronExpr, timezone, title, body string, imageURLs, targetChannelIDs []string) (domain.RecurringRule, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.RecurringRule{}, err
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = workspace.Timezone
	}
	nextRunAt, err := recurrence.Next(cronExpr, tz, time.Now())
	if err != nil {
		return domain.RecurringRule{}, err
	}
	rule := domain.RecurringRule{
		WorkspaceID: workspace.ID,
		Name:        strings.TrimSpace(name),
		CronExpr:    strings.TrimSpace(cronExpr),
		Timezone:    tz,
		Status:      domain.RecurringRuleStatusActive,
		Title:       strings.TrimSpace(title),
		Body:        strings.TrimSpace(body),
		ImageURLs:   imageURLs,
		Metadata:    map[string]any{},
		NextRunAt:   nextRunAt,
	}
	if rule.Name == "" {
		rule.Name = "cron-" + nextRunAt.Format("20060102150405")
	}
	return s.store.CreateRecurringRule(ctx, rule, targetChannelIDs)
}

func (s *AdminService) ListRecurringRules(ctx context.Context) ([]domain.RecurringRule, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return nil, err
	}
	return s.store.ListRecurringRules(ctx, workspace.ID)
}

func (s *AdminService) ListFacebookPagePosts(ctx context.Context, channelID string, limit int) ([]facebookops.PagePost, error) {
	if s.facebookOps == nil || !s.facebookOps.Enabled() {
		return nil, fmt.Errorf("facebook graph client is not configured")
	}
	channel, accessToken, err := s.facebookPageAccess(ctx, channelID)
	if err != nil {
		return nil, err
	}
	return s.facebookOps.ListPagePosts(ctx, channel.ExternalID, accessToken, limit)
}

func (s *AdminService) CommentFacebookPagePost(ctx context.Context, channelID, postID, message string) (facebookops.PagePost, facebookops.CommentResult, error) {
	if s.facebookOps == nil || !s.facebookOps.Enabled() {
		return facebookops.PagePost{}, facebookops.CommentResult{}, fmt.Errorf("facebook graph client is not configured")
	}
	channel, accessToken, err := s.facebookPageAccess(ctx, channelID)
	if err != nil {
		return facebookops.PagePost{}, facebookops.CommentResult{}, err
	}

	selectedPostID := strings.TrimSpace(postID)
	var selectedPost facebookops.PagePost
	if selectedPostID == "" {
		posts, err := s.facebookOps.ListPagePosts(ctx, channel.ExternalID, accessToken, 5)
		if err != nil {
			return facebookops.PagePost{}, facebookops.CommentResult{}, err
		}
		for _, post := range posts {
			if strings.TrimSpace(post.Message) != "" {
				selectedPost = post
				break
			}
		}
		if selectedPost.ID == "" && len(posts) > 0 {
			selectedPost = posts[0]
		}
		if selectedPost.ID == "" {
			return facebookops.PagePost{}, facebookops.CommentResult{}, fmt.Errorf("facebook page %s has no recent posts to comment on", channel.Name)
		}
		selectedPostID = selectedPost.ID
	}

	comment, err := s.facebookOps.CommentOnObject(ctx, selectedPostID, strings.TrimSpace(message), accessToken)
	if err != nil {
		return facebookops.PagePost{}, facebookops.CommentResult{}, err
	}
	if selectedPost.ID == "" {
		selectedPost = facebookops.PagePost{ID: selectedPostID}
	}
	return selectedPost, comment, nil
}

func (s *AdminService) facebookPageAccess(ctx context.Context, channelID string) (domain.Channel, string, error) {
	channel, err := s.store.GetChannel(ctx, channelID)
	if err != nil {
		return domain.Channel{}, "", err
	}
	if channel.Kind != domain.ChannelKindFacebookPage {
		return domain.Channel{}, "", fmt.Errorf("channel %s is not a facebook_page", channelID)
	}
	tokenEnvKey, _ := channel.Config["token_env_key"].(string)
	if strings.TrimSpace(tokenEnvKey) == "" {
		return domain.Channel{}, "", fmt.Errorf("facebook page %s is missing token_env_key", channel.Name)
	}
	accessToken := os.Getenv(strings.TrimSpace(tokenEnvKey))
	if strings.TrimSpace(accessToken) == "" {
		return domain.Channel{}, "", fmt.Errorf("facebook token env %s is empty", tokenEnvKey)
	}
	return channel, accessToken, nil
}

func (s *AdminService) ScheduleBrief(ctx context.Context, brief string) (domain.ScheduledPost, []domain.PublishJob, error) {
	return s.scheduleBrief(ctx, brief, nil, false)
}

func (s *AdminService) ScheduleBriefNowToChannels(ctx context.Context, brief string, targetChannelIDs []string) (domain.ScheduledPost, []domain.PublishJob, error) {
	return s.scheduleBrief(ctx, brief, targetChannelIDs, true)
}

func (s *AdminService) scheduleBrief(ctx context.Context, brief string, forcedTargetChannelIDs []string, forceNow bool) (domain.ScheduledPost, []domain.PublishJob, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	channels, err := s.store.ListActiveChannels(ctx, workspace.ID)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	if len(channels) == 0 {
		return domain.ScheduledPost{}, nil, fmt.Errorf("no active channels configured")
	}
	recentPublished, _ := s.store.ListRecentPublishedPosts(ctx, workspace.ID, 5)
	forcedTargets := filterChannelsByID(channels, forcedTargetChannelIDs)
	agentBrief := brief
	if len(forcedTargets) > 0 {
		agentBrief = s.brandAwareBrief(brief, forcedTargets)
	}
	if recentSummary := renderRecentPublishedSummary(recentPublished); recentSummary != "" {
		agentBrief = strings.TrimSpace(agentBrief + "\n\nAvoid duplicating these recently published posts:\n" + recentSummary)
	}

	run, err := s.store.CreateAgentRun(ctx, domain.AgentRun{
		ID:          uuid.NewString(),
		WorkspaceID: workspace.ID,
		Brief:       agentBrief,
		Model:       "default",
		Status:      domain.AgentRunStatusRunning,
	})
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	plan, metadata, err := s.agent.GeneratePlan(ctx, workspace, channels, agentBrief)
	if err != nil {
		_ = s.store.CompleteAgentRun(ctx, run.ID, domain.AgentRunStatusFailed, err.Error(), map[string]any{"error": err.Error()}, time.Now())
		return domain.ScheduledPost{}, nil, err
	}

	validChannelIDs := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		validChannelIDs[channel.ID] = struct{}{}
	}

	targetIDs := make([]string, 0, len(plan.TargetChannelIDs))
	for _, channelID := range plan.TargetChannelIDs {
		if _, ok := validChannelIDs[channelID]; ok {
			targetIDs = append(targetIDs, channelID)
		}
	}
	if len(forcedTargetChannelIDs) > 0 {
		targetIDs = targetIDs[:0]
		for _, channelID := range forcedTargetChannelIDs {
			if _, ok := validChannelIDs[channelID]; ok {
				targetIDs = append(targetIDs, channelID)
			}
		}
	}
	if len(targetIDs) == 0 {
		for _, channel := range channels {
			targetIDs = append(targetIDs, channel.ID)
		}
	}
	targetChannels := filterChannelsByID(channels, targetIDs)

	scheduledAt, err := timing.NormalizeScheduledAt(plan.ScheduledAt, workspace.Timezone, s.defaultScheduleNow())
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	if forceNow {
		now := s.defaultScheduleNow().Add(5 * time.Second).UTC()
		if scheduledAt.Before(now) || scheduledAt.After(now.Add(2*time.Minute)) {
			scheduledAt = now
		}
	}

	postDraft := domain.ScheduledPost{
		WorkspaceID: workspace.ID,
		Source:      domain.PostSourceAgent,
		Status:      domain.PostStatusScheduled,
		Title:       strings.TrimSpace(plan.Title),
		Body:        strings.TrimSpace(plan.Body),
		ImageURLs:   plan.ImageURLs,
		Metadata:    plan.Metadata,
		ScheduledAt: scheduledAt,
	}
	applyBrandProfileToPost(&postDraft, targetChannels)
	post, jobs, err := s.store.CreateScheduledPost(ctx, postDraft, targetIDs)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}

	_ = s.store.CompleteAgentRun(ctx, run.ID, domain.AgentRunStatusCompleted, plan.Body, metadata, time.Now())
	return post, jobs, nil
}

func (s *AdminService) RetryJob(ctx context.Context, jobID string) error {
	return s.store.RetryJob(ctx, jobID, time.Now())
}

func (s *AdminService) CancelPost(ctx context.Context, postID string) error {
	return s.store.CancelPost(ctx, postID)
}

func (s *AdminService) Health(ctx context.Context) error {
	return s.store.Ping(ctx)
}

func (s *AdminService) AgentSkills() []agent.SkillInfo {
	if s.agent == nil {
		return nil
	}
	return s.agent.LoadedSkills()
}

func (s *AdminService) NotebookLMHealth(ctx context.Context) (map[string]any, error) {
	if s.notebookLM == nil || !s.notebookLM.Enabled() {
		return nil, fmt.Errorf("notebooklm operator is not configured")
	}
	return s.notebookLM.Health(ctx)
}

func (s *AdminService) NotebookLMListTools(ctx context.Context) ([]notebooklmops.Tool, error) {
	if s.notebookLM == nil || !s.notebookLM.Enabled() {
		return nil, fmt.Errorf("notebooklm operator is not configured")
	}
	return s.notebookLM.ListTools(ctx)
}

func (s *AdminService) NotebookLMListNotebooks(ctx context.Context) (notebooklmops.ToolResult, error) {
	if s.notebookLM == nil || !s.notebookLM.Enabled() {
		return notebooklmops.ToolResult{}, fmt.Errorf("notebooklm operator is not configured")
	}
	return s.notebookLM.CallTool(ctx, "list_notebooks", map[string]any{})
}

func (s *AdminService) NotebookLMCallTool(ctx context.Context, name string, arguments map[string]any) (notebooklmops.ToolResult, error) {
	if s.notebookLM == nil || !s.notebookLM.Enabled() {
		return notebooklmops.ToolResult{}, fmt.Errorf("notebooklm operator is not configured")
	}
	return s.notebookLM.CallTool(ctx, strings.TrimSpace(name), arguments)
}

func (s *AdminService) NotebookLMSetupAuth(ctx context.Context, showBrowser bool) (notebooklmops.ToolResult, error) {
	if s.notebookLM == nil || !s.notebookLM.Enabled() {
		return notebooklmops.ToolResult{}, fmt.Errorf("notebooklm operator is not configured")
	}
	return s.notebookLM.CallTool(ctx, "setup_auth", map[string]any{
		"show_browser": showBrowser,
	})
}

func (s *AdminService) GetChatMemory(ctx context.Context, chatID string) (domain.ChatMemory, error) {
	return s.getOrCreateChatMemory(ctx, chatID)
}

func (s *AdminService) RememberChatFact(ctx context.Context, chatID, fact string) (domain.ChatMemory, error) {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return s.getOrCreateChatMemory(ctx, chatID)
	}
	return s.updateChatMemory(ctx, chatID, func(memory *domain.ChatMemory) {
		appendMemoryFact(memory, fact)
	})
}

func (s *AdminService) ClearChatMemory(ctx context.Context, chatID string) error {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return err
	}
	return s.store.DeleteChatMemory(ctx, workspace.ID, strings.TrimSpace(chatID))
}

func (s *AdminService) CreateMirrorRule(ctx context.Context, sourceChatID, sourceName, sourceType, targetChannelID, rewritePrompt string) (domain.SourceRule, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.SourceRule{}, err
	}
	return s.store.UpsertSourceRule(ctx, domain.SourceRule{
		WorkspaceID:     workspace.ID,
		SourceChatID:    sourceChatID,
		SourceChatName:  sourceName,
		SourceChatType:  sourceType,
		TargetChannelID: targetChannelID,
		RewritePrompt:   rewritePrompt,
		Enabled:         true,
	})
}

func (s *AdminService) CreateSourceRuleToChannel(ctx context.Context, sourceRef, targetChannelID, rewritePrompt string) (domain.SourceRule, error) {
	sourceRef = strings.TrimSpace(sourceRef)
	if sourceRef == "" {
		return domain.SourceRule{}, fmt.Errorf("source ref is required")
	}
	targetChannelID = strings.TrimSpace(targetChannelID)
	if targetChannelID == "" {
		return domain.SourceRule{}, fmt.Errorf("target channel id is required")
	}

	sourceName := ""
	sourceType := "telegram"
	canonicalRef := sourceRef
	if s.telegramOps != nil && s.telegramOps.Enabled() {
		resolvedRef, err := s.normalizeTelegramDialogRef(ctx, sourceRef)
		if err != nil {
			return domain.SourceRule{}, err
		}
		dialog, err := s.telegramOps.JoinChat(ctx, resolvedRef)
		if err != nil {
			return domain.SourceRule{}, err
		}
		if strings.TrimSpace(dialog.Ref) != "" {
			canonicalRef = strings.TrimSpace(dialog.Ref)
		}
		sourceName = strings.TrimSpace(dialog.Title)
		if strings.TrimSpace(dialog.Type) != "" {
			sourceType = strings.TrimSpace(dialog.Type)
		}
	}

	return s.CreateMirrorRule(ctx, canonicalRef, sourceName, sourceType, targetChannelID, rewritePrompt)
}

func (s *AdminService) ListMirrorRules(ctx context.Context) ([]domain.SourceRule, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return nil, err
	}
	return s.store.ListSourceRules(ctx, workspace.ID)
}

func (s *AdminService) IngestTelegramSourceEvent(ctx context.Context, sourceChatID, sourceChatName, sourceChatType string, sourceMessageID int64, text string, imageRefs []string) (int, error) {
	return s.ProcessTelegramSourceMessage(ctx, sourceChatID, sourceChatName, sourceChatType, sourceMessageID, text, imageRefs)
}

func (s *AdminService) ProcessTelegramSourceMessage(ctx context.Context, chatID, chatName, chatType string, messageID int64, text string, imageRefs []string) (int, error) {
	if strings.TrimSpace(text) == "" && len(imageRefs) == 0 {
		return 0, nil
	}

	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return 0, err
	}

	rules, err := s.store.ListEnabledSourceRulesByChat(ctx, workspace.ID, chatID)
	if err != nil {
		return 0, err
	}
	if len(rules) == 0 {
		return 0, nil
	}

	processed := 0
	for _, rule := range rules {
		event, created, err := s.store.CreateSourceEvent(ctx, domain.SourceEvent{
			RuleID:          rule.ID,
			SourceChatID:    chatID,
			SourceMessageID: messageID,
			SourceText:      text,
			ImageRefs:       imageRefs,
			Status:          "seen",
		})
		if err != nil {
			return processed, err
		}
		if !created {
			continue
		}

		targetChannel, err := s.store.GetChannel(ctx, rule.TargetChannelID)
		if err != nil {
			_ = s.store.MarkSourceEventFailed(ctx, event.ID, err.Error())
			return processed, err
		}

		updatedRule := rule
		if strings.TrimSpace(updatedRule.SourceChatName) == "" {
			updatedRule.SourceChatName = chatName
		}
		if strings.TrimSpace(updatedRule.SourceChatType) == "" {
			updatedRule.SourceChatType = chatType
		}

		rewritten, err := s.agent.RewriteSourcePost(ctx, workspace, updatedRule, targetChannel, text, imageRefs)
		if err != nil {
			_ = s.store.MarkSourceEventFailed(ctx, event.ID, err.Error())
			return processed, err
		}
		rewritten = sanitizeMirroredPost(updatedRule, targetChannel, text, rewritten)

		post, _, err := s.store.CreateScheduledPost(ctx, domain.ScheduledPost{
			WorkspaceID: workspace.ID,
			Source:      "telegram_source_rule",
			Status:      domain.PostStatusScheduled,
			Title:       strings.TrimSpace(rewritten.Title),
			Body:        strings.TrimSpace(rewritten.Body),
			ImageURLs:   rewritten.ImageURLs,
			Metadata: map[string]any{
				"source_chat_id":    chatID,
				"source_chat_name":  chatName,
				"source_message_id": messageID,
				"mirror_rule_id":    rule.ID,
				"rewrite_metadata":  rewritten.Metadata,
			},
			ScheduledAt: s.defaultScheduleNow().Add(s.sourceRewriteDelay).UTC(),
		}, []string{targetChannel.ID})
		if err != nil {
			_ = s.store.MarkSourceEventFailed(ctx, event.ID, err.Error())
			return processed, err
		}

		if err := s.store.MarkSourceEventProcessed(ctx, event.ID, post.ID); err != nil {
			return processed, err
		}
		processed++
	}

	return processed, nil
}

func (s *AdminService) Chat(ctx context.Context, chatID, userText, lastTelegramRef string) (ChatResult, error) {
	return s.chat(ctx, chatID, userText, lastTelegramRef, nil)
}

func (s *AdminService) ChatStream(ctx context.Context, chatID, userText, lastTelegramRef string, onDelta func(string) error) (ChatResult, error) {
	return s.chat(ctx, chatID, userText, lastTelegramRef, onDelta)
}

func (s *AdminService) chat(ctx context.Context, chatID, userText, lastTelegramRef string, onDelta func(string) error) (ChatResult, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return ChatResult{}, err
	}

	channels, err := s.store.ListChannels(ctx, workspace.ID)
	if err != nil {
		return ChatResult{}, err
	}
	recentPublished, _ := s.store.ListRecentPublishedPosts(ctx, workspace.ID, 6)

	memory, err := s.getOrCreateChatMemory(ctx, chatID)
	if err != nil {
		return ChatResult{}, err
	}
	activeLastTelegramRef := firstNonEmpty(strings.TrimSpace(lastTelegramRef), strings.TrimSpace(memory.LastTelegramRef))

	if direct, handled, err := s.tryHandleMemoryIntent(ctx, chatID, userText, memory); handled || err != nil {
		return direct, err
	}

	if direct, handled, err := s.tryHandleDirectFacebookIntent(ctx, channels, userText); handled || err != nil {
		return direct, err
	}

	if direct, handled, err := s.tryHandleDirectTelegramIntent(ctx, userText, activeLastTelegramRef); handled || err != nil {
		if err == nil {
			_, _ = s.autoPersistChatMemory(ctx, chatID, userText, memory, strings.TrimSpace(direct.LastTelegramRef))
		}
		return direct, err
	}

	var promptSections []string
	promptSections = append(promptSections, strings.Join([]string{
		"You are the Telegram admin copilot for an automation service.",
		"Reply in the same language as the user, keep replies concise, and prefer using tools over explaining commands.",
		"Honor the saved long-term memory when it is relevant, but let the user's current instruction override older memory.",
		"Use tools to connect the current Telegram chat, inspect status, inspect queue, schedule posts, retry jobs, cancel posts, and operate Telegram through the linked Telethon session when available.",
		"The workspace may already have Facebook Pages connected as publishing targets. Do not claim you cannot access Facebook Pages until you inspect configured channels first.",
		"If the user asks to post to a specific Facebook Page, call list_channels first, find the matching configured destination, then call schedule_post_to_channels with only that target.",
		"If the user asks to post to Facebook without naming a Page, inspect configured channels first and choose only one clearly suitable Facebook destination instead of all channels.",
		"If the user asks about recent posts on a configured Facebook Page, call list_facebook_page_posts for that page.",
		"If the user asks to comment on a configured Facebook Page post, inspect channels first, list recent posts if needed, then call comment_facebook_post with the chosen page and comment text.",
		"If the user asks to track a public Facebook Page and repost new posts into a configured destination, inspect channels first and call create_facebook_source_rule.",
		"If the user asks about destination tone, brand voice, CTA, banned words, or auto comment rules, use brand profile tools instead of guessing.",
		"If the user asks for A/B copy or wants two versions with a best choice, call generate_ab_post_options.",
		"If the user asks to publish the chosen A/B winner, call create_post_from_content with the selected variant and exact destination ids.",
		"If the user asks to hunt hot topics, find trending content ideas, or propose daily topics, call hunt_hot_topics before writing.",
		"If a configured destination title matches a Facebook Page name, treat it as a Facebook target and do not send that title into Telegram resolve, join, latest, or search tools.",
		"Use skill management tools when the user wants to list installable system skills, install a skill into the project, or create a new project skill.",
		"If native tool calls are unavailable, request exactly one tool by returning JSON: {\"tool_name\":\"...\",\"arguments\":{...}}.",
		"If the user asks to set up this Telegram chat, call connect_current_telegram_chat.",
		"If the user asks to find channels, search messages, join channels, leave channels/groups, or inspect latest posts, use Telegram operator tools when available.",
		"If the user names a Telegram group/channel by display title instead of @username, search the linked dialogs and resolve it before acting.",
		"If the user asks whether the account is already in a channel/group, check membership from current dialogs instead of treating resolve as joined.",
		"If the user asks to read latest messages from a public @username or t.me link, join it first if needed, then read messages.",
		"If the user asks to track, watch, or follow a Telegram source and automatically repost new posts into a configured destination, inspect channels first and call create_source_rule_to_channel.",
		"If the user asks for latest web content, trends, news, or ideas for posts, use web search tools when available before composing the answer or scheduling a post.",
		"After web search returns promising links, fetch at least one article before making claims about article details.",
		"If a search result already points to an article page, call fetch_web_article on that URL before your final reply.",
		"If a web tool returns an object with an error field, try another result or fall back to clearly labeled search-result summary instead of failing the whole task.",
		"If the user mentions NotebookLM, notebooks, grounded private knowledge, or asks to research from their own notebook sources, use NotebookLM tools when available.",
		"If NotebookLM is not authenticated or has no notebooks yet, explain that clearly and guide the user to authenticate or add/select a notebook instead of pretending the feature is unavailable.",
		"Use NotebookLM for grounded answers from the user's notebooks, and use web search for public internet research.",
		"If the user wants a post, caption, rewrite, Facebook copy, or Telegram post grounded in NotebookLM, first extract key facts from NotebookLM and then turn those facts into platform-native copy.",
		"When the same NotebookLM topic continues across follow-up turns, prefer reusing the current notebook and session context unless the user clearly switches topics.",
		"If the user asks follow-up questions like 'group nay', 'kenh do', 'bai moi nhat', reuse the last Telegram ref from context instead of the current private chat id.",
		"If the user asks to create or schedule content, call schedule_post with the user's request as the brief.",
		"If the user asks what is configured or pending, call status or queue tools.",
		"If a required identifier is missing for retry/cancel, ask for it clearly.",
	}, "\n"))
	if s.agent != nil {
		agentsGuide, systemSkillBlock, userSkillBlock := s.agent.PromptSkillInstructions(userText)
		if strings.TrimSpace(agentsGuide) != "" {
			promptSections = append(promptSections, "AGENTS.md guidance:\n"+strings.TrimSpace(agentsGuide))
		}
		if strings.TrimSpace(systemSkillBlock) != "" {
			promptSections = append(promptSections, systemSkillBlock)
		}
		if strings.TrimSpace(userSkillBlock) != "" {
			promptSections = append(promptSections, userSkillBlock)
		}
	}
	systemPrompt := strings.Join(promptSections, "\n\n")
	userPrompt := userText
	if memorySummary := renderChatMemory(memory); memorySummary != "" || strings.TrimSpace(activeLastTelegramRef) != "" {
		var sections []string
		if configuredSummary := renderConfiguredChannelSummary(channels); configuredSummary != "" {
			sections = append(sections, "Configured destinations:\n"+configuredSummary)
		}
		if recentSummary := renderRecentPublishedSummary(recentPublished); recentSummary != "" {
			sections = append(sections, "Recent published posts:\n"+recentSummary)
		}
		if memorySummary != "" {
			sections = append(sections, "Long-term memory:\n"+memorySummary)
		}
		if strings.TrimSpace(activeLastTelegramRef) != "" {
			sections = append(sections, "Last Telegram ref context: "+strings.TrimSpace(activeLastTelegramRef))
		}
		sections = append(sections, "User request: "+userText)
		userPrompt = strings.Join(sections, "\n\n")
	} else if configuredSummary := renderConfiguredChannelSummary(channels); configuredSummary != "" {
		userPrompt = "Configured destinations:\n" + configuredSummary
		if recentSummary := renderRecentPublishedSummary(recentPublished); recentSummary != "" {
			userPrompt += "\n\nRecent published posts:\n" + recentSummary
		}
		userPrompt += "\n\nUser request: " + userText
	}

	toolSpecs := []agent.ToolSpec{
		{
			Name:        "get_workspace_status",
			Description: "Get workspace timezone, channels, and pending jobs summary.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_channels",
			Description: "List configured channels.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "connect_current_telegram_chat",
			Description: "Connect the current Telegram chat as a Telegram publishing target.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Friendly channel name to save.",
					},
				},
			},
		},
		{
			Name:        "schedule_post",
			Description: "Ask the publishing agent to create and schedule a post.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"brief": map[string]any{
						"type":        "string",
						"description": "The full content request from the user.",
					},
				},
				"required": []string{"brief"},
			},
		},
		{
			Name:        "schedule_post_to_channels",
			Description: "Create and schedule a post for one or more specific configured destination channels or pages.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"brief": map[string]any{
						"type":        "string",
						"description": "The full content request from the user.",
					},
					"target_channel_ids": map[string]any{
						"type":        "array",
						"description": "Exact configured channel ids that should receive the post.",
						"items": map[string]any{
							"type": "string",
						},
					},
					"publish_now": map[string]any{
						"type":        "boolean",
						"description": "When true, schedule the post for immediate publishing.",
					},
				},
				"required": []string{"brief", "target_channel_ids"},
			},
		},
		{
			Name:        "create_source_rule_to_channel",
			Description: "Create or update a Telegram source tracking rule that rewrites new posts into one specific configured destination channel or page.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source_ref": map[string]any{
						"type":        "string",
						"description": "Telegram source ref such as @username or t.me link.",
					},
					"target_channel_id": map[string]any{
						"type":        "string",
						"description": "Exact configured destination channel id.",
					},
					"rewrite_prompt": map[string]any{
						"type":        "string",
						"description": "Optional rewrite style instruction for mirrored posts.",
					},
				},
				"required": []string{"source_ref", "target_channel_id"},
			},
		},
		{
			Name:        "create_facebook_source_rule",
			Description: "Create or update a public Facebook Page source tracking rule that rewrites new posts into one configured destination.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source_page_ref": map[string]any{
						"type":        "string",
						"description": "Public Facebook Page id, username, or graph ref.",
					},
					"target_channel_id": map[string]any{
						"type":        "string",
						"description": "Exact configured destination channel id.",
					},
					"rewrite_prompt": map[string]any{
						"type": "string",
					},
					"poll_interval_seconds": map[string]any{
						"type": "integer",
					},
				},
				"required": []string{"source_page_ref", "target_channel_id"},
			},
		},
		{
			Name:        "list_facebook_source_rules",
			Description: "List configured Facebook source tracking rules.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_facebook_page_posts",
			Description: "List recent posts for one configured Facebook Page destination.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel_id": map[string]any{
						"type":        "string",
						"description": "Configured facebook_page channel id.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum posts to return.",
					},
				},
				"required": []string{"channel_id"},
			},
		},
		{
			Name:        "comment_facebook_post",
			Description: "Comment on a configured Facebook Page post. If post_id is omitted, comment on the latest recent post.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel_id": map[string]any{
						"type":        "string",
						"description": "Configured facebook_page channel id.",
					},
					"post_id": map[string]any{
						"type":        "string",
						"description": "Specific Facebook post id. Optional.",
					},
					"message": map[string]any{
						"type":        "string",
						"description": "The comment text to publish.",
					},
				},
				"required": []string{"channel_id", "message"},
			},
		},
		{
			Name:        "get_brand_profile",
			Description: "Get the brand profile for one configured destination channel.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel_id": map[string]any{
						"type": "string",
					},
				},
				"required": []string{"channel_id"},
			},
		},
		{
			Name:        "set_brand_profile",
			Description: "Set tone, style, CTA, banned words, and auto comment for one configured destination channel.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel_id": map[string]any{"type": "string"},
					"tone":       map[string]any{"type": "string"},
					"style":      map[string]any{"type": "string"},
					"cta":        map[string]any{"type": "string"},
					"banned_words": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "string",
						},
					},
					"comment_auto_reply": map[string]any{"type": "string"},
				},
				"required": []string{"channel_id"},
			},
		},
		{
			Name:        "generate_ab_post_options",
			Description: "Generate variant A and B for a brief, choose the best one, and return the winner.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"brief": map[string]any{"type": "string"},
					"target_channel_ids": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
				},
				"required": []string{"brief", "target_channel_ids"},
			},
		},
		{
			Name:        "create_post_from_content",
			Description: "Create a scheduled post directly from already-written content for exact destinations.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{"type": "string"},
					"body":  map[string]any{"type": "string"},
					"image_urls": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"target_channel_ids": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"publish_now": map[string]any{"type": "boolean"},
				},
				"required": []string{"body", "target_channel_ids"},
			},
		},
		{
			Name:        "hunt_hot_topics",
			Description: "Search the web for hot topics and return post idea candidates.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string"},
					"count": map[string]any{"type": "integer"},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "create_mirror_rule",
			Description: "Create or update a Telegram mirror rule from a source chat to a target Telegram channel.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source_chat_id": map[string]any{
						"type":        "string",
						"description": "Telegram source chat id.",
					},
					"target_channel_id": map[string]any{
						"type":        "string",
						"description": "Configured target Telegram channel id. If omitted, use the current chat.",
					},
					"rewrite_prompt": map[string]any{
						"type":        "string",
						"description": "Optional rewrite style instruction.",
					},
				},
				"required": []string{"source_chat_id"},
			},
		},
		{
			Name:        "list_mirror_rules",
			Description: "List configured Telegram mirror rules.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_queue",
			Description: "List scheduled posts in the queue.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum items to return.",
					},
				},
			},
		},
		{
			Name:        "retry_job",
			Description: "Retry a failed or pending job by job id.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id": map[string]any{
						"type":        "string",
						"description": "Publish job id.",
					},
				},
				"required": []string{"job_id"},
			},
		},
		{
			Name:        "cancel_post",
			Description: "Cancel a scheduled post by post id.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"post_id": map[string]any{
						"type":        "string",
						"description": "Scheduled post id.",
					},
				},
				"required": []string{"post_id"},
			},
		},
		{
			Name:        "list_system_skills",
			Description: "List system skills available to install into the project agent.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "install_system_skill",
			Description: "Install one system skill into the project skills directory and reload agent skills.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Exact or close system skill name.",
					},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "create_project_skill",
			Description: "Create a new project skill folder with SKILL.md and reload agent skills.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type": "string",
					},
					"description": map[string]any{
						"type": "string",
					},
					"instructions": map[string]any{
						"type": "string",
					},
				},
				"required": []string{"name", "description", "instructions"},
			},
		},
	}

	if s.telegramOps != nil && s.telegramOps.Enabled() {
		toolSpecs = append(toolSpecs,
			agent.ToolSpec{
				Name:        "list_telegram_dialogs",
				Description: "List Telegram dialogs available through the linked Telethon session.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"limit": map[string]any{
							"type": "integer",
						},
					},
				},
			},
			agent.ToolSpec{
				Name:        "resolve_telegram_chat",
				Description: "Resolve a Telegram public ref like @username, t.me link, or numeric id.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"ref"},
				},
			},
			agent.ToolSpec{
				Name:        "check_telegram_membership",
				Description: "Check whether the linked Telethon session is already in a Telegram channel/group.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"ref"},
				},
			},
			agent.ToolSpec{
				Name:        "join_telegram_chat",
				Description: "Join a Telegram public channel/group via the linked Telethon session.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"ref"},
				},
			},
			agent.ToolSpec{
				Name:        "leave_telegram_chat",
				Description: "Leave a Telegram channel/group via the linked Telethon session.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"ref"},
				},
			},
			agent.ToolSpec{
				Name:        "get_latest_telegram_messages",
				Description: "Read the latest messages from a Telegram source through the Telethon session.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
						"limit": map[string]any{
							"type": "integer",
						},
					},
					"required": []string{"ref"},
				},
			},
			agent.ToolSpec{
				Name:        "search_telegram_messages",
				Description: "Search messages in a Telegram chat through the Telethon session.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ref": map[string]any{
							"type": "string",
						},
						"query": map[string]any{
							"type": "string",
						},
						"limit": map[string]any{
							"type": "integer",
						},
					},
					"required": []string{"ref", "query"},
				},
			},
		)
	}
	if s.webSearch != nil && s.webSearch.Enabled() {
		toolSpecs = append(toolSpecs,
			agent.ToolSpec{
				Name:        "search_web_content",
				Description: "Search the live web or news for recent content ideas and summaries.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type": "string",
						},
						"mode": map[string]any{
							"type":        "string",
							"description": "Use 'web' or 'news'.",
						},
						"limit": map[string]any{
							"type": "integer",
						},
					},
					"required": []string{"query"},
				},
			},
			agent.ToolSpec{
				Name:        "fetch_web_article",
				Description: "Open a web article URL and extract the readable article content.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"url"},
				},
			},
		)
	}
	if s.notebookLM != nil && s.notebookLM.Enabled() {
		notebookLMTools, err := s.notebookLM.ListTools(ctx)
		if err == nil {
			for _, tool := range notebookLMTools {
				toolSpecs = append(toolSpecs, agent.ToolSpec{
					Name:        notebookLMToolName(tool.Name),
					Description: "NotebookLM MCP: " + strings.TrimSpace(tool.Description),
					Parameters:  notebookLMToolSchema(tool.InputSchema),
				})
			}
		}
	}

	activeTelegramRef := strings.TrimSpace(activeLastTelegramRef)
	response, _, err := s.agent.RunToolChatStream(ctx, systemPrompt, userPrompt, toolSpecs, func(invocation agent.ToolInvocation) (string, error) {
		switch invocation.Name {
		case "get_workspace_status":
			workspace, channels, jobs, err := s.WorkspaceStatus(ctx)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"workspace": map[string]any{
					"name":                  workspace.Name,
					"timezone":              workspace.Timezone,
					"auto_schedule_enabled": workspace.AutoScheduleEnabled,
				},
				"channels":     channels,
				"pending_jobs": jobs,
			})
			return string(payload), err
		case "list_channels":
			payload, err := json.Marshal(channels)
			return string(payload), err
		case "connect_current_telegram_chat":
			var args struct {
				Name string `json:"name"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			channel, err := s.EnsureTelegramChatConnected(ctx, chatID, args.Name)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(channel)
			return string(payload), err
		case "schedule_post":
			var args struct {
				Brief string `json:"brief"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			post, jobs, err := s.ScheduleBrief(ctx, args.Brief)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"post": post,
				"jobs": jobs,
			})
			return string(payload), err
		case "schedule_post_to_channels":
			var args struct {
				Brief            string   `json:"brief"`
				TargetChannelIDs []string `json:"target_channel_ids"`
				PublishNow       bool     `json:"publish_now"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Brief) == "" {
				return "", fmt.Errorf("brief is required")
			}
			if len(args.TargetChannelIDs) == 0 {
				return "", fmt.Errorf("target_channel_ids is required")
			}
			var (
				post domain.ScheduledPost
				jobs []domain.PublishJob
				err  error
			)
			if args.PublishNow {
				post, jobs, err = s.ScheduleBriefNowToChannels(ctx, args.Brief, args.TargetChannelIDs)
			} else {
				post, jobs, err = s.scheduleBrief(ctx, args.Brief, args.TargetChannelIDs, false)
			}
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"post": post,
				"jobs": jobs,
			})
			return string(payload), err
		case "create_source_rule_to_channel":
			var args struct {
				SourceRef       string `json:"source_ref"`
				TargetChannelID string `json:"target_channel_id"`
				RewritePrompt   string `json:"rewrite_prompt"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			rule, err := s.CreateSourceRuleToChannel(ctx, strings.TrimSpace(args.SourceRef), strings.TrimSpace(args.TargetChannelID), strings.TrimSpace(args.RewritePrompt))
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(rule)
			return string(payload), err
		case "create_facebook_source_rule":
			var args struct {
				SourcePageRef       string `json:"source_page_ref"`
				TargetChannelID     string `json:"target_channel_id"`
				RewritePrompt       string `json:"rewrite_prompt"`
				PollIntervalSeconds int    `json:"poll_interval_seconds"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			rule, err := s.CreateFacebookSourceRuleToChannel(ctx, strings.TrimSpace(args.SourcePageRef), strings.TrimSpace(args.TargetChannelID), strings.TrimSpace(args.RewritePrompt), args.PollIntervalSeconds)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(rule)
			return string(payload), err
		case "list_facebook_source_rules":
			rules, err := s.ListFacebookSourceRules(ctx)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(rules)
			return string(payload), err
		case "list_facebook_page_posts":
			var args struct {
				ChannelID string `json:"channel_id"`
				Limit     int    `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			posts, err := s.ListFacebookPagePosts(ctx, strings.TrimSpace(args.ChannelID), args.Limit)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(posts)
			return string(payload), err
		case "comment_facebook_post":
			var args struct {
				ChannelID string `json:"channel_id"`
				PostID    string `json:"post_id"`
				Message   string `json:"message"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			post, comment, err := s.CommentFacebookPagePost(ctx, strings.TrimSpace(args.ChannelID), strings.TrimSpace(args.PostID), strings.TrimSpace(args.Message))
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"post":    post,
				"comment": comment,
			})
			return string(payload), err
		case "get_brand_profile":
			var args struct {
				ChannelID string `json:"channel_id"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			channel, profile, err := s.GetChannelBrandProfile(ctx, strings.TrimSpace(args.ChannelID))
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"channel": channel,
				"profile": profile,
			})
			return string(payload), err
		case "set_brand_profile":
			var args struct {
				ChannelID        string   `json:"channel_id"`
				Tone             string   `json:"tone"`
				Style            string   `json:"style"`
				CTA              string   `json:"cta"`
				BannedWords      []string `json:"banned_words"`
				CommentAutoReply string   `json:"comment_auto_reply"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			channel, profile, err := s.SetChannelBrandProfile(ctx, strings.TrimSpace(args.ChannelID), BrandProfile{
				Tone:             strings.TrimSpace(args.Tone),
				Style:            strings.TrimSpace(args.Style),
				CTA:              strings.TrimSpace(args.CTA),
				BannedWords:      args.BannedWords,
				CommentAutoReply: strings.TrimSpace(args.CommentAutoReply),
			})
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"channel": channel,
				"profile": profile,
			})
			return string(payload), err
		case "generate_ab_post_options":
			var args struct {
				Brief            string   `json:"brief"`
				TargetChannelIDs []string `json:"target_channel_ids"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			result, targets, err := s.GenerateABPostOptions(ctx, strings.TrimSpace(args.Brief), args.TargetChannelIDs)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"targets": targets,
				"result":  result,
			})
			return string(payload), err
		case "create_post_from_content":
			var args struct {
				Title            string         `json:"title"`
				Body             string         `json:"body"`
				ImageURLs        []string       `json:"image_urls"`
				TargetChannelIDs []string       `json:"target_channel_ids"`
				PublishNow       bool           `json:"publish_now"`
				Metadata         map[string]any `json:"metadata"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			post, jobs, err := s.CreatePostFromContent(ctx, strings.TrimSpace(args.Title), strings.TrimSpace(args.Body), args.ImageURLs, args.TargetChannelIDs, args.PublishNow, args.Metadata)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"post": post,
				"jobs": jobs,
			})
			return string(payload), err
		case "hunt_hot_topics":
			var args struct {
				Query string `json:"query"`
				Count int    `json:"count"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			ideas, results, articles, err := s.HuntHotTopics(ctx, strings.TrimSpace(args.Query), args.Count)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(map[string]any{
				"ideas":    ideas,
				"results":  results,
				"articles": articles,
			})
			return string(payload), err
		case "create_mirror_rule":
			var args struct {
				SourceChatID    string `json:"source_chat_id"`
				TargetChannelID string `json:"target_channel_id"`
				RewritePrompt   string `json:"rewrite_prompt"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.SourceChatID) == "" {
				args.SourceChatID = activeTelegramRef
			}
			targetChannelID := strings.TrimSpace(args.TargetChannelID)
			if targetChannelID == "" {
				currentChannel, err := s.EnsureTelegramChatConnected(ctx, chatID, "")
				if err != nil {
					return "", err
				}
				targetChannelID = currentChannel.ID
			}
			rule, err := s.CreateMirrorRule(ctx, strings.TrimSpace(args.SourceChatID), "", "telegram", targetChannelID, strings.TrimSpace(args.RewritePrompt))
			if err != nil {
				return "", err
			}
			activeTelegramRef = strings.TrimSpace(rule.SourceChatID)
			payload, err := json.Marshal(rule)
			return string(payload), err
		case "list_mirror_rules":
			rules, err := s.ListMirrorRules(ctx)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(rules)
			return string(payload), err
		case "list_queue":
			var args struct {
				Limit int `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if args.Limit <= 0 {
				args.Limit = 10
			}
			posts, err := s.Queue(ctx, args.Limit)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(posts)
			return string(payload), err
		case "retry_job":
			var args struct {
				JobID string `json:"job_id"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if args.JobID == "" {
				return "", fmt.Errorf("job_id is required")
			}
			if err := s.RetryJob(ctx, args.JobID); err != nil {
				return "", err
			}
			return `{"status":"retry_queued"}`, nil
		case "cancel_post":
			var args struct {
				PostID string `json:"post_id"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if args.PostID == "" {
				return "", fmt.Errorf("post_id is required")
			}
			if err := s.CancelPost(ctx, args.PostID); err != nil {
				return "", err
			}
			return `{"status":"post_canceled"}`, nil
		case "list_system_skills":
			skills, err := s.ListSystemSkills(ctx)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(skills)
			return string(payload), err
		case "install_system_skill":
			var args struct {
				Name string `json:"name"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			skillInfo, err := s.InstallSystemSkill(ctx, args.Name)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(skillInfo)
			return string(payload), err
		case "create_project_skill":
			var args struct {
				Name         string `json:"name"`
				Description  string `json:"description"`
				Instructions string `json:"instructions"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			skillInfo, err := s.CreateProjectSkill(ctx, args.Name, args.Description, args.Instructions)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(skillInfo)
			return string(payload), err
		case "list_telegram_dialogs":
			var args struct {
				Limit int `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if args.Limit <= 0 {
				args.Limit = 20
			}
			dialogs, err := s.telegramOps.ListDialogs(ctx, args.Limit)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(dialogs)
			return string(payload), err
		case "resolve_telegram_chat":
			var args struct {
				Ref string `json:"ref"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			resolvedRef, err := s.normalizeTelegramDialogRef(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			dialog, err := s.telegramOps.ResolveChat(ctx, resolvedRef)
			if err != nil {
				return "", err
			}
			activeTelegramRef = dialog.Ref
			payload, err := json.Marshal(dialog)
			return string(payload), err
		case "check_telegram_membership":
			var args struct {
				Ref string `json:"ref"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			status, err := s.checkTelegramMembership(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			if dialog, ok := status["dialog"].(telegramops.Dialog); ok {
				activeTelegramRef = dialog.Ref
			}
			payload, err := json.Marshal(status)
			return string(payload), err
		case "join_telegram_chat":
			var args struct {
				Ref string `json:"ref"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			resolvedRef, err := s.normalizeTelegramDialogRef(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			dialog, err := s.telegramOps.JoinChat(ctx, resolvedRef)
			if err != nil {
				return "", err
			}
			activeTelegramRef = dialog.Ref
			payload, err := json.Marshal(dialog)
			return string(payload), err
		case "leave_telegram_chat":
			var args struct {
				Ref string `json:"ref"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			resolvedRef, err := s.normalizeTelegramDialogRef(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			dialog, err := s.telegramOps.LeaveChat(ctx, resolvedRef)
			if err != nil {
				return "", err
			}
			activeTelegramRef = dialog.Ref
			payload, err := json.Marshal(dialog)
			return string(payload), err
		case "get_latest_telegram_messages":
			var args struct {
				Ref   string `json:"ref"`
				Limit int    `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			if args.Limit <= 0 {
				args.Limit = 5
			}
			resolvedRef, err := s.ensureTelegramDialogJoined(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			messages, err := s.telegramOps.GetLatestMessages(ctx, resolvedRef, args.Limit)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(messages)
			return string(payload), err
		case "search_telegram_messages":
			var args struct {
				Ref   string `json:"ref"`
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Ref) == "" {
				args.Ref = activeTelegramRef
			}
			if args.Limit <= 0 {
				args.Limit = 10
			}
			resolvedRef, err := s.normalizeTelegramDialogRef(ctx, strings.TrimSpace(args.Ref))
			if err != nil {
				return "", err
			}
			messages, err := s.telegramOps.SearchMessages(ctx, resolvedRef, strings.TrimSpace(args.Query), args.Limit)
			if err != nil {
				return "", err
			}
			payload, err := json.Marshal(messages)
			return string(payload), err
		case "search_web_content":
			var args struct {
				Query string `json:"query"`
				Mode  string `json:"mode"`
				Limit int    `json:"limit"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			if strings.TrimSpace(args.Mode) == "" {
				args.Mode = "news"
			}
			results, err := s.webSearch.Search(ctx, strings.TrimSpace(args.Query), strings.TrimSpace(args.Mode), args.Limit)
			if err != nil {
				payload, marshalErr := json.Marshal(map[string]any{
					"error": err.Error(),
				})
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			payload, err := json.Marshal(results)
			return string(payload), err
		case "fetch_web_article":
			var args struct {
				URL string `json:"url"`
			}
			if err := decodeToolArgs(invocation.Arguments, &args); err != nil {
				return "", err
			}
			article, err := s.webSearch.FetchArticle(ctx, strings.TrimSpace(args.URL))
			if err != nil {
				payload, marshalErr := json.Marshal(map[string]any{
					"url":   strings.TrimSpace(args.URL),
					"error": err.Error(),
				})
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			payload, err := json.Marshal(article)
			return string(payload), err
		default:
			if s.notebookLM != nil && s.notebookLM.Enabled() && strings.HasPrefix(invocation.Name, "notebooklm_") {
				args, err := decodeToolArgsMap(invocation.Arguments)
				if err != nil {
					return "", err
				}
				result, err := s.executeNotebookLMTool(ctx, chatID, userText, &memory, strings.TrimPrefix(invocation.Name, "notebooklm_"), args)
				if err != nil {
					return "", err
				}
				if len(result.JSON) > 0 {
					return string(result.JSON), nil
				}
				payload, marshalErr := json.Marshal(map[string]any{
					"text": result.Text,
				})
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			return "", fmt.Errorf("unsupported tool: %s", invocation.Name)
		}
	}, agent.RunToolChatOptions{OnFinalDelta: onDelta})
	if err != nil {
		return ChatResult{}, err
	}
	_, _ = s.autoPersistChatMemory(ctx, chatID, userText, memory, strings.TrimSpace(activeTelegramRef))
	return ChatResult{Reply: response, LastTelegramRef: activeTelegramRef}, nil
}

func decodeToolArgs(raw string, dst any) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), dst)
}

func decodeToolArgsMap(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, err
	}
	if payload == nil {
		payload = map[string]any{}
	}
	return payload, nil
}

func notebookLMToolName(name string) string {
	return "notebooklm_" + strings.TrimSpace(name)
}

func notebookLMToolSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}
	return schema
}

func (s *AdminService) executeNotebookLMTool(ctx context.Context, chatID, userText string, memory *domain.ChatMemory, toolName string, args map[string]any) (notebooklmops.ToolResult, error) {
	if args == nil {
		args = map[string]any{}
	}

	switch strings.TrimSpace(toolName) {
	case "ask_question":
		preparedArgs, notebookContext, reusedSession, err := s.prepareNotebookLMAskArgs(ctx, *memory, userText, args)
		if err != nil {
			return notebooklmops.ToolResult{}, err
		}
		result, err := s.notebookLM.CallTool(ctx, toolName, preparedArgs)
		if err != nil && reusedSession {
			preparedArgs = cloneToolArgs(preparedArgs)
			delete(preparedArgs, "session_id")
			s.clearNotebookSession(memory, notebookContext.key)
			result, err = s.notebookLM.CallTool(ctx, toolName, preparedArgs)
		}
		if err != nil {
			return notebooklmops.ToolResult{}, err
		}
		result = cleanNotebookLMToolResult(toolName, result)
		if friendly := notebookLMFriendlyFailureText(result); friendly != "" {
			result.Text = friendly
		}
		if updated, memErr := s.updateChatMemory(ctx, chatID, func(target *domain.ChatMemory) {
			s.applyNotebookLMResultToMemory(target, userText, toolName, preparedArgs, notebookContext, result)
		}); memErr == nil {
			*memory = updated
		}
		return result, nil
	default:
		result, err := s.notebookLM.CallTool(ctx, toolName, args)
		if err != nil {
			return notebooklmops.ToolResult{}, err
		}
		result = cleanNotebookLMToolResult(toolName, result)
		if friendly := notebookLMFriendlyFailureText(result); friendly != "" {
			result.Text = friendly
		}
		if updated, memErr := s.updateChatMemory(ctx, chatID, func(target *domain.ChatMemory) {
			s.applyNotebookLMResultToMemory(target, userText, toolName, args, notebookContextFromArgs(args), result)
		}); memErr == nil {
			*memory = updated
		}
		return result, nil
	}
}

type notebookContext struct {
	id   string
	name string
	url  string
	key  string
}

func (s *AdminService) prepareNotebookLMAskArgs(ctx context.Context, memory domain.ChatMemory, userText string, args map[string]any) (map[string]any, notebookContext, bool, error) {
	prepared := cloneToolArgs(args)
	ctxInfo := notebookContextFromArgs(prepared)

	if ctxInfo.id == "" && ctxInfo.url == "" {
		ctxInfo = notebookContextFromMemory(memory)
		if ctxInfo.id != "" {
			prepared["notebook_id"] = ctxInfo.id
		} else if ctxInfo.url != "" {
			prepared["notebook_url"] = ctxInfo.url
		}
	}
	if ctxInfo.id == "" && ctxInfo.url == "" {
		auto, err := s.autoMatchNotebook(ctx, userText)
		if err == nil && (auto.id != "" || auto.url != "") {
			ctxInfo = auto
			if ctxInfo.id != "" {
				prepared["notebook_id"] = ctxInfo.id
			} else if ctxInfo.url != "" {
				prepared["notebook_url"] = ctxInfo.url
			}
		}
	}
	if ctxInfo.key == "" {
		ctxInfo = notebookContextFromArgs(prepared)
	}

	reusedSession := false
	if strings.TrimSpace(stringArg(prepared["session_id"])) == "" && ctxInfo.key != "" {
		if sessionID := notebookSessionID(memory, ctxInfo.key); sessionID != "" {
			prepared["session_id"] = sessionID
			reusedSession = true
		}
	}

	question := strings.TrimSpace(stringArg(prepared["question"]))
	if question != "" && wantsNotebookToWritingWorkflow(userText) {
		if !strings.Contains(strings.ToLower(question), "do not write a social post yet") {
			prepared["question"] = question + " Return only grounded facts, concise key points, and any constraints or caveats. Do not write a social post yet."
		}
	}
	return prepared, ctxInfo, reusedSession, nil
}

func cloneToolArgs(args map[string]any) map[string]any {
	if len(args) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	return out
}

func stringArg(value any) string {
	return strings.TrimSpace(fmt.Sprint(value))
}

func notebookContextFromArgs(args map[string]any) notebookContext {
	ctx := notebookContext{
		id:   strings.TrimSpace(stringArg(args["notebook_id"])),
		url:  strings.TrimSpace(stringArg(args["notebook_url"])),
		name: strings.TrimSpace(stringArg(args["notebook_name"])),
	}
	if ctx.id != "" {
		ctx.key = "id:" + ctx.id
	} else if ctx.url != "" {
		ctx.key = "url:" + ctx.url
	}
	return ctx
}

func notebookContextFromMemory(memory domain.ChatMemory) notebookContext {
	prefs := notebookPreferenceMap(memory)
	ctx := notebookContext{
		id:   prefString(prefs, "active_notebook_id"),
		name: prefString(prefs, "active_notebook_name"),
		url:  prefString(prefs, "active_notebook_url"),
	}
	if ctx.id == "" {
		ctx.id = prefString(prefs, "default_notebook_id")
	}
	if ctx.name == "" {
		ctx.name = prefString(prefs, "default_notebook_name")
	}
	if ctx.url == "" {
		ctx.url = prefString(prefs, "default_notebook_url")
	}
	if ctx.id != "" {
		ctx.key = "id:" + ctx.id
	} else if ctx.url != "" {
		ctx.key = "url:" + ctx.url
	}
	return ctx
}

func (s *AdminService) autoMatchNotebook(ctx context.Context, userText string) (notebookContext, error) {
	result, err := s.notebookLM.CallTool(ctx, "list_notebooks", map[string]any{})
	if err != nil {
		return notebookContext{}, err
	}
	items := extractNotebookList(result)
	query := normalizeNotebookQuery(userText)
	bestScore := 0
	best := notebookContext{}
	for _, item := range items {
		score := notebookMatchScore(query, item)
		if score > bestScore {
			bestScore = score
			best = item
		}
	}
	if bestScore < 40 {
		return notebookContext{}, nil
	}
	return best, nil
}

func extractNotebookList(result notebooklmops.ToolResult) []notebookContext {
	if len(result.JSON) == 0 {
		return nil
	}
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Notebooks []map[string]any `json:"notebooks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(result.JSON, &payload); err != nil {
		return nil
	}
	out := make([]notebookContext, 0, len(payload.Data.Notebooks))
	for _, item := range payload.Data.Notebooks {
		ctx := notebookContext{
			id:   strings.TrimSpace(fmt.Sprint(item["id"])),
			name: strings.TrimSpace(fmt.Sprint(item["name"])),
			url:  strings.TrimSpace(fmt.Sprint(item["url"])),
		}
		if ctx.id != "" {
			ctx.key = "id:" + ctx.id
		} else if ctx.url != "" {
			ctx.key = "url:" + ctx.url
		}
		if ctx.key != "" {
			out = append(out, ctx)
		}
	}
	return out
}

func normalizeNotebookQuery(value string) string {
	normalized := normalizeUserText(value)
	normalized = strings.NewReplacer("_", " ", "-", " ", "\n", " ", "\r", " ", "\t", " ").Replace(normalized)
	return strings.Join(strings.Fields(normalized), " ")
}

func notebookQueryTokens(query string) []string {
	stopwords := map[string]struct{}{
		"notebook": {}, "notebooklm": {}, "telegram": {}, "facebook": {}, "dang": {}, "viet": {}, "bai": {},
	}
	seen := map[string]struct{}{}
	var out []string
	for _, token := range strings.Fields(query) {
		if len(token) < 5 {
			continue
		}
		if _, ok := stopwords[token]; ok {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

func notebookMatchScore(query string, ctx notebookContext) int {
	if query == "" {
		return 0
	}
	score := 0
	candidates := []string{
		normalizeNotebookQuery(ctx.id),
		normalizeNotebookQuery(ctx.name),
		normalizeNotebookQuery(ctx.url),
	}
	for _, candidate := range candidates {
		switch {
		case candidate == "":
		case candidate == query:
			score += 120
		case strings.Contains(candidate, query):
			score += 90
		case strings.Contains(query, candidate):
			score += 70
		default:
			matches := 0
			for _, token := range notebookQueryTokens(query) {
				if strings.Contains(candidate, token) {
					matches++
				}
			}
			score += matches * 20
		}
	}
	return score
}

func cleanNotebookLMToolResult(toolName string, result notebooklmops.ToolResult) notebooklmops.ToolResult {
	if len(result.JSON) == 0 {
		result.Text = cleanupNotebookLMAnswer(result.Text)
		return result
	}
	var payload map[string]any
	if err := json.Unmarshal(result.JSON, &payload); err != nil {
		result.Text = cleanupNotebookLMAnswer(result.Text)
		return result
	}
	if data, ok := payload["data"].(map[string]any); ok {
		if answer, ok := data["answer"].(string); ok {
			data["answer"] = cleanupNotebookLMAnswer(answer)
		}
	}
	if errText, ok := payload["error"].(string); ok {
		payload["error"] = normalizeNotebookLMError(toolName, errText)
	}
	if formatted, err := json.Marshal(payload); err == nil {
		result.JSON = formatted
		var pretty any
		if err := json.Unmarshal(formatted, &pretty); err == nil {
			if prettyText, err := json.MarshalIndent(pretty, "", "  "); err == nil {
				result.Text = string(prettyText)
			}
		}
	}
	result.Text = cleanupNotebookLMAnswer(result.Text)
	return result
}

func normalizeNotebookLMError(toolName, value string) string {
	cleaned := cleanupNotebookLMAnswer(value)
	lower := strings.ToLower(cleaned)
	if strings.TrimSpace(toolName) == "ask_question" &&
		strings.Contains(lower, "query-box-input") &&
		strings.Contains(lower, "cdk-overlay-backdrop") {
		return "NotebookLM dang mo hop 'Them nguon' va chan o hoi dap. Kha nang cao notebook nay chua co source tai lieu hoac dang o trang them nguon. Hay mo notebook, them it nhat mot source, roi hoi lai."
	}
	return cleaned
}

func notebookLMFriendlyFailureText(result notebooklmops.ToolResult) string {
	if len(result.JSON) == 0 {
		return ""
	}
	var payload struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(result.JSON, &payload); err != nil {
		return ""
	}
	if payload.Success {
		return ""
	}
	errText := strings.TrimSpace(payload.Error)
	if strings.Contains(strings.ToLower(errText), "them nguon") {
		return errText
	}
	return ""
}

func cleanupNotebookLMAnswer(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	trimmed = regexp.MustCompile(`(?is)\n*EXTREMELY IMPORTANT:.*$`).ReplaceAllString(trimmed, "")
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if regexp.MustCompile(`^\d+$`).MatchString(line) {
			continue
		}
		if strings.Contains(strings.ToLower(line), "you can always ask another question") {
			continue
		}
		if strings.Contains(strings.ToLower(line), "before you reply to the user") {
			continue
		}
		if line == "" {
			if blank {
				continue
			}
			blank = true
			out = append(out, "")
			continue
		}
		blank = false
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func (s *AdminService) applyNotebookLMResultToMemory(memory *domain.ChatMemory, userText, toolName string, args map[string]any, ctx notebookContext, result notebooklmops.ToolResult) {
	prefs := notebookPreferenceMap(*memory)
	switch strings.TrimSpace(toolName) {
	case "add_notebook", "select_notebook", "get_notebook", "update_notebook":
		if extracted := notebookContextFromToolResult(result); extracted.key != "" {
			s.setActiveNotebook(memory, extracted, strings.TrimSpace(toolName) == "select_notebook")
		}
	case "remove_notebook":
		removedID := strings.TrimSpace(stringArg(args["id"]))
		if removedID != "" {
			s.clearNotebook(memory, "id:"+removedID)
		}
	case "close_session", "reset_session":
		sessionID := strings.TrimSpace(stringArg(args["session_id"]))
		if sessionID != "" {
			s.removeNotebookSessionBySessionID(memory, sessionID)
		}
	case "ask_question":
		if extracted := notebookContextFromToolResult(result); extracted.key != "" {
			ctx = extracted
		}
		if ctx.key != "" {
			s.setActiveNotebook(memory, ctx, false)
		}
		if sessionID := notebookSessionIDFromResult(result); sessionID != "" && ctx.key != "" {
			s.setNotebookSession(memory, ctx.key, sessionID)
		}
		if wantsNotebookToWritingWorkflow(userText) {
			prefs["last_notebook_workflow"] = "content_synthesis"
		}
	}
	memory.Preferences["notebooklm"] = prefs
}

func notebookPreferenceMap(memory domain.ChatMemory) map[string]any {
	if memory.Preferences == nil {
		memory.Preferences = map[string]any{}
	}
	current, _ := memory.Preferences["notebooklm"].(map[string]any)
	if current == nil {
		current = map[string]any{}
	}
	return current
}

func prefString(prefs map[string]any, key string) string {
	return strings.TrimSpace(fmt.Sprint(prefs[key]))
}

func notebookContextFromToolResult(result notebooklmops.ToolResult) notebookContext {
	if len(result.JSON) == 0 {
		return notebookContext{}
	}
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(result.JSON, &payload); err != nil {
		return notebookContext{}
	}
	if payload.Data == nil {
		return notebookContext{}
	}
	if notebook, ok := payload.Data["notebook"].(map[string]any); ok {
		ctx := notebookContext{
			id:   strings.TrimSpace(fmt.Sprint(notebook["id"])),
			name: strings.TrimSpace(fmt.Sprint(notebook["name"])),
			url:  strings.TrimSpace(fmt.Sprint(notebook["url"])),
		}
		if ctx.id != "" {
			ctx.key = "id:" + ctx.id
		} else if ctx.url != "" {
			ctx.key = "url:" + ctx.url
		}
		return ctx
	}
	if url := strings.TrimSpace(fmt.Sprint(payload.Data["notebook_url"])); url != "" {
		return notebookContext{url: url, key: "url:" + url}
	}
	return notebookContext{}
}

func notebookSessionIDFromResult(result notebooklmops.ToolResult) string {
	if len(result.JSON) == 0 {
		return ""
	}
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(result.JSON, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(payload.Data["session_id"]))
}

func notebookSessionID(memory domain.ChatMemory, notebookKey string) string {
	prefs := notebookPreferenceMap(memory)
	sessions, _ := prefs["sessions"].(map[string]any)
	if sessions == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(sessions[notebookKey]))
}

func (s *AdminService) setNotebookSession(memory *domain.ChatMemory, notebookKey, sessionID string) {
	if notebookKey == "" || sessionID == "" {
		return
	}
	prefs := notebookPreferenceMap(*memory)
	sessions, _ := prefs["sessions"].(map[string]any)
	if sessions == nil {
		sessions = map[string]any{}
	}
	sessions[notebookKey] = sessionID
	prefs["sessions"] = sessions
	memory.Preferences["notebooklm"] = prefs
}

func (s *AdminService) clearNotebookSession(memory *domain.ChatMemory, notebookKey string) {
	if notebookKey == "" {
		return
	}
	prefs := notebookPreferenceMap(*memory)
	sessions, _ := prefs["sessions"].(map[string]any)
	if sessions == nil {
		return
	}
	delete(sessions, notebookKey)
	prefs["sessions"] = sessions
	memory.Preferences["notebooklm"] = prefs
}

func (s *AdminService) removeNotebookSessionBySessionID(memory *domain.ChatMemory, sessionID string) {
	if sessionID == "" {
		return
	}
	prefs := notebookPreferenceMap(*memory)
	sessions, _ := prefs["sessions"].(map[string]any)
	if sessions == nil {
		return
	}
	for key, value := range sessions {
		if strings.TrimSpace(fmt.Sprint(value)) == sessionID {
			delete(sessions, key)
		}
	}
	prefs["sessions"] = sessions
	memory.Preferences["notebooklm"] = prefs
}

func (s *AdminService) setActiveNotebook(memory *domain.ChatMemory, ctx notebookContext, setDefault bool) {
	if ctx.key == "" {
		return
	}
	prefs := notebookPreferenceMap(*memory)
	prefs["active_notebook_id"] = ctx.id
	prefs["active_notebook_name"] = ctx.name
	prefs["active_notebook_url"] = ctx.url
	if setDefault || prefString(prefs, "default_notebook_id") == "" && prefString(prefs, "default_notebook_url") == "" {
		prefs["default_notebook_id"] = ctx.id
		prefs["default_notebook_name"] = ctx.name
		prefs["default_notebook_url"] = ctx.url
	}
	memory.Preferences["notebooklm"] = prefs
}

func (s *AdminService) clearNotebook(memory *domain.ChatMemory, notebookKey string) {
	prefs := notebookPreferenceMap(*memory)
	activeID := prefString(prefs, "active_notebook_id")
	activeURL := prefString(prefs, "active_notebook_url")
	if notebookKey == "id:"+activeID || notebookKey == "url:"+activeURL {
		delete(prefs, "active_notebook_id")
		delete(prefs, "active_notebook_name")
		delete(prefs, "active_notebook_url")
	}
	defaultID := prefString(prefs, "default_notebook_id")
	defaultURL := prefString(prefs, "default_notebook_url")
	if notebookKey == "id:"+defaultID || notebookKey == "url:"+defaultURL {
		delete(prefs, "default_notebook_id")
		delete(prefs, "default_notebook_name")
		delete(prefs, "default_notebook_url")
	}
	sessions, _ := prefs["sessions"].(map[string]any)
	if sessions != nil {
		delete(sessions, notebookKey)
		prefs["sessions"] = sessions
	}
	memory.Preferences["notebooklm"] = prefs
}

func wantsNotebookToWritingWorkflow(userText string) bool {
	normalized := normalizeUserText(userText)
	if !strings.Contains(normalized, "notebook") && !strings.Contains(normalized, "notebooklm") {
		return false
	}
	return strings.Contains(normalized, "viet") ||
		strings.Contains(normalized, "bai ") ||
		strings.Contains(normalized, "dang ") ||
		strings.Contains(normalized, "caption") ||
		strings.Contains(normalized, "rewrite") ||
		strings.Contains(normalized, "facebook") ||
		strings.Contains(normalized, "telegram")
}

func (s *AdminService) checkTelegramMembership(ctx context.Context, candidate string) (map[string]any, error) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return map[string]any{"joined": false}, nil
	}
	if s.telegramOps == nil || !s.telegramOps.Enabled() {
		return map[string]any{"joined": false, "ref": candidate}, nil
	}

	dialogs, err := s.telegramOps.ListDialogs(ctx, 200)
	if err != nil {
		return nil, err
	}
	if dialog, ok := matchTelegramDialog(candidate, dialogs); ok {
		return map[string]any{
			"joined": true,
			"ref":    dialog.Ref,
			"dialog": dialog,
		}, nil
	}
	return map[string]any{
		"joined": false,
		"ref":    canonicalTelegramRef(candidate),
	}, nil
}

func (s *AdminService) tryHandleMemoryIntent(ctx context.Context, chatID, userText string, memory domain.ChatMemory) (ChatResult, bool, error) {
	normalized := normalizeUserText(userText)
	switch {
	case strings.HasPrefix(normalized, "hay nho ") || strings.HasPrefix(normalized, "ghi nho ") || strings.HasPrefix(normalized, "remember "):
		fact := extractMemoryFact(userText)
		if strings.TrimSpace(fact) == "" {
			return ChatResult{Reply: "Mình cần một nội dung cụ thể để nhớ dài hạn."}, true, nil
		}
		updated, err := s.RememberChatFact(ctx, chatID, fact)
		if err != nil {
			return ChatResult{}, true, err
		}
		return ChatResult{
			Reply:           "Đã nhớ dài hạn: " + fact,
			LastTelegramRef: firstNonEmpty(updated.LastTelegramRef, memory.LastTelegramRef),
		}, true, nil
	case normalized == "em dang nho gi" || normalized == "bo nho cua em" || normalized == "memory" || normalized == "nho gi roi":
		summary := renderChatMemory(memory)
		if summary == "" {
			summary = "Hiện chưa có memory dài hạn nào được lưu cho chat này."
		}
		return ChatResult{
			Reply:           summary,
			LastTelegramRef: memory.LastTelegramRef,
		}, true, nil
	}
	return ChatResult{}, false, nil
}

func (s *AdminService) tryHandleDirectFacebookIntent(ctx context.Context, channels []domain.Channel, userText string) (ChatResult, bool, error) {
	normalized := normalizeUserText(userText)
	if !wantsFacebookPageList(normalized) && !wantsFacebookCapabilityCheck(normalized) {
		return ChatResult{}, false, nil
	}

	pages := make([]domain.Channel, 0, len(channels))
	personals := make([]domain.Channel, 0, len(channels))
	for _, channel := range channels {
		switch channel.Kind {
		case domain.ChannelKindFacebookPage:
			pages = append(pages, channel)
		case domain.ChannelKindFacebookPersonal:
			personals = append(personals, channel)
		}
	}

	if wantsFacebookPageList(normalized) {
		if len(pages) == 0 && len(personals) == 0 {
			return ChatResult{Reply: "Hien workspace nay chua co Facebook page hoac Facebook personal nao duoc ket noi."}, true, nil
		}
		lines := []string{"Hien tai minh da co cac dich Facebook sau trong workspace:"}
		for _, page := range pages {
			lines = append(lines, fmt.Sprintf("- Page: %s (%s)", page.Name, page.ExternalID))
		}
		for _, personal := range personals {
			lines = append(lines, fmt.Sprintf("- Personal: %s (%s)", personal.Name, personal.ExternalID))
		}
		lines = append(lines, "Minh dang duoc phep dang bai vao cac dich da ket noi, va da co the tao rule theo doi public Facebook Page de rewrite/repost vao dich nay.")
		return ChatResult{Reply: strings.Join(lines, "\n")}, true, nil
	}

	if wantsFacebookCapabilityCheck(normalized) {
		if len(pages) == 0 && len(personals) == 0 {
			return ChatResult{Reply: "Hien tai workspace chua co dich Facebook nao duoc ket noi. Neu can, minh co the noi them Facebook Page de dang bai."}, true, nil
		}
		lines := []string{"Minh dang co kha nang dang bai vao Facebook cho cac dich da ket noi sau:"}
		for _, page := range pages {
			lines = append(lines, fmt.Sprintf("- Page: %s", page.Name))
		}
		for _, personal := range personals {
			lines = append(lines, fmt.Sprintf("- Personal bridge: %s", personal.Name))
		}
		lines = append(lines, "Minh co the dang bai, comment vao page da ket noi, va theo doi public Facebook Page theo rule. Minh khong tu doc duoc Facebook private/profile/group bi han che quyen.")
		return ChatResult{Reply: strings.Join(lines, "\n")}, true, nil
	}

	return ChatResult{}, false, nil
}

func (s *AdminService) tryHandleDirectTelegramIntent(ctx context.Context, userText, lastTelegramRef string) (ChatResult, bool, error) {
	if s.telegramOps == nil || !s.telegramOps.Enabled() {
		return ChatResult{}, false, nil
	}

	normalized := normalizeUserText(userText)
	ref, err := s.pickTelegramRefForText(ctx, userText, lastTelegramRef)
	if err != nil {
		return ChatResult{}, false, err
	}

	if wantsTelegramDialogs(normalized) {
		dialogs, err := s.telegramOps.ListDialogs(ctx, 15)
		if err != nil {
			return ChatResult{}, true, err
		}
		if len(dialogs) == 0 {
			return ChatResult{Reply: "Hiện tại session Telethon chưa thấy dialog nào."}, true, nil
		}

		lines := make([]string, 0, len(dialogs)+1)
		lines = append(lines, "Hiện tại mình truy cập được các dialog sau:")
		for i, dialog := range dialogs {
			label := strings.TrimSpace(dialog.Title)
			if label == "" {
				label = strings.TrimSpace(dialog.Ref)
			}
			refText := strings.TrimSpace(dialog.Ref)
			if refText == "" {
				refText = strings.TrimSpace(dialog.Username)
			}
			if refText != "" && !strings.EqualFold(label, refText) {
				label = fmt.Sprintf("%s (%s)", label, refText)
			}
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, label))
		}
		return ChatResult{Reply: strings.Join(lines, "\n"), LastTelegramRef: strings.TrimSpace(lastTelegramRef)}, true, nil
	}

	if wantsTelegramMembershipCheck(normalized) {
		if strings.TrimSpace(ref) == "" {
			return ChatResult{Reply: "Mình cần @username, link t.me, hoặc tên group/channel cụ thể để kiểm tra."}, true, nil
		}

		status, err := s.checkTelegramMembership(ctx, ref)
		if err != nil {
			return ChatResult{}, true, err
		}
		resolvedRef, _ := status["ref"].(string)
		if joined, _ := status["joined"].(bool); joined {
			dialog, _ := status["dialog"].(telegramops.Dialog)
			return ChatResult{
				Reply:           fmt.Sprintf("Có rồi. Session Telethon đang ở trong %s.", formatTelegramDialog(dialog, resolvedRef)),
				LastTelegramRef: firstNonEmpty(dialog.Ref, resolvedRef, strings.TrimSpace(lastTelegramRef)),
			}, true, nil
		}

		resolvedDialog, resolveErr := s.telegramOps.ResolveChat(ctx, resolvedRef)
		if resolveErr == nil {
			return ChatResult{
				Reply:           fmt.Sprintf("Chưa nhé. Mình resolve được %s, nhưng chat này chưa nằm trong danh sách tham gia của phiên Telethon.", formatTelegramDialog(resolvedDialog, resolvedDialog.Ref)),
				LastTelegramRef: firstNonEmpty(resolvedDialog.Ref, resolvedRef, strings.TrimSpace(lastTelegramRef)),
			}, true, nil
		}
		return ChatResult{
			Reply:           fmt.Sprintf("Chưa nhé. Mình chưa thấy chat `%s` trong danh sách tham gia hiện tại.", resolvedRef),
			LastTelegramRef: firstNonEmpty(resolvedRef, strings.TrimSpace(lastTelegramRef)),
		}, true, nil
	}

	if wantsTelegramLeave(normalized) {
		if strings.TrimSpace(ref) == "" {
			return ChatResult{Reply: "Mình cần biết group/channel nào để rời. Gửi @username, link t.me, hoặc tên chat."}, true, nil
		}
		resolvedRef, err := s.normalizeTelegramDialogRef(ctx, ref)
		if err != nil {
			return ChatResult{}, true, err
		}
		dialog, err := s.telegramOps.LeaveChat(ctx, resolvedRef)
		if err != nil {
			return ChatResult{}, true, err
		}
		return ChatResult{
			Reply:           fmt.Sprintf("Đã rời %s.", formatTelegramDialog(dialog, resolvedRef)),
			LastTelegramRef: dialog.Ref,
		}, true, nil
	}

	if wantsTelegramLatest(normalized) {
		if strings.TrimSpace(ref) == "" {
			return ChatResult{Reply: "Mình cần biết đọc bài mới nhất từ chat nào. Gửi link, @username, hoặc nói lại tên chat."}, true, nil
		}

		resolvedRef, err := s.ensureTelegramDialogJoined(ctx, ref)
		if err != nil {
			return ChatResult{}, true, err
		}
		messages, err := s.telegramOps.GetLatestMessages(ctx, resolvedRef, 3)
		if err != nil {
			return ChatResult{}, true, err
		}
		if len(messages) == 0 {
			return ChatResult{
				Reply:           fmt.Sprintf("Mình đã vào %s nhưng chưa thấy bài nào gần đây.", resolvedRef),
				LastTelegramRef: resolvedRef,
			}, true, nil
		}

		first := messages[0]
		for _, message := range messages {
			if strings.TrimSpace(message.Text) != "" {
				first = message
				break
			}
		}
		preview := strings.TrimSpace(first.Text)
		if preview == "" {
			preview = "(bài này không có text hoặc Telethon không trích được text)"
		}
		if len([]rune(preview)) > 600 {
			preview = string([]rune(preview)[:600]) + "..."
		}
		reply := fmt.Sprintf("Bài mới nhất từ %s:\n%s", resolvedRef, preview)
		return ChatResult{
			Reply:           reply,
			LastTelegramRef: resolvedRef,
		}, true, nil
	}

	if wantsTelegramJoin(normalized) {
		if strings.TrimSpace(ref) == "" {
			return ChatResult{Reply: "Mình cần @username, link t.me, hoặc tên group/channel để vào."}, true, nil
		}
		resolvedRef, err := s.normalizeTelegramDialogRef(ctx, ref)
		if err != nil {
			return ChatResult{}, true, err
		}
		dialog, err := s.telegramOps.JoinChat(ctx, resolvedRef)
		if err != nil {
			return ChatResult{}, true, err
		}
		return ChatResult{
			Reply:           fmt.Sprintf("Đã vào %s.", formatTelegramDialog(dialog, resolvedRef)),
			LastTelegramRef: dialog.Ref,
		}, true, nil
	}

	return ChatResult{}, false, nil
}

func (s *AdminService) normalizeTelegramDialogRef(ctx context.Context, candidate string) (string, error) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", fmt.Errorf("telegram ref is required")
	}
	if s.telegramOps == nil || !s.telegramOps.Enabled() {
		return candidate, nil
	}
	canonical := canonicalTelegramRef(candidate)
	if strings.HasPrefix(canonical, "@") || strings.HasPrefix(canonical, "https://t.me/") || strings.HasPrefix(canonical, "http://t.me/") || strings.HasPrefix(canonical, "t.me/") {
		return canonical, nil
	}
	if _, err := strconv.ParseInt(canonical, 10, 64); err == nil {
		return canonical, nil
	}

	dialogs, err := s.telegramOps.ListDialogs(ctx, 200)
	if err != nil {
		return candidate, nil
	}
	if matched, ok := matchTelegramDialog(canonical, dialogs); ok {
		return matched.Ref, nil
	}
	return canonical, nil
}

func (s *AdminService) ensureTelegramDialogJoined(ctx context.Context, candidate string) (string, error) {
	status, err := s.checkTelegramMembership(ctx, candidate)
	if err != nil {
		return "", err
	}
	if joined, _ := status["joined"].(bool); joined {
		if ref, ok := status["ref"].(string); ok && strings.TrimSpace(ref) != "" {
			return ref, nil
		}
	}
	ref, _ := status["ref"].(string)
	if strings.TrimSpace(ref) == "" {
		ref = candidate
	}
	dialog, err := s.telegramOps.JoinChat(ctx, ref)
	if err != nil {
		return "", err
	}
	return dialog.Ref, nil
}

func (s *AdminService) pickTelegramRefForText(ctx context.Context, userText, lastTelegramRef string) (string, error) {
	if explicit := extractExplicitTelegramRef(userText); explicit != "" {
		return explicit, nil
	}
	if strings.TrimSpace(lastTelegramRef) != "" {
		return strings.TrimSpace(lastTelegramRef), nil
	}
	if s.telegramOps == nil || !s.telegramOps.Enabled() {
		return "", nil
	}
	dialogs, err := s.telegramOps.ListDialogs(ctx, 200)
	if err != nil {
		return "", err
	}
	if dialog, ok := matchTelegramDialog(userText, dialogs); ok {
		return firstNonEmpty(dialog.Ref, dialog.Username, dialog.Title), nil
	}
	return "", nil
}

func matchTelegramDialog(query string, dialogs []telegramops.Dialog) (telegramops.Dialog, bool) {
	normalizedQuery := strings.ToLower(strings.TrimSpace(query))
	if normalizedQuery == "" {
		return telegramops.Dialog{}, false
	}

	bestScore := 0
	best := telegramops.Dialog{}
	for _, dialog := range dialogs {
		score := telegramDialogMatchScore(normalizedQuery, dialog)
		if score > bestScore {
			bestScore = score
			best = dialog
		}
	}
	return best, bestScore > 0
}

func telegramDialogMatchScore(query string, dialog telegramops.Dialog) int {
	candidates := []string{
		strings.ToLower(strings.TrimSpace(dialog.Title)),
		strings.ToLower(strings.TrimSpace(dialog.Username)),
		strings.ToLower(strings.TrimSpace(dialog.Ref)),
	}
	for _, candidate := range candidates {
		switch {
		case candidate == "":
			continue
		case candidate == query:
			return 100
		case strings.TrimPrefix(candidate, "@") == strings.TrimPrefix(query, "@"):
			return 95
		case strings.Contains(candidate, query):
			return 80
		case strings.Contains(query, candidate):
			return 70
		}
	}
	return 0
}

func canonicalTelegramRef(value string) string {
	raw := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(raw, "https://t.me/"):
		return "@" + strings.TrimPrefix(raw, "https://t.me/")
	case strings.HasPrefix(raw, "http://t.me/"):
		return "@" + strings.TrimPrefix(raw, "http://t.me/")
	case strings.HasPrefix(raw, "t.me/"):
		return "@" + strings.TrimPrefix(raw, "t.me/")
	default:
		return raw
	}
}

func extractExplicitTelegramRef(text string) string {
	if link := strings.TrimSpace(telegramLinkPattern.FindString(text)); link != "" {
		return canonicalTelegramRef(link)
	}
	if handle := strings.TrimSpace(telegramAtPattern.FindString(text)); handle != "" {
		return canonicalTelegramRef(handle)
	}
	return ""
}

func wantsTelegramDialogs(normalized string) bool {
	return strings.Contains(normalized, "/channels") ||
		(strings.Contains(normalized, "dialog") && strings.Contains(normalized, "telegram")) ||
		(strings.Contains(normalized, "truy cap") && (strings.Contains(normalized, "group nao") || strings.Contains(normalized, "channel nao") || strings.Contains(normalized, "kenh nao"))) ||
		(strings.Contains(normalized, "co the truy cap") && (strings.Contains(normalized, "group") || strings.Contains(normalized, "channel") || strings.Contains(normalized, "kenh")))
}

func wantsTelegramMembershipCheck(normalized string) bool {
	return strings.Contains(normalized, "da truy cap") ||
		strings.Contains(normalized, "da tham gia") ||
		strings.Contains(normalized, "da vao") ||
		strings.Contains(normalized, "joined") ||
		strings.Contains(normalized, "vao group") && strings.Contains(normalized, "chua") ||
		strings.Contains(normalized, "vao kenh") && strings.Contains(normalized, "chua") ||
		strings.Contains(normalized, "vao channel") && strings.Contains(normalized, "chua")
}

func wantsTelegramJoin(normalized string) bool {
	return strings.HasPrefix(normalized, "join ") ||
		strings.Contains(normalized, "vao group") ||
		strings.Contains(normalized, "vao kenh") ||
		strings.Contains(normalized, "vao channel") ||
		strings.Contains(normalized, "vao chat")
}

func wantsTelegramLeave(normalized string) bool {
	return strings.Contains(normalized, "roi group") ||
		strings.Contains(normalized, "roi kenh") ||
		strings.Contains(normalized, "roi channel") ||
		strings.Contains(normalized, "leave ")
}

func wantsTelegramLatest(normalized string) bool {
	return strings.Contains(normalized, "bai moi nhat") ||
		strings.Contains(normalized, "bai viet moi nhat") ||
		strings.Contains(normalized, "post moi nhat") ||
		strings.Contains(normalized, "latest message") ||
		strings.Contains(normalized, "latest post")
}

func wantsFacebookPageList(normalized string) bool {
	return (strings.Contains(normalized, "facebook") || strings.Contains(normalized, "page")) &&
		(strings.Contains(normalized, "co page nao") ||
			strings.Contains(normalized, "co trang nao") ||
			strings.Contains(normalized, "page nao") ||
			strings.Contains(normalized, "trang nao") ||
			strings.Contains(normalized, "liet ke page") ||
			strings.Contains(normalized, "liet ke trang"))
}

func wantsFacebookCapabilityCheck(normalized string) bool {
	return strings.Contains(normalized, "facebook") &&
		(strings.Contains(normalized, "lam duoc gi") ||
			strings.Contains(normalized, "co the lam gi") ||
			strings.Contains(normalized, "co dang duoc khong") ||
			strings.Contains(normalized, "co the dang khong") ||
			strings.Contains(normalized, "co quyen gi"))
}

func wantsImmediateFacebookPost(normalized string) bool {
	return (strings.Contains(normalized, "dang ") || strings.HasPrefix(normalized, "viet ") || strings.Contains(normalized, "len bai")) &&
		(strings.Contains(normalized, "len ") || strings.Contains(normalized, "vao ") || strings.Contains(normalized, "dang bai"))
}

func matchFacebookTargetChannel(userText string, channels []domain.Channel) (domain.Channel, bool) {
	query := normalizeChannelHint(userText)
	if query == "" {
		return domain.Channel{}, false
	}

	bestScore := 0
	best := domain.Channel{}
	for _, channel := range channels {
		if channel.Kind != domain.ChannelKindFacebookPage && channel.Kind != domain.ChannelKindFacebookPersonal {
			continue
		}
		score := facebookChannelMatchScore(query, channel)
		if score > bestScore {
			bestScore = score
			best = channel
		}
	}
	return best, bestScore > 0
}

func facebookChannelMatchScore(query string, channel domain.Channel) int {
	nameCandidate := normalizeChannelHint(channel.Name)
	switch {
	case nameCandidate == "":
	case nameCandidate == query:
		return 100
	case strings.Contains(query, nameCandidate):
		return 90
	case strings.Contains(nameCandidate, query):
		return 80
	case sharesChannelTokens(query, nameCandidate):
		return 70
	}

	idCandidate := normalizeChannelHint(channel.ExternalID)
	switch {
	case idCandidate == "":
		return 0
	case idCandidate == query:
		return 95
	case strings.Contains(query, idCandidate):
		return 85
	}
	return 0
}

func sharesChannelTokens(query, candidate string) bool {
	queryTokens := strings.Fields(strings.ReplaceAll(query, "-", " "))
	candidateTokens := strings.Fields(strings.ReplaceAll(candidate, "-", " "))
	if len(queryTokens) == 0 || len(candidateTokens) == 0 {
		return false
	}
	matches := 0
	for _, q := range queryTokens {
		if q == "" {
			continue
		}
		for _, c := range candidateTokens {
			if q == c || strings.Contains(c, q) || strings.Contains(q, c) {
				matches++
				break
			}
		}
	}
	return matches >= 2
}

func normalizeChannelHint(value string) string {
	replacements := map[rune]string{
		'á': "a", 'à': "a", 'ả': "a", 'ã': "a", 'ạ': "a",
		'ă': "a", 'ắ': "a", 'ằ': "a", 'ẳ': "a", 'ẵ': "a", 'ặ': "a",
		'â': "a", 'ấ': "a", 'ầ': "a", 'ẩ': "a", 'ẫ': "a", 'ậ': "a",
		'đ': "d",
		'é': "e", 'è': "e", 'ẻ': "e", 'ẽ': "e", 'ẹ': "e",
		'ê': "e", 'ế': "e", 'ề': "e", 'ể': "e", 'ễ': "e", 'ệ': "e",
		'í': "i", 'ì': "i", 'ỉ': "i", 'ĩ': "i", 'ị': "i",
		'ó': "o", 'ò': "o", 'ỏ': "o", 'õ': "o", 'ọ': "o",
		'ô': "o", 'ố': "o", 'ồ': "o", 'ổ': "o", 'ỗ': "o", 'ộ': "o",
		'ơ': "o", 'ớ': "o", 'ờ': "o", 'ở': "o", 'ỡ': "o", 'ợ': "o",
		'ú': "u", 'ù': "u", 'ủ': "u", 'ũ': "u", 'ụ': "u",
		'ư': "u", 'ứ': "u", 'ừ': "u", 'ử': "u", 'ữ': "u", 'ự': "u",
		'ý': "y", 'ỳ': "y", 'ỷ': "y", 'ỹ': "y", 'ỵ': "y",
	}
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if mapped, ok := replacements[r]; ok {
			b.WriteString(mapped)
			continue
		}
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if r == '1' {
				b.WriteString(" mot ")
			} else {
				b.WriteRune(r)
			}
		case r == '-' || r == '_' || r == ' ':
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func normalizeUserText(value string) string {
	replacer := strings.NewReplacer(
		"đ", "d",
		"Đ", "d",
		"á", "a", "à", "a", "ả", "a", "ã", "a", "ạ", "a",
		"ă", "a", "ắ", "a", "ằ", "a", "ẳ", "a", "ẵ", "a", "ặ", "a",
		"â", "a", "ấ", "a", "ầ", "a", "ẩ", "a", "ẫ", "a", "ậ", "a",
		"é", "e", "è", "e", "ẻ", "e", "ẽ", "e", "ẹ", "e",
		"ê", "e", "ế", "e", "ề", "e", "ể", "e", "ễ", "e", "ệ", "e",
		"í", "i", "ì", "i", "ỉ", "i", "ĩ", "i", "ị", "i",
		"ó", "o", "ò", "o", "ỏ", "o", "õ", "o", "ọ", "o",
		"ô", "o", "ố", "o", "ồ", "o", "ổ", "o", "ỗ", "o", "ộ", "o",
		"ơ", "o", "ớ", "o", "ờ", "o", "ở", "o", "ỡ", "o", "ợ", "o",
		"ú", "u", "ù", "u", "ủ", "u", "ũ", "u", "ụ", "u",
		"ư", "u", "ứ", "u", "ừ", "u", "ử", "u", "ữ", "u", "ự", "u",
		"ý", "y", "ỳ", "y", "ỷ", "y", "ỹ", "y", "ỵ", "y",
	)
	return strings.ToLower(strings.TrimSpace(replacer.Replace(value)))
}

func formatTelegramDialog(dialog telegramops.Dialog, fallback string) string {
	label := strings.TrimSpace(dialog.Title)
	ref := firstNonEmpty(dialog.Ref, dialog.Username, strings.TrimSpace(fallback))
	if label == "" {
		return ref
	}
	if ref == "" || strings.EqualFold(label, ref) {
		return label
	}
	return fmt.Sprintf("%s (%s)", label, ref)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func sanitizeMirroredPost(rule domain.SourceRule, targetChannel domain.Channel, sourceText string, rewritten domain.RewrittenPost) domain.RewrittenPost {
	if targetChannel.Kind != domain.ChannelKindTelegram {
		return rewritten
	}

	body := strings.TrimSpace(rewritten.Body)
	if body == "" {
		return rewritten
	}

	forbiddenLinks := uniqueLower(urlPattern.FindAllString(sourceText, -1))
	for _, link := range forbiddenLinks {
		body = removeHTMLAnchorByHref(body, link)
		body = strings.ReplaceAll(body, link, "")
	}

	forbiddenMentions := uniqueLower(telegramAtPattern.FindAllString(sourceText, -1))
	if ref := canonicalTelegramRef(rule.SourceChatID); strings.HasPrefix(ref, "@") {
		forbiddenMentions = append(forbiddenMentions, strings.ToLower(ref))
	}
	forbiddenMentions = uniqueLower(forbiddenMentions)
	for _, mention := range forbiddenMentions {
		body = strings.ReplaceAll(body, mention, "")
		body = strings.ReplaceAll(body, strings.TrimPrefix(mention, "@"), "")
	}

	body = cleanupTelegramBody(body)
	rewritten.Body = body
	if rewritten.Metadata == nil {
		rewritten.Metadata = map[string]any{}
	}
	rewritten.Metadata["sanitized_for_mirror"] = true
	rewritten.Metadata["telegram_parse_mode"] = "HTML"
	return rewritten
}

func removeHTMLAnchorByHref(body, forbiddenHref string) string {
	return htmlAnchorPattern.ReplaceAllStringFunc(body, func(match string) string {
		parts := htmlAnchorPattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return match
		}
		if strings.EqualFold(strings.TrimSpace(parts[1]), strings.TrimSpace(forbiddenHref)) {
			return ""
		}
		return match
	})
}

func cleanupTelegramBody(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "-• ")
		line = strings.TrimSpace(line)
		if line == "" {
			if blank {
				continue
			}
			blank = true
			cleaned = append(cleaned, "")
			continue
		}
		if isLowValueCarryover(line) {
			continue
		}
		blank = false
		cleaned = append(cleaned, line)
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func isLowValueCarryover(line string) bool {
	normalized := normalizeUserText(line)
	return strings.HasPrefix(normalized, "danh sach lien quan") ||
		strings.HasPrefix(normalized, "winner") ||
		strings.HasPrefix(normalized, "winners") ||
		strings.HasPrefix(normalized, "nguoi thang") ||
		strings.HasPrefix(normalized, "danh sach nguoi thang") ||
		normalized == "youtube:" ||
		normalized == "twitch:"
}

func uniqueLower(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		normalized := strings.ToLower(strings.TrimSpace(value))
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out
}

func (s *AdminService) getOrCreateChatMemory(ctx context.Context, chatID string) (domain.ChatMemory, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.ChatMemory{}, err
	}
	memory, err := s.store.GetChatMemory(ctx, workspace.ID, strings.TrimSpace(chatID))
	if err == nil {
		if memory.Facts == nil {
			memory.Facts = []string{}
		}
		if memory.Preferences == nil {
			memory.Preferences = map[string]any{}
		}
		return memory, nil
	}
	if err != store.ErrNotFound {
		return domain.ChatMemory{}, err
	}
	return domain.ChatMemory{
		WorkspaceID: workspace.ID,
		ChatID:      strings.TrimSpace(chatID),
		Facts:       []string{},
		Preferences: map[string]any{},
	}, nil
}

func (s *AdminService) updateChatMemory(ctx context.Context, chatID string, mutate func(*domain.ChatMemory)) (domain.ChatMemory, error) {
	memory, err := s.getOrCreateChatMemory(ctx, chatID)
	if err != nil {
		return domain.ChatMemory{}, err
	}
	mutate(&memory)
	if memory.Facts == nil {
		memory.Facts = []string{}
	}
	if memory.Preferences == nil {
		memory.Preferences = map[string]any{}
	}
	return s.store.UpsertChatMemory(ctx, memory)
}

func renderChatMemory(memory domain.ChatMemory) string {
	lines := make([]string, 0, 1+len(memory.Facts)+len(memory.Preferences))
	if strings.TrimSpace(memory.LastTelegramRef) != "" {
		lines = append(lines, "Last Telegram ref: "+strings.TrimSpace(memory.LastTelegramRef))
	}
	if notebook := notebookContextFromMemory(memory); notebook.key != "" {
		label := firstNonEmpty(notebook.name, notebook.id, notebook.url)
		if label != "" {
			lines = append(lines, "Active NotebookLM notebook: "+label)
		}
		if sessionID := notebookSessionID(memory, notebook.key); sessionID != "" {
			lines = append(lines, "Active NotebookLM session: "+sessionID)
		}
	}
	if strings.TrimSpace(memory.Notes) != "" {
		lines = append(lines, "Notes: "+strings.TrimSpace(memory.Notes))
	}
	if len(memory.Facts) > 0 {
		lines = append(lines, "Saved facts:")
		for _, fact := range memory.Facts {
			lines = append(lines, "- "+fact)
		}
	}
	if len(memory.Preferences) > 0 {
		lines = append(lines, fmt.Sprintf("Preferences: %v", memory.Preferences))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func renderConfiguredChannelSummary(channels []domain.Channel) string {
	if len(channels) == 0 {
		return ""
	}
	lines := make([]string, 0, len(channels))
	for _, channel := range channels {
		if strings.TrimSpace(channel.Name) == "" {
			continue
		}
		line := fmt.Sprintf("- [%s] %s", channel.Kind, channel.Name)
		if brandSummary := renderBrandProfile(brandProfileFromChannel(channel)); brandSummary != "" {
			line += " {" + brandSummary + "}"
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func renderRecentPublishedSummary(posts []domain.ScheduledPost) string {
	if len(posts) == 0 {
		return ""
	}
	lines := make([]string, 0, len(posts))
	for _, post := range posts {
		title := strings.TrimSpace(post.Title)
		if title == "" {
			title = strings.TrimSpace(post.Body)
		}
		if title == "" {
			continue
		}
		runes := []rune(title)
		if len(runes) > 100 {
			title = string(runes[:100]) + "..."
		}
		lines = append(lines, fmt.Sprintf("- %s | %s", post.UpdatedAt.Format("2006-01-02 15:04"), title))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func extractMemoryFact(text string) string {
	trimmed := strings.TrimSpace(text)
	lower := normalizeUserText(trimmed)
	for _, prefix := range []string{"hay nho ", "ghi nho ", "remember "} {
		if strings.HasPrefix(lower, prefix) {
			runes := []rune(trimmed)
			prefixLen := len([]rune(prefix))
			if len(runes) > prefixLen {
				return strings.TrimSpace(string(runes[prefixLen:]))
			}
		}
	}
	return trimmed
}

func (s *AdminService) autoPersistChatMemory(ctx context.Context, chatID, userText string, current domain.ChatMemory, lastTelegramRef string) (domain.ChatMemory, error) {
	return s.updateChatMemory(ctx, chatID, func(memory *domain.ChatMemory) {
		if strings.TrimSpace(lastTelegramRef) != "" {
			memory.LastTelegramRef = strings.TrimSpace(lastTelegramRef)
		}
		for _, fact := range inferLongTermFactsFromUserText(userText) {
			appendMemoryFact(memory, fact)
		}
		if len(memory.Facts) == 0 && len(current.Facts) > 0 {
			memory.Facts = append([]string{}, current.Facts...)
		}
	})
}

func inferLongTermFactsFromUserText(text string) []string {
	trimmed := strings.TrimSpace(text)
	normalized := normalizeUserText(trimmed)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return nil
	}

	stableMarkers := []string{
		"tu gio", "ve sau", "mac dinh", "uu tien", "luon", "hay ",
		"dung ", "khong duoc", "phai ", "nho rang", "nho la",
	}
	relevantMarkers := []string{
		"telegram", "style", "van phong", "giong", "format", "noi dung", "link", "@",
		"kenh", "channel", "group", "giveaway", "sale", "news", "mirror", "rewrite",
	}

	hasStable := false
	for _, marker := range stableMarkers {
		if strings.Contains(normalized, marker) {
			hasStable = true
			break
		}
	}
	if !hasStable {
		return nil
	}

	hasRelevant := false
	for _, marker := range relevantMarkers {
		if strings.Contains(normalized, marker) {
			hasRelevant = true
			break
		}
	}
	if !hasRelevant {
		return nil
	}

	fact := strings.TrimSpace(trimmed)
	if len([]rune(fact)) > 220 {
		fact = string([]rune(fact)[:220]) + "..."
	}
	return []string{fact}
}

func appendMemoryFact(memory *domain.ChatMemory, fact string) {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return
	}
	normalized := normalizeUserText(fact)
	for _, existing := range memory.Facts {
		if normalizeUserText(existing) == normalized {
			return
		}
	}
	memory.Facts = append([]string{fact}, memory.Facts...)
	if len(memory.Facts) > 12 {
		memory.Facts = memory.Facts[:12]
	}
}

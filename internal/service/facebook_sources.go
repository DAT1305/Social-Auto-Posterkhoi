package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/facebookops"

	"github.com/google/uuid"
)

func (s *AdminService) CreateFacebookSourceRuleToChannel(ctx context.Context, sourcePageRef, targetChannelID, rewritePrompt string, pollIntervalSeconds int) (domain.FacebookSourceRule, error) {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return domain.FacebookSourceRule{}, err
	}
	if pollIntervalSeconds <= 0 {
		pollIntervalSeconds = 180
	}
	target, err := s.store.GetChannel(ctx, strings.TrimSpace(targetChannelID))
	if err != nil {
		return domain.FacebookSourceRule{}, err
	}
	rule := domain.FacebookSourceRule{
		WorkspaceID:         workspace.ID,
		SourcePageRef:       strings.TrimSpace(sourcePageRef),
		SourcePageName:      strings.TrimSpace(sourcePageRef),
		TargetChannelID:     target.ID,
		RewritePrompt:       strings.TrimSpace(rewritePrompt),
		PollIntervalSeconds: pollIntervalSeconds,
		Enabled:             true,
		NextPollAt:          time.Now().UTC(),
	}
	return s.store.UpsertFacebookSourceRule(ctx, rule)
}

func (s *AdminService) ListFacebookSourceRules(ctx context.Context) ([]domain.FacebookSourceRule, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return nil, err
	}
	return s.store.ListFacebookSourceRules(ctx, workspace.ID)
}

func (s *AdminService) PollFacebookSourceRules(ctx context.Context, batchSize int) error {
	if s.facebookOps == nil || !s.facebookOps.Enabled() {
		return nil
	}
	lockToken := uuid.NewString()
	rules, err := s.store.AcquireDueFacebookSourceRules(ctx, time.Now().UTC(), batchSize, lockToken)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if err := s.processFacebookSourceRule(ctx, rule); err != nil {
			nextPoll := time.Now().UTC().Add(time.Duration(max(60, rule.PollIntervalSeconds)) * time.Second)
			_ = s.store.ReleaseFacebookSourceRule(ctx, rule.ID, rule.LockToken, err.Error(), nextPoll)
		}
	}
	return nil
}

func (s *AdminService) processFacebookSourceRule(ctx context.Context, rule domain.FacebookSourceRule) error {
	workspace, err := s.EnsureWorkspace(ctx)
	if err != nil {
		return err
	}
	targetChannel, err := s.store.GetChannel(ctx, rule.TargetChannelID)
	if err != nil {
		return err
	}
	posts, err := s.listFacebookSourcePosts(ctx, workspace.ID, targetChannel, rule.SourcePageRef)
	if err != nil {
		return err
	}
	nextPoll := time.Now().UTC().Add(time.Duration(max(60, rule.PollIntervalSeconds)) * time.Second)
	if len(posts) == 0 {
		return s.store.AdvanceFacebookSourceRule(ctx, rule.ID, rule.LockToken, nextPoll, rule.LastSeenPostID, "")
	}
	if strings.TrimSpace(rule.LastSeenPostID) == "" {
		return s.store.AdvanceFacebookSourceRule(ctx, rule.ID, rule.LockToken, nextPoll, strings.TrimSpace(posts[0].ID), "")
	}

	newPosts := make([]struct {
		ID      string
		Text    string
		Image   string
		Created string
	}, 0, len(posts))
	newestSeen := strings.TrimSpace(rule.LastSeenPostID)
	for _, post := range posts {
		if strings.TrimSpace(post.ID) == "" {
			continue
		}
		if newestSeen != "" && strings.EqualFold(strings.TrimSpace(post.ID), newestSeen) {
			break
		}
		newPosts = append(newPosts, struct {
			ID      string
			Text    string
			Image   string
			Created string
		}{
			ID:      strings.TrimSpace(post.ID),
			Text:    strings.TrimSpace(post.Message),
			Image:   strings.TrimSpace(post.FullPicture),
			Created: strings.TrimSpace(post.CreatedTime),
		})
	}
	if len(newPosts) == 0 {
		return s.store.AdvanceFacebookSourceRule(ctx, rule.ID, rule.LockToken, nextPoll, strings.TrimSpace(posts[0].ID), "")
	}

	for idx := len(newPosts) - 1; idx >= 0; idx-- {
		item := newPosts[idx]
		if strings.TrimSpace(item.Text) == "" && strings.TrimSpace(item.Image) == "" {
			continue
		}
		sourceRule := domain.SourceRule{
			SourceChatID:   rule.SourcePageRef,
			SourceChatName: firstNonEmpty(rule.SourcePageName, rule.SourcePageRef),
			SourceChatType: "facebook_public_page",
			RewritePrompt:  rule.RewritePrompt,
		}
		imageRefs := []string{}
		if strings.TrimSpace(item.Image) != "" {
			imageRefs = append(imageRefs, strings.TrimSpace(item.Image))
		}
		rewritten, err := s.agent.RewriteSourcePost(ctx, workspace, sourceRule, targetChannel, item.Text, imageRefs)
		if err != nil {
			return err
		}
		post := domain.ScheduledPost{
			WorkspaceID: workspace.ID,
			Source:      "facebook_source_rule",
			Status:      domain.PostStatusScheduled,
			Title:       strings.TrimSpace(rewritten.Title),
			Body:        strings.TrimSpace(rewritten.Body),
			ImageURLs:   append([]string{}, rewritten.ImageURLs...),
			Metadata: map[string]any{
				"facebook_source_rule_id": rule.ID,
				"source_page_ref":         rule.SourcePageRef,
				"source_page_name":        rule.SourcePageName,
				"source_post_id":          item.ID,
				"source_created_time":     item.Created,
				"rewrite_metadata":        rewritten.Metadata,
			},
			ScheduledAt: time.Now().UTC().Add(s.sourceRewriteDelay),
		}
		applyBrandProfileToPost(&post, []domain.Channel{targetChannel})
		if _, _, err := s.store.CreateScheduledPost(ctx, post, []string{targetChannel.ID}); err != nil {
			return err
		}
	}

	return s.store.AdvanceFacebookSourceRule(ctx, rule.ID, rule.LockToken, nextPoll, strings.TrimSpace(posts[0].ID), "")
}

func (s *AdminService) listFacebookSourcePosts(ctx context.Context, workspaceID string, preferred domain.Channel, sourcePageRef string) ([]facebookops.PagePost, error) {
	tokens, err := s.facebookReadTokens(ctx, workspaceID, preferred)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, token := range tokens {
		posts, err := s.facebookOps.ListPublicPagePosts(ctx, sourcePageRef, token, 5)
		if err == nil {
			return posts, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no usable facebook page token is available for source reading")
}

func (s *AdminService) facebookReadTokens(ctx context.Context, workspaceID string, preferred domain.Channel) ([]string, error) {
	var tokens []string
	if preferred.Kind == domain.ChannelKindFacebookPage {
		if token, ok := facebookChannelToken(preferred); ok {
			tokens = append(tokens, token)
		}
	}
	channels, err := s.store.ListActiveChannels(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	for _, token := range tokens {
		seen[token] = struct{}{}
	}
	for _, channel := range channels {
		if channel.Kind != domain.ChannelKindFacebookPage {
			continue
		}
		if token, ok := facebookChannelToken(channel); ok {
			if _, exists := seen[token]; exists {
				continue
			}
			seen[token] = struct{}{}
			tokens = append(tokens, token)
		}
	}
	if len(tokens) == 0 {
		return nil, fmt.Errorf("no usable facebook page token is available for source reading")
	}
	return tokens, nil
}

func facebookChannelToken(channel domain.Channel) (string, bool) {
	if channel.Config == nil {
		return "", false
	}
	key, _ := channel.Config["token_env_key"].(string)
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	token := strings.TrimSpace(os.Getenv(key))
	return token, token != ""
}

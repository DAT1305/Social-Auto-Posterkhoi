package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/websearch"
)

func (s *AdminService) CreatePostFromContent(ctx context.Context, title, body string, imageURLs, targetChannelIDs []string, publishNow bool, metadata map[string]any) (domain.ScheduledPost, []domain.PublishJob, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	channels, err := s.store.ListActiveChannels(ctx, workspace.ID)
	if err != nil {
		return domain.ScheduledPost{}, nil, err
	}
	if len(targetChannelIDs) == 0 {
		return domain.ScheduledPost{}, nil, fmt.Errorf("at least one target channel is required")
	}

	targets := filterChannelsByID(channels, targetChannelIDs)
	if len(targets) == 0 {
		return domain.ScheduledPost{}, nil, fmt.Errorf("no matching target channels found")
	}
	post := domain.ScheduledPost{
		WorkspaceID: workspace.ID,
		Source:      domain.PostSourceAgent,
		Status:      domain.PostStatusScheduled,
		Title:       strings.TrimSpace(title),
		Body:        strings.TrimSpace(body),
		ImageURLs:   append([]string{}, imageURLs...),
		Metadata:    cloneMap(metadata),
		ScheduledAt: time.Now().UTC().Add(5 * time.Minute),
	}
	if publishNow {
		post.ScheduledAt = time.Now().UTC()
	}
	applyBrandProfileToPost(&post, targets)
	return s.store.CreateScheduledPost(ctx, post, targetChannelIDs)
}

func (s *AdminService) GenerateABPostOptions(ctx context.Context, brief string, targetChannelIDs []string) (agent.ABResult, []domain.Channel, error) {
	workspace, err := s.store.GetWorkspaceByName(ctx, s.defaultWorkspace)
	if err != nil {
		return agent.ABResult{}, nil, err
	}
	channels, err := s.store.ListActiveChannels(ctx, workspace.ID)
	if err != nil {
		return agent.ABResult{}, nil, err
	}
	targets := filterChannelsByID(channels, targetChannelIDs)
	if len(targets) == 0 {
		return agent.ABResult{}, nil, fmt.Errorf("no matching target channels found")
	}
	result, err := s.agent.GenerateABOptions(ctx, workspace, targets, s.brandAwareBrief(brief, targets))
	if err != nil {
		return agent.ABResult{}, nil, err
	}
	return result, targets, nil
}

func (s *AdminService) HuntHotTopics(ctx context.Context, query string, count int) ([]agent.TopicIdea, []websearch.Result, []websearch.Article, error) {
	if s.webSearch == nil || !s.webSearch.Enabled() {
		return nil, nil, nil, fmt.Errorf("web search is not configured")
	}
	results, err := s.webSearch.Search(ctx, strings.TrimSpace(query), "news", max(5, count+2))
	if err != nil {
		return nil, nil, nil, err
	}
	articles := make([]websearch.Article, 0, min(len(results), 3))
	for _, result := range results {
		if len(articles) >= 3 {
			break
		}
		article, err := s.webSearch.FetchArticle(ctx, result.URL)
		if err != nil {
			continue
		}
		articles = append(articles, article)
	}
	ideas, err := s.agent.GenerateTopicIdeas(ctx, query, results, articles, count)
	if err != nil {
		return nil, results, articles, err
	}
	return ideas, results, articles, nil
}

func filterChannelsByID(channels []domain.Channel, ids []string) []domain.Channel {
	set := map[string]struct{}{}
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	out := make([]domain.Channel, 0, len(ids))
	for _, channel := range channels {
		if _, ok := set[channel.ID]; ok {
			out = append(out, channel)
		}
	}
	return out
}

func cloneMap(input map[string]any) map[string]any {
	if input == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

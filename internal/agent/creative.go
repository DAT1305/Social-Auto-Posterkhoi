package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/websearch"
)

type ABOption struct {
	Label     string         `json:"label"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	ImageURLs []string       `json:"image_urls"`
	Metadata  map[string]any `json:"metadata"`
	Rationale string         `json:"rationale"`
}

type ABResult struct {
	VariantA    ABOption `json:"variant_a"`
	VariantB    ABOption `json:"variant_b"`
	Winner      string   `json:"winner"`
	WinnerWhy   string   `json:"winner_why"`
	TargetLabel string   `json:"target_label"`
}

type TopicIdea struct {
	Title        string   `json:"title"`
	Angle        string   `json:"angle"`
	Brief        string   `json:"brief"`
	TargetFit    string   `json:"target_fit"`
	SourceTitles []string `json:"source_titles"`
}

func (c *Client) GenerateABOptions(ctx context.Context, workspace domain.Workspace, targets []domain.Channel, brief string) (ABResult, error) {
	targetLines := make([]string, 0, len(targets))
	for _, target := range targets {
		targetLines = append(targetLines, fmt.Sprintf("- [%s] %s (%s)", target.Kind, target.Name, target.ID))
	}
	agentsGuide, systemSkillBlock, userSkillBlock := c.PromptSkillInstructions(brief + " ab testing")
	promptSections := []string{
		"You create two distinct social copy variants and choose the stronger one.",
		"Return raw JSON only with keys: variant_a, variant_b, winner, winner_why, target_label.",
		"Each variant must include: label, title, body, image_urls, metadata, rationale.",
		"Variant A should be calmer and editorial. Variant B should be hook-first but still policy-safe.",
		"Winner must be exactly A or B.",
	}
	if strings.TrimSpace(agentsGuide) != "" {
		promptSections = append(promptSections, "AGENTS.md guidance:\n"+strings.TrimSpace(agentsGuide))
	}
	if strings.TrimSpace(systemSkillBlock) != "" {
		promptSections = append(promptSections, systemSkillBlock)
	}
	if strings.TrimSpace(userSkillBlock) != "" {
		promptSections = append(promptSections, userSkillBlock)
	}
	resp, err := c.chat(ctx, chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: strings.Join(promptSections, "\n\n")},
			{Role: "user", Content: fmt.Sprintf("Workspace timezone: %s\nTargets:\n%s\n\nBrief:\n%s", workspace.Timezone, strings.Join(targetLines, "\n"), strings.TrimSpace(brief))},
		},
	})
	if err != nil {
		return ABResult{}, err
	}
	if len(resp.Choices) == 0 {
		return ABResult{}, fmt.Errorf("agent returned no choices")
	}
	var result ABResult
	if err := unmarshalLooseJSON(resp.Choices[0].Message.Content, &result); err != nil {
		repaired, repairErr := c.repairCreativeJSON(ctx, resp.Choices[0].Message.Content, "Return one valid JSON object with keys variant_a, variant_b, winner, winner_why, target_label.")
		if repairErr != nil {
			return ABResult{}, err
		}
		if err := unmarshalLooseJSON(repaired, &result); err != nil {
			return ABResult{}, err
		}
	}
	if strings.TrimSpace(result.VariantA.Body) == "" || strings.TrimSpace(result.VariantB.Body) == "" {
		return ABResult{}, fmt.Errorf("agent returned empty A/B copy")
	}
	if result.VariantA.Metadata == nil {
		result.VariantA.Metadata = map[string]any{}
	}
	if result.VariantB.Metadata == nil {
		result.VariantB.Metadata = map[string]any{}
	}
	return result, nil
}

func (c *Client) GenerateTopicIdeas(ctx context.Context, query string, results []websearch.Result, articles []websearch.Article, count int) ([]TopicIdea, error) {
	if count <= 0 {
		count = 3
	}
	rawResults, _ := json.Marshal(results)
	rawArticles, _ := json.Marshal(articles)
	prompt := strings.Join([]string{
		"You are a topic hunter for social content planning.",
		"Use the search results and fetched articles to propose timely post ideas.",
		fmt.Sprintf("Return raw JSON only as an array with at most %d items.", count),
		"Each item must have keys: title, angle, brief, target_fit, source_titles.",
		"Keep each brief concise and actionable for a social post workflow.",
	}, "\n")
	resp, err := c.chat(ctx, chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: prompt},
			{Role: "user", Content: fmt.Sprintf("Query: %s\nSearch results: %s\nFetched articles: %s", strings.TrimSpace(query), string(rawResults), string(rawArticles))},
		},
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("agent returned no choices")
	}
	var ideas []TopicIdea
	if err := unmarshalLooseJSON(resp.Choices[0].Message.Content, &ideas); err != nil {
		repaired, repairErr := c.repairCreativeJSON(ctx, resp.Choices[0].Message.Content, "Return one valid JSON array of topic idea objects.")
		if repairErr != nil {
			return nil, err
		}
		if err := unmarshalLooseJSON(repaired, &ideas); err != nil {
			return nil, err
		}
	}
	return ideas, nil
}

func unmarshalLooseJSON(raw string, out any) error {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	return json.Unmarshal([]byte(strings.TrimSpace(cleaned)), out)
}

func (c *Client) repairCreativeJSON(ctx context.Context, raw, shape string) (string, error) {
	resp, err := c.chat(ctx, chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: "You repair malformed JSON. Return only valid JSON and no markdown. " + strings.TrimSpace(shape)},
			{Role: "user", Content: raw},
		},
	})
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("repair returned no choices")
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/timing"
)

type Client struct {
	baseURL         string
	apiKey          string
	model           string
	httpClient      *http.Client
	now             func() time.Time
	systemSkillsDir string
	userSkillsDir   string
	agentsGuidePath string
	skillsMu        sync.RWMutex
	systemSkills    []skill
	userSkills      []skill
	agentsGuide     string
}

type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ToolSpec struct {
	Name        string
	Description string
	Parameters  map[string]any
}

type ToolInvocation struct {
	ID        string
	Name      string
	Arguments string
}

type RunToolChatOptions struct {
	OnFinalDelta func(string) error
}

func NewClient(baseURL, apiKey, model string, timeout time.Duration, systemSkillsDir string) *Client {
	client := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		now:             time.Now,
		systemSkillsDir: strings.TrimSpace(systemSkillsDir),
	}
	client.ReloadSkills()
	return client
}

func (c *Client) ConfigurePromptSources(userSkillsDir, agentsGuidePath string) {
	c.skillsMu.Lock()
	defer c.skillsMu.Unlock()
	c.userSkillsDir = strings.TrimSpace(userSkillsDir)
	c.agentsGuidePath = strings.TrimSpace(agentsGuidePath)
}

func (c *Client) LoadedSkills() []SkillInfo {
	systemSkills, userSkills, _ := c.snapshotPromptAssets()
	combined := append([]skill{}, defaultSkills...)
	combined = append(combined, systemSkills...)
	combined = append(combined, userSkills...)
	out := make([]SkillInfo, 0, len(combined))
	for _, item := range combined {
		out = append(out, SkillInfo{
			Name:        item.Name,
			Description: item.Description,
		})
	}
	return out
}

func (c *Client) ReloadSkills() {
	c.skillsMu.Lock()
	defer c.skillsMu.Unlock()
	c.systemSkills = loadSkillsFromDir(c.systemSkillsDir, "system")
	c.userSkills = loadSkillsFromDir(c.userSkillsDir, "user")
	c.agentsGuide = loadAgentsGuide(c.agentsGuidePath)
}

func (c *Client) snapshotPromptAssets() ([]skill, []skill, string) {
	c.skillsMu.RLock()
	defer c.skillsMu.RUnlock()
	return append([]skill{}, c.systemSkills...), append([]skill{}, c.userSkills...), c.agentsGuide
}

func (c *Client) PromptContext(userPrompt string) (string, []SkillInfo, []SkillInfo) {
	systemSkills, userSkills, agentsGuide := c.snapshotPromptAssets()
	selectedSystemSkills, selectedUserSkills := selectRelevantSkills(systemSkills, userSkills, userPrompt)
	toInfo := func(items []skill) []SkillInfo {
		out := make([]SkillInfo, 0, len(items))
		for _, item := range items {
			out = append(out, SkillInfo{Name: item.Name, Description: item.Description})
		}
		return out
	}
	return agentsGuide, toInfo(selectedSystemSkills), toInfo(selectedUserSkills)
}

func (c *Client) PromptSkillInstructions(userPrompt string) (string, string, string) {
	systemSkills, userSkills, agentsGuide := c.snapshotPromptAssets()
	selectedSystemSkills, selectedUserSkills := selectRelevantSkills(systemSkills, userSkills, userPrompt)
	return agentsGuide, renderSkillInstructionBlock("System skills", selectedSystemSkills), renderSkillInstructionBlock("User skills", selectedUserSkills)
}

func renderSkillInstructionBlock(title string, skills []skill) string {
	if len(skills) == 0 {
		return ""
	}
	lines := []string{title + ":"}
	for _, item := range skills {
		lines = append(lines, "- "+item.Name+": "+item.Description)
	}
	lines = append(lines, "")
	for _, item := range skills {
		if strings.TrimSpace(item.Instructions) == "" {
			continue
		}
		lines = append(lines, "["+item.Name+"]", item.Instructions)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (c *Client) GeneratePlan(ctx context.Context, workspace domain.Workspace, channels []domain.Channel, brief string) (domain.PostPlan, map[string]any, error) {
	systemSkills, userSkills, agentsGuide := c.snapshotPromptAssets()
	selectedSystemSkills, selectedUserSkills := selectRelevantSkills(systemSkills, userSkills, brief)
	content, metadata, err := c.RunToolChat(
		ctx,
		buildSystemPrompt(workspace.Timezone, agentsGuide, brief, selectedSystemSkills, selectedUserSkills),
		fmt.Sprintf("Workspace: %s\nTimezone: %s\nBrief: %s", workspace.Name, workspace.Timezone, brief),
		[]ToolSpec{
			{
				Name:        "list_channels",
				Description: "List active target channels available for scheduling.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			{
				Name:        "find_available_slots",
				Description: "Suggest several upcoming schedule slots in the workspace timezone.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
		},
		func(invocation ToolInvocation) (string, error) {
			toolCall := toolCall{ID: invocation.ID}
			toolCall.Function.Name = invocation.Name
			toolCall.Function.Arguments = invocation.Arguments
			return c.runTool(toolCall, workspace, channels)
		},
	)
	if err != nil {
		return domain.PostPlan{}, metadata, err
	}

	plan, err := parsePlan(content)
	if err != nil {
		return domain.PostPlan{}, metadata, err
	}
	return plan, metadata, nil
}

func (c *Client) RunToolChat(ctx context.Context, systemPrompt, userPrompt string, tools []ToolSpec, executor func(ToolInvocation) (string, error)) (string, map[string]any, error) {
	return c.runToolChat(ctx, systemPrompt, userPrompt, tools, executor, RunToolChatOptions{})
}

func (c *Client) RunToolChatStream(ctx context.Context, systemPrompt, userPrompt string, tools []ToolSpec, executor func(ToolInvocation) (string, error), options RunToolChatOptions) (string, map[string]any, error) {
	return c.runToolChat(ctx, systemPrompt, userPrompt, tools, executor, options)
}

func (c *Client) runToolChat(ctx context.Context, systemPrompt, userPrompt string, tools []ToolSpec, executor func(ToolInvocation) (string, error), options RunToolChatOptions) (string, map[string]any, error) {
	messages := []chatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}

	requestTools := make([]toolDefinition, 0, len(tools))
	for _, tool := range tools {
		requestTools = append(requestTools, toolDefinition{
			Type: "function",
			Function: functionDefinition{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  tool.Parameters,
			},
		})
	}

	metadata := map[string]any{
		"tool_calls": []map[string]any{},
	}

	for range 10 {
		req := chatRequest{
			Model:    c.model,
			Messages: messages,
			Tools:    requestTools,
		}
		var (
			choice chatMessage
			err    error
		)
		if options.OnFinalDelta != nil {
			choice, err = c.chatStream(ctx, req, options.OnFinalDelta)
			if err == nil && len(choice.ToolCalls) == 0 && strings.TrimSpace(choice.Content) == "" {
				var resp chatResponse
				resp, err = c.chat(ctx, req)
				if err == nil {
					if len(resp.Choices) == 0 {
						err = fmt.Errorf("agent returned no choices")
					} else {
						choice = resp.Choices[0].Message
						if options.OnFinalDelta != nil && strings.TrimSpace(choice.Content) != "" {
							if deltaErr := options.OnFinalDelta(choice.Content); deltaErr != nil {
								err = deltaErr
							}
						}
					}
				}
			}
		} else {
			var resp chatResponse
			resp, err = c.chat(ctx, req)
			if err == nil {
				if len(resp.Choices) == 0 {
					err = fmt.Errorf("agent returned no choices")
				} else {
					choice = resp.Choices[0].Message
				}
			}
		}
		if err != nil {
			return "", metadata, err
		}
		if len(choice.ToolCalls) > 0 {
			var execErr error
			messages, execErr = c.executeToolCalls(messages, metadata, choice, executor)
			if execErr != nil {
				return "", metadata, execErr
			}
			continue
		}

		if fallbackCalls := parseFallbackToolCalls(choice.Content); len(fallbackCalls) > 0 {
			choice.ToolCalls = fallbackCalls
			var execErr error
			messages, execErr = c.executeToolCalls(messages, metadata, choice, executor)
			if execErr != nil {
				return "", metadata, execErr
			}
			continue
		}

		metadata["final_message"] = choice.Content
		return strings.TrimSpace(choice.Content), metadata, nil
	}

	return "", metadata, fmt.Errorf("agent did not finish after tool call rounds")
}

func (c *Client) executeToolCalls(messages []chatMessage, metadata map[string]any, choice chatMessage, executor func(ToolInvocation) (string, error)) ([]chatMessage, error) {
	messages = append(messages, choice)
	for _, call := range choice.ToolCalls {
		invocation := ToolInvocation{
			ID:        call.ID,
			Name:      call.Function.Name,
			Arguments: call.Function.Arguments,
		}
		result, err := executor(invocation)
		if err != nil {
			return nil, err
		}
		metadata["tool_calls"] = append(metadata["tool_calls"].([]map[string]any), map[string]any{
			"name": invocation.Name,
			"args": invocation.Arguments,
		})
		messages = append(messages, chatMessage{
			Role:       "tool",
			ToolCallID: invocation.ID,
			Name:       invocation.Name,
			Content:    result,
		})
	}
	return messages, nil
}

func parseFallbackToolCalls(content string) []toolCall {
	cleaned := strings.TrimSpace(content)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)

	var single struct {
		ToolName  string         `json:"tool_name"`
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(cleaned), &single); err == nil {
		name := strings.TrimSpace(single.ToolName)
		if name == "" {
			name = strings.TrimSpace(single.Name)
		}
		if name != "" {
			args, _ := json.Marshal(single.Arguments)
			call := toolCall{ID: "fallback-tool-call", Type: "function"}
			call.Function.Name = name
			call.Function.Arguments = string(args)
			return []toolCall{call}
		}
	}

	var list struct {
		ToolCalls []struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal([]byte(cleaned), &list); err == nil && len(list.ToolCalls) > 0 {
		calls := make([]toolCall, 0, len(list.ToolCalls))
		for i, item := range list.ToolCalls {
			if strings.TrimSpace(item.Name) == "" {
				continue
			}
			args, _ := json.Marshal(item.Arguments)
			call := toolCall{ID: fmt.Sprintf("fallback-tool-call-%d", i+1), Type: "function"}
			call.Function.Name = item.Name
			call.Function.Arguments = string(args)
			calls = append(calls, call)
		}
		return calls
	}

	return nil
}

func (c *Client) runTool(toolCall toolCall, workspace domain.Workspace, channels []domain.Channel) (string, error) {
	switch toolCall.Function.Name {
	case "list_channels":
		type channelView struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
			Name string `json:"name"`
		}
		items := make([]channelView, 0, len(channels))
		for _, channel := range channels {
			items = append(items, channelView{ID: channel.ID, Kind: channel.Kind, Name: channel.Name})
		}
		payload, err := json.Marshal(items)
		return string(payload), err
	case "find_available_slots":
		loc, err := time.LoadLocation(workspace.Timezone)
		if err != nil {
			loc = time.UTC
		}
		slots := timing.SuggestedSlots(c.now(), workspace.Timezone, 6)
		items := make([]string, 0, len(slots))
		for _, slot := range slots {
			items = append(items, slot.In(loc).Format(time.RFC3339))
		}
		payload, err := json.Marshal(items)
		return string(payload), err
	default:
		return "", fmt.Errorf("unsupported tool call: %s", toolCall.Function.Name)
	}
}

func (c *Client) chat(ctx context.Context, req chatRequest) (chatResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return chatResponse{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return chatResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return chatResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return chatResponse{}, fmt.Errorf("agent returned status %d: %s", resp.StatusCode, string(payload))
	}

	var parsed chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return chatResponse{}, err
	}
	return parsed, nil
}

func (c *Client) chatStream(ctx context.Context, req chatRequest, onDelta func(string) error) (chatMessage, error) {
	req.Stream = true

	body, err := json.Marshal(req)
	if err != nil {
		return chatMessage{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return chatMessage{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return chatMessage{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return chatMessage{}, fmt.Errorf("agent returned status %d: %s", resp.StatusCode, string(payload))
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return chatMessage{}, err
	}

	if choice, ok, err := parseNonStreamedChoice(raw, onDelta); ok || err != nil {
		return choice, err
	}
	return parseStreamedChatResponse(bytes.NewReader(raw), onDelta)
}

func parsePlan(raw string) (domain.PostPlan, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")

	var plan domain.PostPlan
	if err := json.Unmarshal([]byte(strings.TrimSpace(cleaned)), &plan); err != nil {
		return domain.PostPlan{}, fmt.Errorf("parse agent plan: %w", err)
	}
	if strings.TrimSpace(plan.Body) == "" {
		return domain.PostPlan{}, fmt.Errorf("agent plan body is empty")
	}
	if len(plan.TargetChannelIDs) == 0 {
		return domain.PostPlan{}, fmt.Errorf("agent plan has no target channels")
	}
	if plan.ScheduledAt == "" {
		return domain.PostPlan{}, fmt.Errorf("agent plan missing scheduled_at")
	}
	if plan.Metadata == nil {
		plan.Metadata = map[string]any{}
	}
	return plan, nil
}

func (c *Client) RewriteSourcePost(ctx context.Context, workspace domain.Workspace, sourceRule domain.SourceRule, targetChannel domain.Channel, sourceText string, imageRefs []string) (domain.RewrittenPost, error) {
	formatRules := []string{
		"- Rewrite the text so it feels original, cleaner, and suitable for reposting.",
		"- Preserve the core meaning.",
		"- Keep the output concise and ready to publish.",
		"- If source images exist and no change is needed, keep them in image_urls.",
		"- Do not mention internal tool usage.",
		"- Output raw JSON only.",
	}
	targetPromptName := "social"
	if targetChannel.Kind == domain.ChannelKindTelegram {
		targetPromptName = "Telegram"
		formatRules = append(formatRules,
			"- Target platform is Telegram. Make the body visually stronger using safe Telegram HTML tags only when useful.",
			"- Allowed Telegram HTML tags: <b>, <i>, <u>, <s>, <blockquote>, <tg-spoiler>, <code>, <pre>, <a href=\"...\">.",
			"- Keep HTML well-formed and light; do not wrap the whole post in tags.",
			"- Prefer a strong hook, short sections, and 1 call-to-action line.",
			"- Pick the best matching Telegram style pack for the content: giveaway_blast, sale_drop, news_flash, news_deep_dive, quick_roundup, or soft_promo.",
			"- giveaway_blast: strong reward hook, benefit line, short steps, CTA.",
			"- sale_drop: urgency hook, what is available, why it matters, CTA.",
			"- news_flash: alert hook, what happened, why users should care, next step.",
			"- news_deep_dive: medium-form news post with 5-8 short sections, 2-3 key takeaways, and a clear impact angle.",
			"- quick_roundup: 3 short points with a compact summary tone.",
			"- soft_promo: lighter promo tone with less hype and cleaner spacing.",
			"- Avoid copying source links, source @usernames, winner lists, or source branding unless the rewrite prompt explicitly asks to keep them.",
			"- Prefer generic CTA text instead of forwarding other people's usernames or channels.",
			"- Set metadata.telegram_parse_mode to HTML.",
		)
		if strings.EqualFold(strings.TrimSpace(sourceRule.SourceChatType), "web") {
			formatRules = append(formatRules,
				"- Because this source is from the web/news, default to news_deep_dive instead of a short alert unless the user explicitly asked for a brief version.",
				"- Make the post longer than a flash alert: usually 5-8 short paragraphs or sections.",
				"- Include: (1) what happened, (2) why it matters, (3) likely impact or takeaway.",
				"- Do not sound like a copy of the article; rewrite it into a channel-friendly summary with context.",
			)
		}
	} else if targetChannel.Kind == domain.ChannelKindFacebookPage || targetChannel.Kind == domain.ChannelKindFacebookPersonal {
		targetPromptName = "Facebook"
		formatRules = append(formatRules,
			"- Target platform is Facebook. Write in a native Facebook Page style, not a plain text dump.",
			"- Pick the best matching Facebook style pack for the content: facebook_news_brief, facebook_story_drop, facebook_deep_story, or facebook_safe_promo.",
			"- facebook_news_brief: one clean hook, quick context, 2-3 compact bullets, calm close.",
			"- facebook_story_drop: stronger narrative hook, 4-6 short paragraphs, smoother pacing.",
			"- facebook_deep_story: medium-form post with context, key update, why it matters, and what to watch next.",
			"- facebook_safe_promo: cleaner promo tone with restrained claims and no spammy urgency.",
			"- Default to facebook_deep_story for web/news content unless the user explicitly wants a short update.",
			"- Use short paragraphs and occasional bullets; avoid one dense block.",
			"- Keep emoji usage light and intentional, usually 0-3 total.",
			"- Do not use engagement bait, fake urgency, unverifiable claims, or manipulative giveaway language.",
			"- Do not copy source links, source @handles, source branding, or long headline phrasing unless explicitly requested.",
			"- Add a short source note when the source is from the web.",
		)
		if strings.EqualFold(strings.TrimSpace(sourceRule.SourceChatType), "web") {
			formatRules = append(formatRules,
				"- Because this source is from the web/news, make the post feel editorial and readable on Facebook.",
				"- Include: what happened, why it matters to gamers, and one grounded takeaway.",
			)
		}
	}
	prompt := strings.TrimSpace(fmt.Sprintf(`
You rewrite %s source content for reposting.
Return a single JSON object with keys:
- title
- body
- image_urls
- metadata

Rules:
%s

Workspace timezone: %s
Source chat: %s (%s)
Target channel: %s (%s)
Target brand memory:
%s
Custom rewrite instruction: %s
Source text:
%s
`, targetPromptName, strings.Join(formatRules, "\n"), workspace.Timezone, sourceRule.SourceChatName, sourceRule.SourceChatID, targetChannel.Name, targetChannel.ID, renderChannelBrandMemory(targetChannel), sourceRule.RewritePrompt, sourceText))

	content, _, err := c.RunToolChat(ctx, prompt, fmt.Sprintf("Source images: %s", strings.Join(imageRefs, ", ")), nil, func(ToolInvocation) (string, error) {
		return "", nil
	})
	if err != nil {
		return fallbackRewrittenPost(targetChannel, sourceText, imageRefs), nil
	}

	rewritten, err := parseRewrittenPost(content)
	if err != nil {
		repaired, repairErr := c.repairRewrittenJSON(ctx, content)
		if repairErr == nil {
			rewritten, err = parseRewrittenPost(repaired)
		}
	}
	if err != nil {
		return fallbackRewrittenPost(targetChannel, sourceText, imageRefs), nil
	}
	if strings.TrimSpace(rewritten.Body) == "" {
		return fallbackRewrittenPost(targetChannel, sourceText, imageRefs), nil
	}
	if len(rewritten.ImageURLs) == 0 && len(imageRefs) > 0 {
		rewritten.ImageURLs = append([]string{}, imageRefs...)
	}
	if rewritten.Metadata == nil {
		rewritten.Metadata = map[string]any{}
	}
	if targetChannel.Kind == domain.ChannelKindTelegram {
		if _, ok := rewritten.Metadata["telegram_parse_mode"]; !ok {
			rewritten.Metadata["telegram_parse_mode"] = "HTML"
		}
	}
	return rewritten, nil
}

func renderChannelBrandMemory(channel domain.Channel) string {
	if channel.Config == nil {
		return "(none)"
	}
	raw, _ := channel.Config["brand_profile"].(map[string]any)
	if raw == nil {
		return "(none)"
	}
	lines := make([]string, 0, 4)
	if tone := strings.TrimSpace(fmt.Sprint(raw["tone"])); tone != "" {
		lines = append(lines, "- tone: "+tone)
	}
	if style := strings.TrimSpace(fmt.Sprint(raw["style"])); style != "" {
		lines = append(lines, "- style: "+style)
	}
	if cta := strings.TrimSpace(fmt.Sprint(raw["cta"])); cta != "" {
		lines = append(lines, "- preferred_cta: "+cta)
	}
	if items, ok := raw["banned_words"].([]any); ok && len(items) > 0 {
		values := make([]string, 0, len(items))
		for _, item := range items {
			if value := strings.TrimSpace(fmt.Sprint(item)); value != "" {
				values = append(values, value)
			}
		}
		if len(values) > 0 {
			lines = append(lines, "- banned_words: "+strings.Join(values, ", "))
		}
	}
	if len(lines) == 0 {
		return "(none)"
	}
	return strings.Join(lines, "\n")
}

func parseRewrittenPost(raw string) (domain.RewrittenPost, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")

	var rewritten domain.RewrittenPost
	if err := json.Unmarshal([]byte(strings.TrimSpace(cleaned)), &rewritten); err != nil {
		return domain.RewrittenPost{}, fmt.Errorf("parse rewritten post: %w", err)
	}
	return rewritten, nil
}

func (c *Client) repairRewrittenJSON(ctx context.Context, raw string) (string, error) {
	system := "You repair malformed JSON. Return only one valid JSON object. Do not add markdown."
	user := fmt.Sprintf(`Repair this into valid JSON with keys title, body, image_urls, metadata:

%s`, raw)
	resp, err := c.chat(ctx, chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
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

func fallbackRewrittenPost(targetChannel domain.Channel, sourceText string, imageRefs []string) domain.RewrittenPost {
	lines := strings.Split(strings.ReplaceAll(sourceText, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") || strings.Contains(line, "@") {
			continue
		}
		cleaned = append(cleaned, line)
		if len(cleaned) >= 4 {
			break
		}
	}

	hook := "Cap nhat moi"
	if len(cleaned) > 0 {
		hook = cleaned[0]
	}
	if len([]rune(hook)) > 70 {
		hook = string([]rune(hook)[:70]) + "..."
	}

	bodyLines := []string{fmt.Sprintf("<b>%s</b>", hook)}
	for _, line := range cleaned[1:] {
		bodyLines = append(bodyLines, line)
	}
	if len(bodyLines) == 1 {
		bodyLines = append(bodyLines, "Noi dung da duoc rut gon de dang lai len kenh Telegram.")
	}
	bodyLines = append(bodyLines, "Tham gia ngay de khong bo lo dot cap nhat tiep theo.")

	metadata := map[string]any{}
	if targetChannel.Kind == domain.ChannelKindTelegram {
		metadata["telegram_parse_mode"] = "HTML"
	}
	return domain.RewrittenPost{
		Title:     hook,
		Body:      strings.Join(bodyLines, "\n\n"),
		ImageURLs: append([]string{}, imageRefs...),
		Metadata:  metadata,
	}
}

type chatRequest struct {
	Model    string           `json:"model"`
	Messages []chatMessage    `json:"messages"`
	Tools    []toolDefinition `json:"tools,omitempty"`
	Stream   bool             `json:"stream,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	Name       string     `json:"name,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
}

type toolDefinition struct {
	Type     string             `json:"type"`
	Function functionDefinition `json:"function"`
}

type functionDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Role      string                `json:"role,omitempty"`
			Content   string                `json:"content,omitempty"`
			ToolCalls []streamToolCallDelta `json:"tool_calls,omitempty"`
		} `json:"delta"`
	} `json:"choices"`
}

type streamToolCallDelta struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

func parseStreamedChatResponse(body io.Reader, onDelta func(string) error) (chatMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	message := chatMessage{Role: "assistant"}
	toolCalls := []toolCall{}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}

		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta
		if delta.Role != "" {
			message.Role = delta.Role
		}
		if delta.Content != "" {
			message.Content += delta.Content
			if onDelta != nil {
				if err := onDelta(delta.Content); err != nil {
					return chatMessage{}, err
				}
			}
		}
		for _, callDelta := range delta.ToolCalls {
			index := len(toolCalls)
			if callDelta.Index != nil && *callDelta.Index >= 0 {
				index = *callDelta.Index
			}
			for len(toolCalls) <= index {
				toolCalls = append(toolCalls, toolCall{})
			}
			current := &toolCalls[index]
			if callDelta.ID != "" {
				current.ID = callDelta.ID
			}
			if callDelta.Type != "" {
				current.Type = callDelta.Type
			}
			if callDelta.Function.Name != "" {
				current.Function.Name += callDelta.Function.Name
			}
			if callDelta.Function.Arguments != "" {
				current.Function.Arguments += callDelta.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return chatMessage{}, err
	}

	if len(toolCalls) > 0 {
		message.ToolCalls = toolCalls
	}
	return message, nil
}

func parseNonStreamedChoice(raw []byte, onDelta func(string) error) (chatMessage, bool, error) {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") {
		return chatMessage{}, false, nil
	}

	var resp chatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return chatMessage{}, false, nil
	}
	if len(resp.Choices) == 0 {
		return chatMessage{}, true, fmt.Errorf("agent returned no choices")
	}
	choice := resp.Choices[0].Message
	if onDelta != nil && strings.TrimSpace(choice.Content) != "" {
		if err := onDelta(choice.Content); err != nil {
			return chatMessage{}, true, err
		}
	}
	return choice, true, nil
}

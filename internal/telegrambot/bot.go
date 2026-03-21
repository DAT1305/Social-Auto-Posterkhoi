package telegrambot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/notebooklmops"
	"autocontentuploadai/internal/service"
)

type Bot struct {
	token                 string
	admin                 *service.AdminService
	httpClient            *http.Client
	pollInterval          time.Duration
	offset                int64
	lastTelegramRefByChat map[string]string
}

type updatePayload struct {
	Result []telegramUpdate `json:"result"`
}

type telegramUpdate struct {
	UpdateID     int64               `json:"update_id"`
	Message      *telegramMessage    `json:"message,omitempty"`
	ChannelPost  *telegramMessage    `json:"channel_post,omitempty"`
	MyChatMember *telegramChatMember `json:"my_chat_member,omitempty"`
	ChatMember   *telegramChatMember `json:"chat_member,omitempty"`
}

type telegramMessage struct {
	MessageID int64           `json:"message_id"`
	Text      string          `json:"text"`
	Caption   string          `json:"caption"`
	Photo     []telegramPhoto `json:"photo"`
	Chat      telegramChat    `json:"chat"`
}

type telegramPhoto struct {
	FileID string `json:"file_id"`
}

type telegramChatMember struct {
	Chat          telegramChat `json:"chat"`
	OldChatMember struct {
		Status string `json:"status"`
	} `json:"old_chat_member"`
	NewChatMember struct {
		Status string `json:"status"`
	} `json:"new_chat_member"`
}

type telegramChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

type telegramAPIResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		MessageID int64 `json:"message_id"`
	} `json:"result"`
}

type telegramBotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func New(token string, admin *service.AdminService, pollInterval time.Duration) *Bot {
	return &Bot{
		token:        token,
		admin:        admin,
		pollInterval: pollInterval,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		lastTelegramRefByChat: map[string]string{},
	}
}

func (b *Bot) Run(ctx context.Context) error {
	if b.token == "" {
		return nil
	}
	_ = b.syncCommands(ctx)

	ticker := time.NewTicker(b.pollInterval)
	defer ticker.Stop()

	for {
		if err := b.pollOnce(ctx); err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (b *Bot) pollOnce(ctx context.Context) error {
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?timeout=1&offset=%d", b.token, b.offset)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("telegram getUpdates failed: %s", string(body))
	}

	var payload updatePayload
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return err
	}

	for _, update := range payload.Result {
		b.offset = update.UpdateID + 1
		switch {
		case update.Message != nil:
			chatID := strconv.FormatInt(update.Message.Chat.ID, 10)
			if err := b.handleMessage(ctx, update.Message.Chat, *update.Message); err != nil {
				if sendErr := b.sendMessage(ctx, chatID, fmt.Sprintf("Error: %v", err)); sendErr != nil {
					continue
				}
			}
		case update.ChannelPost != nil:
			if err := b.handleChannelPost(ctx, update.ChannelPost.Chat, *update.ChannelPost); err != nil {
				continue
			}
		case update.MyChatMember != nil:
			if err := b.handleChatMemberUpdate(ctx, *update.MyChatMember); err != nil {
				continue
			}
		case update.ChatMember != nil:
			if err := b.handleChatMemberUpdate(ctx, *update.ChatMember); err != nil {
				continue
			}
		}
	}
	return nil
}

func (b *Bot) syncCommands(ctx context.Context) error {
	commands := []telegramBotCommand{
		{Command: "start", Description: "Show help and main commands"},
		{Command: "help", Description: "Show help and main commands"},
		{Command: "health", Description: "Check bot and backend health"},
		{Command: "workspace", Description: "Show workspace status"},
		{Command: "channels", Description: "List configured destinations"},
		{Command: "queue", Description: "Show scheduled posts"},
		{Command: "schedule", Description: "Create a scheduled post from a brief"},
		{Command: "cron_to", Description: "Create a recurring cron post rule"},
		{Command: "cron_rules", Description: "List recurring cron rules"},
		{Command: "source_to", Description: "Track Telegram source to one destination"},
		{Command: "facebook_source_to", Description: "Track a public Facebook page to one destination"},
		{Command: "facebook_sources", Description: "List Facebook source tracking rules"},
		{Command: "facebook_posts", Description: "List recent posts from a configured page"},
		{Command: "facebook_comment_latest", Description: "Comment on the latest page post"},
		{Command: "brand_profile", Description: "Show destination brand memory"},
		{Command: "set_brand_profile", Description: "Set tone, style, CTA, banned words, auto comment"},
		{Command: "ab_post", Description: "Generate A/B variants and pick a winner"},
		{Command: "ab_publish", Description: "Publish the winning A/B variant now"},
		{Command: "topic_hunt", Description: "Find hot topics and post ideas from the web"},
		{Command: "memory", Description: "Show long-term chat memory"},
		{Command: "forget_memory", Description: "Clear long-term chat memory"},
		{Command: "skills", Description: "List loaded agent skills"},
		{Command: "notebooklm_health", Description: "Check NotebookLM status"},
		{Command: "notebooklm_notebooks", Description: "List NotebookLM notebooks"},
		{Command: "notebooklm_auth", Description: "Open NotebookLM login flow"},
	}
	payload, err := json.Marshal(map[string]any{
		"commands": commands,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("https://api.telegram.org/bot%s/setMyCommands", b.token), strings.NewReader(url.Values{"commands": {string(payload)}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("telegram setMyCommands failed: %s", string(body))
	}
	return nil
}

func (b *Bot) handleChannelPost(ctx context.Context, chat telegramChat, message telegramMessage) error {
	chatID := strconv.FormatInt(chat.ID, 10)
	name := preferredChatName(chat)
	if _, err := b.admin.EnsureTelegramChatConnected(ctx, chatID, name); err != nil {
		return err
	}
	_, err := b.admin.ProcessTelegramSourceMessage(ctx, chatID, name, chat.Type, message.MessageID, messageText(message), extractImageRefs(message))
	return err
}

func (b *Bot) handleChatMemberUpdate(ctx context.Context, update telegramChatMember) error {
	if !isActiveMembership(update.NewChatMember.Status) {
		return nil
	}

	chatID := strconv.FormatInt(update.Chat.ID, 10)
	name := preferredChatName(update.Chat)
	if _, err := b.admin.EnsureTelegramChatConnected(ctx, chatID, name); err != nil {
		return err
	}
	return nil
}

func (b *Bot) handleMessage(ctx context.Context, chat telegramChat, message telegramMessage) error {
	chatID := strconv.FormatInt(chat.ID, 10)
	text := strings.TrimSpace(messageText(message))
	if text == "" {
		if chat.Type != "private" {
			_, err := b.admin.ProcessTelegramSourceMessage(ctx, chatID, preferredChatName(chat), chat.Type, message.MessageID, "", extractImageRefs(message))
			return err
		}
		return nil
	}
	if chat.Type == "private" && wantsNotebookLMAuth(text) {
		go func() {
			_, _ = b.admin.NotebookLMSetupAuth(context.Background(), true)
		}()
		return b.sendMessage(ctx, chatID, "Dang mo NotebookLM login tren may chu chay bot. Sau khi dang nhap xong, dung /notebooklm_health de kiem tra lai.")
	}

	fields := strings.Fields(text)
	command := strings.ToLower(fields[0])

	switch command {
	case "/start", "/help":
		return b.sendMessage(ctx, chatID, strings.Join([]string{
			"Chat mode is enabled. You can ask naturally, for example:",
			"- hay ket noi chat nay de dang bai",
			"- len lich bai gioi thieu san pham luc 8h toi",
			"- mirror kenh -100xxx sang chat nay",
			"- xem queue",
			"",
			"Fallback commands:",
			"/health",
			"/notebooklm_health",
			"/notebooklm_tools",
			"/notebooklm_notebooks",
			"/notebooklm_sessions",
			"/notebooklm_stats",
			"/notebooklm_call <tool_name> [json_args]",
			"/notebooklm_auth",
			"/workspace",
			"/skills",
			"/system_skills",
			"/skill_installer <skill_name>",
			"/skill_creator <name> | <description> | <instructions>",
			"/channels",
			"/memory",
			"/remember <text>",
			"/forget_memory",
			"/queue",
			"/schedule <brief>",
			"/connect_telegram <name> <chat_id>",
			"/mirror_here <source_chat_id> [rewrite_prompt]",
			"/mirror_to <source_chat_id> <target_channel_id> [rewrite_prompt]",
			"/leave_telegram <ref>",
			"/mirrors",
			"/connect_facebook_page <name> <target_id> <token_env_key>",
			"/connect_facebook_group <name> <target_id> <token_env_key>",
			"/connect_facebook_personal <name> <profile_id>",
			"/facebook_source_to <source_page_ref> <target_channel_id> [rewrite_prompt]",
			"/facebook_sources",
			"/source_to <source_ref> <target_channel_id> [rewrite_prompt]",
			"/brand_profile <channel_id>",
			"/set_brand_profile <channel_id> | tone=... | style=... | cta=... | banned=a,b | comment=...",
			"/ab_post <target_channel_id> | <brief>",
			"/ab_publish <target_channel_id> | <brief>",
			"/topic_hunt <query>",
			"/cron_to <target_channel_id> | <cron_expr> | <message>",
			"/cron_rules",
			"/facebook_posts <channel_id> [limit]",
			"/facebook_comment_latest <channel_id> <message>",
			"/retry <job_id>",
			"/cancel <post_id>",
		}, "\n"))
	case "/health":
		if err := b.admin.Health(ctx); err != nil {
			return b.sendMessage(ctx, chatID, "health: not ready - "+err.Error())
		}
		return b.sendMessage(ctx, chatID, "health: ready")
	case "/notebooklm_health":
		payload, err := b.admin.NotebookLMHealth(ctx)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, renderNotebookLMHealth(payload))
	case "/notebooklm_tools":
		tools, err := b.admin.NotebookLMListTools(ctx)
		if err != nil {
			return err
		}
		if len(tools) == 0 {
			return b.sendMessage(ctx, chatID, "NotebookLM: no MCP tools exposed")
		}
		lines := []string{"NotebookLM MCP tools:"}
		for _, tool := range tools {
			lines = append(lines, "- "+tool.Name)
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/notebooklm_notebooks":
		result, err := b.admin.NotebookLMListNotebooks(ctx)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, renderNotebookLMToolResult(result))
	case "/notebooklm_sessions":
		result, err := b.admin.NotebookLMCallTool(ctx, "list_sessions", map[string]any{})
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, renderNotebookLMToolResult(result))
	case "/notebooklm_stats":
		result, err := b.admin.NotebookLMCallTool(ctx, "get_library_stats", map[string]any{})
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, renderNotebookLMToolResult(result))
	case "/notebooklm_call":
		toolName, args, err := splitNotebookLMCallArgs(text)
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /notebooklm_call <tool_name> [json_args]")
		}
		result, err := b.admin.NotebookLMCallTool(ctx, toolName, args)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, renderNotebookLMToolResult(result))
	case "/notebooklm_auth":
		go func() {
			_, _ = b.admin.NotebookLMSetupAuth(context.Background(), true)
		}()
		return b.sendMessage(ctx, chatID, "Dang mo NotebookLM login tren may chu chay bot. Sau khi dang nhap xong, dung /notebooklm_health de kiem tra lai.")
	case "/workspace":
		workspace, channels, jobs, err := b.admin.WorkspaceStatus(ctx)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("workspace=%s timezone=%s channels=%d pending_jobs=%d", workspace.Name, workspace.Timezone, len(channels), len(jobs)))
	case "/skills":
		skills := b.admin.AgentSkills()
		if len(skills) == 0 {
			return b.sendMessage(ctx, chatID, "no agent skills loaded")
		}
		lines := []string{"loaded skills:"}
		for _, item := range skills {
			lines = append(lines, fmt.Sprintf("- %s: %s", item.Name, item.Description))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/system_skills":
		skills, err := b.admin.ListSystemSkills(ctx)
		if err != nil {
			return err
		}
		if len(skills) == 0 {
			return b.sendMessage(ctx, chatID, "no system skills available")
		}
		lines := []string{"system skills:"}
		for _, item := range skills {
			lines = append(lines, fmt.Sprintf("- %s: %s", item.Name, item.Description))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/skill_installer":
		if len(fields) != 2 {
			return b.sendMessage(ctx, chatID, "usage: /skill_installer <skill_name>")
		}
		skillInfo, err := b.admin.InstallSystemSkill(ctx, fields[1])
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("installed skill %s into %s", skillInfo.Name, skillInfo.TargetPath))
	case "/skill_creator":
		name, description, instructions, err := splitSkillCreatorArgs(text)
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /skill_creator <name> | <description> | <instructions>")
		}
		skillInfo, err := b.admin.CreateProjectSkill(ctx, name, description, instructions)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("created skill %s at %s", skillInfo.Name, skillInfo.TargetPath))
	case "/channels":
		workspace, channels, _, err := b.admin.WorkspaceStatus(ctx)
		if err != nil {
			return err
		}
		lines := []string{fmt.Sprintf("channels for %s:", workspace.Name)}
		for _, channel := range channels {
			lines = append(lines, fmt.Sprintf("%s %s %s %s", channel.ID, channel.Kind, channel.Name, channel.ExternalID))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/cron_rules":
		rules, err := b.admin.ListRecurringRules(ctx)
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			return b.sendMessage(ctx, chatID, "no recurring cron rules configured")
		}
		lines := []string{"recurring rules:"}
		for _, rule := range rules {
			lines = append(lines, fmt.Sprintf("- %s | %s | next=%s | targets=%d | %s", rule.ID, rule.CronExpr, rule.NextRunAt.Format(time.RFC3339), len(rule.TargetChannelIDs), rule.Name))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/cron_to":
		targetChannelID, cronExpr, body, err := splitCronRuleArgs(text)
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /cron_to <target_channel_id> | <cron_expr> | <message>")
		}
		rule, err := b.admin.CreateRecurringPostRule(ctx, "", cronExpr, "", "", body, nil, []string{targetChannelID})
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("created cron rule %s next=%s expr=%s", rule.ID, rule.NextRunAt.Format(time.RFC3339), rule.CronExpr))
	case "/memory":
		memory, err := b.admin.GetChatMemory(ctx, chatID)
		if err != nil {
			return err
		}
		reply := "Hiện chưa có memory dài hạn nào được lưu cho chat này."
		if rendered := renderMemory(memory); rendered != "" {
			reply = rendered
		}
		return b.sendMessage(ctx, chatID, reply)
	case "/remember":
		if len(fields) < 2 {
			return b.sendMessage(ctx, chatID, "usage: /remember <text>")
		}
		fact := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		memory, err := b.admin.RememberChatFact(ctx, chatID, fact)
		if err != nil {
			return err
		}
		if strings.TrimSpace(memory.LastTelegramRef) != "" {
			b.lastTelegramRefByChat[chatID] = strings.TrimSpace(memory.LastTelegramRef)
		}
		return b.sendMessage(ctx, chatID, "Da nho dai han: "+fact)
	case "/forget_memory":
		delete(b.lastTelegramRefByChat, chatID)
		if err := b.admin.ClearChatMemory(ctx, chatID); err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, "Da xoa memory dai han cua chat nay.")
	case "/queue":
		posts, err := b.admin.Queue(ctx, 10)
		if err != nil {
			return err
		}
		if len(posts) == 0 {
			return b.sendMessage(ctx, chatID, "queue is empty")
		}
		lines := []string{"scheduled posts:"}
		for _, post := range posts {
			lines = append(lines, fmt.Sprintf("%s %s %s", post.ID, post.Status, post.ScheduledAt.Format(time.RFC3339)))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/schedule":
		if len(fields) < 2 {
			return b.sendMessage(ctx, chatID, "usage: /schedule <brief>")
		}
		brief := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		post, jobs, err := b.admin.ScheduleBrief(ctx, brief)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("scheduled post %s at %s for %d channels", post.ID, post.ScheduledAt.Format(time.RFC3339), len(jobs)))
	case "/connect_telegram":
		if len(fields) != 3 {
			return b.sendMessage(ctx, chatID, "usage: /connect_telegram <name> <chat_id>")
		}
		channel, err := b.admin.ConnectTelegramChannel(ctx, fields[1], fields[2])
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("connected telegram channel %s (%s)", channel.Name, channel.ID))
	case "/mirror_here":
		if len(fields) < 2 {
			return b.sendMessage(ctx, chatID, "usage: /mirror_here <source_chat_id> [rewrite_prompt]")
		}
		targetChannel, err := b.admin.EnsureTelegramChatConnected(ctx, chatID, preferredChatName(chat))
		if err != nil {
			return err
		}
		rewritePrompt := strings.TrimSpace(strings.TrimPrefix(text, fields[0]+" "+fields[1]))
		rule, err := b.admin.CreateMirrorRule(ctx, fields[1], "", chat.Type, targetChannel.ID, rewritePrompt)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("mirror rule active: source=%s -> target=%s", rule.SourceChatID, targetChannel.Name))
	case "/mirror_to":
		if len(fields) < 3 {
			return b.sendMessage(ctx, chatID, "usage: /mirror_to <source_chat_id> <target_channel_id> [rewrite_prompt]")
		}
		rewritePrompt := strings.TrimSpace(strings.TrimPrefix(text, fields[0]+" "+fields[1]+" "+fields[2]))
		rule, err := b.admin.CreateMirrorRule(ctx, fields[1], "", "telegram", fields[2], rewritePrompt)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("mirror rule active: source=%s -> target=%s", rule.SourceChatID, rule.TargetChannelID))
	case "/mirrors":
		rules, err := b.admin.ListMirrorRules(ctx)
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			return b.sendMessage(ctx, chatID, "no mirror rules")
		}
		lines := []string{"mirror rules:"}
		for _, rule := range rules {
			lines = append(lines, fmt.Sprintf("%s -> %s enabled=%t", rule.SourceChatID, rule.TargetChannelID, rule.Enabled))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/leave_telegram":
		if len(fields) != 2 {
			return b.sendMessage(ctx, chatID, "usage: /leave_telegram <ref>")
		}
		result, err := b.admin.Chat(ctx, chatID, "roi khoi kenh/group "+fields[1], b.lastTelegramRefByChat[chatID])
		if err != nil {
			return err
		}
		if strings.TrimSpace(result.LastTelegramRef) != "" {
			b.lastTelegramRefByChat[chatID] = strings.TrimSpace(result.LastTelegramRef)
		}
		return b.sendMessage(ctx, chatID, strings.TrimSpace(result.Reply))
	case "/connect_facebook_page":
		if len(fields) != 4 {
			return b.sendMessage(ctx, chatID, "usage: /connect_facebook_page <name> <target_id> <token_env_key>")
		}
		channel, err := b.admin.ConnectFacebookPage(ctx, fields[1], fields[2], fields[3])
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("connected facebook page %s (%s)", channel.Name, channel.ID))
	case "/connect_facebook_group":
		if len(fields) != 4 {
			return b.sendMessage(ctx, chatID, "usage: /connect_facebook_group <name> <target_id> <token_env_key>")
		}
		channel, err := b.admin.ConnectFacebookGroup(ctx, fields[1], fields[2], fields[3])
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("connected facebook group %s (%s)", channel.Name, channel.ID))
	case "/connect_facebook_personal":
		if len(fields) != 3 {
			return b.sendMessage(ctx, chatID, "usage: /connect_facebook_personal <name> <profile_id>")
		}
		channel, err := b.admin.ConnectFacebookPersonal(ctx, fields[1], fields[2])
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("connected facebook personal %s (%s)", channel.Name, channel.ID))
	case "/facebook_source_to":
		if len(fields) < 3 {
			return b.sendMessage(ctx, chatID, "usage: /facebook_source_to <source_page_ref> <target_channel_id> [rewrite_prompt]")
		}
		rewritePrompt := strings.TrimSpace(strings.TrimPrefix(text, fields[0]+" "+fields[1]+" "+fields[2]))
		rule, err := b.admin.CreateFacebookSourceRuleToChannel(ctx, fields[1], fields[2], rewritePrompt, 180)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("facebook source rule active: source=%s -> target=%s", rule.SourcePageRef, rule.TargetChannelID))
	case "/facebook_sources":
		rules, err := b.admin.ListFacebookSourceRules(ctx)
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			return b.sendMessage(ctx, chatID, "no facebook source rules")
		}
		lines := []string{"facebook source rules:"}
		for _, rule := range rules {
			lines = append(lines, fmt.Sprintf("- %s -> %s | next=%s", rule.SourcePageRef, rule.TargetChannelID, rule.NextPollAt.Format(time.RFC3339)))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/brand_profile":
		if len(fields) != 2 {
			return b.sendMessage(ctx, chatID, "usage: /brand_profile <channel_id>")
		}
		channel, profile, err := b.admin.GetChannelBrandProfile(ctx, fields[1])
		if err != nil {
			return err
		}
		summary := renderBrandProfileText(profile)
		if summary == "" {
			summary = "(empty)"
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("brand profile for %s:\n%s", channel.Name, summary))
	case "/set_brand_profile":
		channelID, profile, err := splitBrandProfileArgs(text)
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /set_brand_profile <channel_id> | tone=... | style=... | cta=... | banned=a,b | comment=...")
		}
		channel, updated, err := b.admin.SetChannelBrandProfile(ctx, channelID, profile)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("updated brand profile for %s:\n%s", channel.Name, renderBrandProfileText(updated)))
	case "/ab_post":
		targetChannelID, brief, err := splitABArgs(text, "/ab_post")
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /ab_post <target_channel_id> | <brief>")
		}
		result, _, err := b.admin.GenerateABPostOptions(ctx, brief, []string{targetChannelID})
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, clampTelegramText(renderABResult(result)))
	case "/ab_publish":
		targetChannelID, brief, err := splitABArgs(text, "/ab_publish")
		if err != nil {
			return b.sendMessage(ctx, chatID, "usage: /ab_publish <target_channel_id> | <brief>")
		}
		result, _, err := b.admin.GenerateABPostOptions(ctx, brief, []string{targetChannelID})
		if err != nil {
			return err
		}
		winner := chooseABWinner(result)
		post, jobs, err := b.admin.CreatePostFromContent(ctx, winner.Title, winner.Body, winner.ImageURLs, []string{targetChannelID}, true, winner.Metadata)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("published A/B winner %s as post %s for %d target(s)", result.Winner, post.ID, len(jobs)))
	case "/topic_hunt":
		if len(fields) < 2 {
			return b.sendMessage(ctx, chatID, "usage: /topic_hunt <query>")
		}
		query := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		ideas, _, _, err := b.admin.HuntHotTopics(ctx, query, 3)
		if err != nil {
			return err
		}
		if len(ideas) == 0 {
			return b.sendMessage(ctx, chatID, "no topic ideas found")
		}
		lines := []string{"topic ideas:"}
		for i, idea := range ideas {
			lines = append(lines, fmt.Sprintf("%d. %s\n- angle: %s\n- brief: %s", i+1, idea.Title, idea.Angle, idea.Brief))
		}
		return b.sendMessage(ctx, chatID, clampTelegramText(strings.Join(lines, "\n")))
	case "/source_to":
		if len(fields) < 3 {
			return b.sendMessage(ctx, chatID, "usage: /source_to <source_ref> <target_channel_id> [rewrite_prompt]")
		}
		rewritePrompt := strings.TrimSpace(strings.TrimPrefix(text, fields[0]+" "+fields[1]+" "+fields[2]))
		rule, err := b.admin.CreateSourceRuleToChannel(ctx, fields[1], fields[2], rewritePrompt)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("source rule active: source=%s -> target=%s", rule.SourceChatID, rule.TargetChannelID))
	case "/facebook_posts":
		if len(fields) < 2 || len(fields) > 3 {
			return b.sendMessage(ctx, chatID, "usage: /facebook_posts <channel_id> [limit]")
		}
		limit := 5
		if len(fields) == 3 {
			if parsed, err := strconv.Atoi(fields[2]); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		posts, err := b.admin.ListFacebookPagePosts(ctx, fields[1], limit)
		if err != nil {
			return err
		}
		if len(posts) == 0 {
			return b.sendMessage(ctx, chatID, "no recent facebook posts")
		}
		lines := []string{"facebook page posts:"}
		for _, post := range posts {
			snippet := strings.TrimSpace(post.Message)
			if snippet == "" {
				snippet = "(no text message)"
			}
			if len([]rune(snippet)) > 90 {
				snippet = string([]rune(snippet)[:90]) + "..."
			}
			lines = append(lines, fmt.Sprintf("- %s | %s", post.ID, snippet))
		}
		return b.sendMessage(ctx, chatID, strings.Join(lines, "\n"))
	case "/facebook_comment_latest":
		if len(fields) < 3 {
			return b.sendMessage(ctx, chatID, "usage: /facebook_comment_latest <channel_id> <message>")
		}
		messageText := strings.TrimSpace(strings.TrimPrefix(text, fields[0]+" "+fields[1]))
		post, comment, err := b.admin.CommentFacebookPagePost(ctx, fields[1], "", messageText)
		if err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, fmt.Sprintf("facebook comment published: post=%s comment=%s", post.ID, comment.ID))
	case "/retry":
		if len(fields) != 2 {
			return b.sendMessage(ctx, chatID, "usage: /retry <job_id>")
		}
		if err := b.admin.RetryJob(ctx, fields[1]); err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, "retry queued")
	case "/cancel":
		if len(fields) != 2 {
			return b.sendMessage(ctx, chatID, "usage: /cancel <post_id>")
		}
		if err := b.admin.CancelPost(ctx, fields[1]); err != nil {
			return err
		}
		return b.sendMessage(ctx, chatID, "post canceled")
	default:
		if chat.Type != "private" {
			_, err := b.admin.ProcessTelegramSourceMessage(ctx, chatID, preferredChatName(chat), chat.Type, message.MessageID, text, extractImageRefs(message))
			return err
		}
		placeholderID, err := b.sendMessageAndGetID(ctx, chatID, "Dang xu ly...")
		if err != nil {
			return err
		}
		currentReply := ""
		lastEdited := time.Time{}
		if strings.TrimSpace(b.lastTelegramRefByChat[chatID]) == "" {
			if memory, memErr := b.admin.GetChatMemory(ctx, chatID); memErr == nil && strings.TrimSpace(memory.LastTelegramRef) != "" {
				b.lastTelegramRefByChat[chatID] = strings.TrimSpace(memory.LastTelegramRef)
			}
		}
		result, err := b.admin.ChatStream(ctx, chatID, text, b.lastTelegramRefByChat[chatID], func(delta string) error {
			currentReply += delta
			trimmed := clampTelegramText(strings.TrimSpace(currentReply))
			if trimmed == "" {
				return nil
			}
			if time.Since(lastEdited) < 700*time.Millisecond {
				return nil
			}
			if err := b.editMessage(ctx, chatID, placeholderID, trimmed); err != nil {
				return nil
			}
			lastEdited = time.Now()
			return nil
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(result.LastTelegramRef) != "" {
			b.lastTelegramRefByChat[chatID] = strings.TrimSpace(result.LastTelegramRef)
		}
		reply := result.Reply
		if strings.TrimSpace(reply) == "" {
			reply = "Da xu ly yeu cau Telegram, nhung agent chua tra ve cau tra loi van ban. Thu hoi cu the hon, hoac dung /channels de kiem tra trang thai."
		}
		return b.editMessage(ctx, chatID, placeholderID, clampTelegramText(reply))
	}
}

func renderMemory(memory domain.ChatMemory) string {
	lines := make([]string, 0, 1+len(memory.Facts))
	if strings.TrimSpace(memory.LastTelegramRef) != "" {
		lines = append(lines, "Last Telegram ref: "+strings.TrimSpace(memory.LastTelegramRef))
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

func renderNotebookLMHealth(payload map[string]any) string {
	status := firstNotebookLMString(payload, "status")
	lines := []string{"NotebookLM health:"}
	if status != "" {
		lines = append(lines, "status="+status)
	}
	if notebookLM, ok := payload["notebooklm"].(map[string]any); ok {
		if data, ok := notebookLM["data"].(map[string]any); ok {
			if value, ok := data["authenticated"]; ok {
				lines = append(lines, fmt.Sprintf("authenticated=%v", value))
			}
			if value, ok := data["active_sessions"]; ok {
				lines = append(lines, fmt.Sprintf("active_sessions=%v", value))
			}
			if value, ok := data["notebook_url"]; ok {
				lines = append(lines, fmt.Sprintf("notebook_url=%v", value))
			}
			if value, ok := data["troubleshooting_tip"]; ok && strings.TrimSpace(fmt.Sprint(value)) != "" {
				lines = append(lines, "tip="+strings.TrimSpace(fmt.Sprint(value)))
			}
		}
	}
	if len(lines) == 1 {
		raw, _ := json.Marshal(payload)
		lines = append(lines, string(raw))
	}
	return strings.Join(lines, "\n")
}

func renderNotebookLMToolResult(result notebooklmops.ToolResult) string {
	if len(result.JSON) > 0 {
		var pretty any
		if err := json.Unmarshal(result.JSON, &pretty); err == nil {
			if formatted, err := json.MarshalIndent(pretty, "", "  "); err == nil {
				return clampTelegramText(string(formatted))
			}
		}
		return clampTelegramText(string(result.JSON))
	}
	return clampTelegramText(strings.TrimSpace(result.Text))
}

func firstNotebookLMString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(payload[key]))
}

func (b *Bot) sendMessage(ctx context.Context, chatID, text string) error {
	_, err := b.sendMessageAndGetID(ctx, chatID, text)
	return err
}

func (b *Bot) sendMessageAndGetID(ctx context.Context, chatID, text string) (int64, error) {
	if b.token == "" || chatID == "" || strings.TrimSpace(text) == "" {
		return 0, nil
	}

	form := url.Values{}
	form.Set("chat_id", chatID)
	form.Set("text", clampTelegramText(text))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", b.token), strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return 0, fmt.Errorf("telegram sendMessage failed: %s", string(body))
	}

	var parsed telegramAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, err
	}
	return parsed.Result.MessageID, nil
}

func (b *Bot) editMessage(ctx context.Context, chatID string, messageID int64, text string) error {
	if b.token == "" || chatID == "" || messageID == 0 || strings.TrimSpace(text) == "" {
		return nil
	}

	form := url.Values{}
	form.Set("chat_id", chatID)
	form.Set("message_id", strconv.FormatInt(messageID, 10))
	form.Set("text", clampTelegramText(text))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("https://api.telegram.org/bot%s/editMessageText", b.token), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("telegram editMessageText failed: %s", string(body))
	}
	return nil
}

func preferredChatName(chat telegramChat) string {
	switch {
	case strings.TrimSpace(chat.Title) != "":
		return strings.TrimSpace(chat.Title)
	case strings.TrimSpace(chat.Username) != "":
		return strings.TrimSpace(chat.Username)
	case strings.TrimSpace(chat.FirstName) != "":
		return strings.TrimSpace(chat.FirstName)
	default:
		return ""
	}
}

func clampTelegramText(text string) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) <= 3900 {
		return trimmed
	}
	return strings.TrimSpace(trimmed[:3900]) + "\n..."
}

func isActiveMembership(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "administrator", "member":
		return true
	default:
		return false
	}
}

func messageText(message telegramMessage) string {
	if strings.TrimSpace(message.Text) != "" {
		return strings.TrimSpace(message.Text)
	}
	return strings.TrimSpace(message.Caption)
}

func extractImageRefs(message telegramMessage) []string {
	if len(message.Photo) == 0 {
		return nil
	}
	last := message.Photo[len(message.Photo)-1]
	if strings.TrimSpace(last.FileID) == "" {
		return nil
	}
	return []string{strings.TrimSpace(last.FileID)}
}

func splitSkillCreatorArgs(text string) (string, string, string, error) {
	parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(text, "/skill_creator")), "|", 3)
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("invalid skill creator args")
	}
	name := strings.TrimSpace(parts[0])
	description := strings.TrimSpace(parts[1])
	instructions := strings.TrimSpace(parts[2])
	if name == "" || description == "" || instructions == "" {
		return "", "", "", fmt.Errorf("invalid skill creator args")
	}
	return name, description, instructions, nil
}

func splitNotebookLMCallArgs(text string) (string, map[string]any, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", nil, fmt.Errorf("empty notebooklm call")
	}
	parts := strings.SplitN(trimmed, " ", 3)
	if len(parts) < 2 {
		return "", nil, fmt.Errorf("missing notebooklm tool")
	}
	toolName := strings.TrimSpace(parts[1])
	if toolName == "" {
		return "", nil, fmt.Errorf("missing notebooklm tool")
	}
	if len(parts) < 3 || strings.TrimSpace(parts[2]) == "" {
		return toolName, map[string]any{}, nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(parts[2])), &args); err != nil {
		return "", nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	return toolName, args, nil
}

func splitCronRuleArgs(text string) (string, string, string, error) {
	payload := strings.TrimSpace(strings.TrimPrefix(text, "/cron_to"))
	parts := strings.SplitN(payload, "|", 3)
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("invalid cron args")
	}
	targetChannelID := strings.TrimSpace(parts[0])
	cronExpr := strings.TrimSpace(parts[1])
	body := strings.TrimSpace(parts[2])
	if targetChannelID == "" || cronExpr == "" || body == "" {
		return "", "", "", fmt.Errorf("invalid cron args")
	}
	return targetChannelID, cronExpr, body, nil
}

func splitBrandProfileArgs(text string) (string, service.BrandProfile, error) {
	payload := strings.TrimSpace(strings.TrimPrefix(text, "/set_brand_profile"))
	parts := strings.Split(payload, "|")
	if len(parts) < 2 {
		return "", service.BrandProfile{}, fmt.Errorf("invalid brand profile args")
	}
	channelID := strings.TrimSpace(parts[0])
	if channelID == "" {
		return "", service.BrandProfile{}, fmt.Errorf("invalid brand profile args")
	}
	profile := service.BrandProfile{}
	for _, part := range parts[1:] {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(kv[0]))
		value := strings.TrimSpace(kv[1])
		switch key {
		case "tone":
			profile.Tone = value
		case "style":
			profile.Style = value
		case "cta":
			profile.CTA = value
		case "banned":
			for _, item := range strings.Split(value, ",") {
				if item = strings.TrimSpace(item); item != "" {
					profile.BannedWords = append(profile.BannedWords, item)
				}
			}
		case "comment":
			profile.CommentAutoReply = value
		}
	}
	return channelID, profile, nil
}

func splitABArgs(text, command string) (string, string, error) {
	payload := strings.TrimSpace(strings.TrimPrefix(text, command))
	parts := strings.SplitN(payload, "|", 2)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid ab args")
	}
	channelID := strings.TrimSpace(parts[0])
	brief := strings.TrimSpace(parts[1])
	if channelID == "" || brief == "" {
		return "", "", fmt.Errorf("invalid ab args")
	}
	return channelID, brief, nil
}

func renderABResult(result agent.ABResult) string {
	return strings.TrimSpace(fmt.Sprintf(
		"A/B result for %s\n\nA. %s\n%s\n\nB. %s\n%s\n\nWinner: %s\nWhy: %s",
		strings.TrimSpace(result.TargetLabel),
		strings.TrimSpace(result.VariantA.Title),
		strings.TrimSpace(result.VariantA.Body),
		strings.TrimSpace(result.VariantB.Title),
		strings.TrimSpace(result.VariantB.Body),
		strings.TrimSpace(result.Winner),
		strings.TrimSpace(result.WinnerWhy),
	))
}

func chooseABWinner(result agent.ABResult) agent.ABOption {
	if strings.EqualFold(strings.TrimSpace(result.Winner), "B") {
		return result.VariantB
	}
	return result.VariantA
}

func renderBrandProfileText(profile service.BrandProfile) string {
	lines := make([]string, 0, 5)
	if strings.TrimSpace(profile.Tone) != "" {
		lines = append(lines, "tone="+strings.TrimSpace(profile.Tone))
	}
	if strings.TrimSpace(profile.Style) != "" {
		lines = append(lines, "style="+strings.TrimSpace(profile.Style))
	}
	if strings.TrimSpace(profile.CTA) != "" {
		lines = append(lines, "cta="+strings.TrimSpace(profile.CTA))
	}
	if len(profile.BannedWords) > 0 {
		lines = append(lines, "banned="+strings.Join(profile.BannedWords, ", "))
	}
	if strings.TrimSpace(profile.CommentAutoReply) != "" {
		lines = append(lines, "comment="+strings.TrimSpace(profile.CommentAutoReply))
	}
	return strings.Join(lines, "\n")
}

func wantsNotebookLMAuth(text string) bool {
	normalized := strings.ToLower(strings.TrimSpace(text))
	return strings.Contains(normalized, "notebooklm") &&
		(strings.Contains(normalized, "dang nhap") ||
			strings.Contains(normalized, "login") ||
			strings.Contains(normalized, "auth"))
}

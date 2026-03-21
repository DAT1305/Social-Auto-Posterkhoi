package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"autocontentuploadai/internal/domain"
)

type BrandProfile struct {
	Tone             string   `json:"tone,omitempty"`
	Style            string   `json:"style,omitempty"`
	CTA              string   `json:"cta,omitempty"`
	BannedWords      []string `json:"banned_words,omitempty"`
	CommentAutoReply string   `json:"comment_auto_reply,omitempty"`
}

func (s *AdminService) GetChannelBrandProfile(ctx context.Context, channelID string) (domain.Channel, BrandProfile, error) {
	channel, err := s.store.GetChannel(ctx, strings.TrimSpace(channelID))
	if err != nil {
		return domain.Channel{}, BrandProfile{}, err
	}
	return channel, brandProfileFromChannel(channel), nil
}

func (s *AdminService) SetChannelBrandProfile(ctx context.Context, channelID string, profile BrandProfile) (domain.Channel, BrandProfile, error) {
	channel, err := s.store.GetChannel(ctx, strings.TrimSpace(channelID))
	if err != nil {
		return domain.Channel{}, BrandProfile{}, err
	}
	if channel.Config == nil {
		channel.Config = map[string]any{}
	}
	channel.Config["brand_profile"] = map[string]any{
		"tone":               strings.TrimSpace(profile.Tone),
		"style":              strings.TrimSpace(profile.Style),
		"cta":                strings.TrimSpace(profile.CTA),
		"banned_words":       cleanStringSlice(profile.BannedWords),
		"comment_auto_reply": strings.TrimSpace(profile.CommentAutoReply),
	}
	updated, err := s.store.UpsertChannel(ctx, channel)
	if err != nil {
		return domain.Channel{}, BrandProfile{}, err
	}
	return updated, brandProfileFromChannel(updated), nil
}

func brandProfileFromChannel(channel domain.Channel) BrandProfile {
	var profile BrandProfile
	if channel.Config == nil {
		return profile
	}
	raw, _ := channel.Config["brand_profile"].(map[string]any)
	if raw == nil {
		return profile
	}
	profile.Tone = strings.TrimSpace(stringArg(raw["tone"]))
	profile.Style = strings.TrimSpace(stringArg(raw["style"]))
	profile.CTA = strings.TrimSpace(stringArg(raw["cta"]))
	profile.CommentAutoReply = strings.TrimSpace(stringArg(raw["comment_auto_reply"]))
	switch items := raw["banned_words"].(type) {
	case []string:
		profile.BannedWords = cleanStringSlice(items)
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			if value := strings.TrimSpace(stringArg(item)); value != "" {
				out = append(out, value)
			}
		}
		profile.BannedWords = cleanStringSlice(out)
	}
	return profile
}

func renderBrandProfile(profile BrandProfile) string {
	var lines []string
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
		lines = append(lines, "comment_auto_reply="+strings.TrimSpace(profile.CommentAutoReply))
	}
	return strings.Join(lines, " | ")
}

func cleanStringSlice(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
	}
	return out
}

func (s *AdminService) brandAwareBrief(baseBrief string, targets []domain.Channel) string {
	brief := strings.TrimSpace(baseBrief)
	if len(targets) == 0 {
		return brief
	}
	parts := []string{brief}
	for _, channel := range targets {
		profile := brandProfileFromChannel(channel)
		if guidance := renderBrandGuidanceForPrompt(channel, profile); guidance != "" {
			parts = append(parts, guidance)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func renderBrandGuidanceForPrompt(channel domain.Channel, profile BrandProfile) string {
	if strings.TrimSpace(profile.Tone) == "" &&
		strings.TrimSpace(profile.Style) == "" &&
		strings.TrimSpace(profile.CTA) == "" &&
		len(profile.BannedWords) == 0 {
		return ""
	}
	lines := []string{fmt.Sprintf("Brand memory for destination %s (%s):", channel.Name, channel.Kind)}
	if strings.TrimSpace(profile.Tone) != "" {
		lines = append(lines, "- Tone: "+strings.TrimSpace(profile.Tone))
	}
	if strings.TrimSpace(profile.Style) != "" {
		lines = append(lines, "- Style: "+strings.TrimSpace(profile.Style))
	}
	if strings.TrimSpace(profile.CTA) != "" {
		lines = append(lines, "- Preferred CTA: "+strings.TrimSpace(profile.CTA))
	}
	if len(profile.BannedWords) > 0 {
		lines = append(lines, "- Never use these words or phrases: "+strings.Join(profile.BannedWords, ", "))
	}
	return strings.Join(lines, "\n")
}

func applyBrandProfileToPost(post *domain.ScheduledPost, targets []domain.Channel) {
	if post == nil || len(targets) == 0 {
		return
	}
	if post.Metadata == nil {
		post.Metadata = map[string]any{}
	}
	for _, channel := range targets {
		profile := brandProfileFromChannel(channel)
		if strings.TrimSpace(profile.CTA) != "" && !strings.Contains(strings.ToLower(post.Body), strings.ToLower(strings.TrimSpace(profile.CTA))) {
			if channel.Kind == domain.ChannelKindFacebookPage || channel.Kind == domain.ChannelKindFacebookPersonal || channel.Kind == domain.ChannelKindFacebookGroup {
				post.Body = strings.TrimSpace(post.Body) + "\n\n" + strings.TrimSpace(profile.CTA)
			} else {
				post.Body = strings.TrimSpace(post.Body) + "\n\n" + strings.TrimSpace(profile.CTA)
			}
		}
		post.Body = stripBannedWords(post.Body, profile.BannedWords)
		post.Metadata["brand_profile_applied_at"] = time.Now().UTC().Format(time.RFC3339)
		post.Metadata["brand_profile_target"] = channel.Name
		if strings.TrimSpace(profile.CommentAutoReply) != "" {
			post.Metadata["brand_comment_auto_reply"] = strings.TrimSpace(profile.CommentAutoReply)
		}
	}
}

func stripBannedWords(body string, bannedWords []string) string {
	cleaned := strings.TrimSpace(body)
	for _, banned := range cleanStringSlice(bannedWords) {
		pattern := regexp.MustCompile(fmt.Sprintf(`(?i)\b%s\b`, regexp.QuoteMeta(strings.TrimSpace(banned))))
		cleaned = pattern.ReplaceAllString(cleaned, "")
	}
	lines := strings.Split(strings.ReplaceAll(cleaned, "\r\n", "\n"), "\n")
	for i, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		line = strings.ReplaceAll(line, " .", ".")
		line = strings.ReplaceAll(line, " ,", ",")
		lines[i] = strings.TrimSpace(line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

package service

import (
	"strings"
	"testing"

	"autocontentuploadai/internal/domain"
)

func TestSanitizeMirroredPostRemovesSourceLinksAndMentions(t *testing.T) {
	rule := domain.SourceRule{
		SourceChatID:   "@vpesportsru",
		SourceChatName: "Burger Game",
	}
	target := domain.Channel{
		Kind: domain.ChannelKindTelegram,
		Name: "test chenel",
	}
	sourceText := "Theo doi @vpemarikbot va vao https://www.youtube.com/c/EduardMaracineanu/live de xem. Winners: @vlkeeve"
	rewritten := domain.RewrittenPost{
		Body: `<b>Qua hot!</b>

Theo doi live:
<a href="https://www.youtube.com/c/EduardMaracineanu/live">YouTube</a>

Dang ky qua @vpemarikbot

Danh sach lien quan:
1. @vlkeeve`,
		Metadata: map[string]any{"telegram_parse_mode": "HTML"},
	}

	got := sanitizeMirroredPost(rule, target, sourceText, rewritten)
	if strings.Contains(got.Body, "@vpemarikbot") {
		t.Fatalf("expected source mention removed, got %q", got.Body)
	}
	if strings.Contains(got.Body, "youtube.com") {
		t.Fatalf("expected source link removed, got %q", got.Body)
	}
	if strings.Contains(strings.ToLower(got.Body), "danh sach lien quan") {
		t.Fatalf("expected low-value carryover removed, got %q", got.Body)
	}
	if got.Metadata["telegram_parse_mode"] != "HTML" {
		t.Fatalf("expected telegram_parse_mode HTML, got %#v", got.Metadata["telegram_parse_mode"])
	}
}

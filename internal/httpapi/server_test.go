package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"autocontentuploadai/internal/domain"
)

func TestTelegramSourceEventsRequiresAuth(t *testing.T) {
	server := New(&fakeAdmin{}, "secret")
	req := httptest.NewRequest(http.MethodPost, "/internal/telegram-source/events", bytes.NewBufferString(`{}`))
	rec := httptest.NewRecorder()

	server.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestTelegramSourceEventsAcceptsAuthorizedPayload(t *testing.T) {
	admin := &fakeAdmin{scheduledCreated: 1}
	server := New(admin, "secret")

	body, _ := json.Marshal(map[string]any{
		"source_chat_id":    "@publicsource",
		"source_chat_name":  "Public Source",
		"source_chat_type":  "channel",
		"source_message_id": 321,
		"text":              "hello",
		"image_refs":        []string{},
	})
	req := httptest.NewRequest(http.MethodPost, "/internal/telegram-source/events", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()

	server.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if admin.lastSourceChatID != "@publicsource" || admin.lastSourceMessageID != 321 {
		t.Fatalf("unexpected ingested payload: %#v", admin)
	}
}

type fakeAdmin struct {
	scheduledCreated    int
	lastSourceChatID    string
	lastSourceMessageID int64
}

func (f fakeAdmin) Health(context.Context) error { return nil }

func (f fakeAdmin) ListMirrorRules(context.Context) ([]domain.SourceRule, error) {
	return []domain.SourceRule{
		{SourceChatID: "@publicsource", TargetChannelID: "target_1", Enabled: true},
	}, nil
}

func (f *fakeAdmin) IngestTelegramSourceEvent(_ context.Context, sourceChatID, _, _ string, sourceMessageID int64, _ string, _ []string) (int, error) {
	f.lastSourceChatID = sourceChatID
	f.lastSourceMessageID = sourceMessageID
	return f.scheduledCreated, nil
}

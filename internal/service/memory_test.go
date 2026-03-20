package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/telegramops"
)

func TestRememberChatFactPersists(t *testing.T) {
	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
	}
	svc := NewAdminService(st, nil, nil, nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)

	memory, err := svc.RememberChatFact(context.Background(), "7092158902", "Kenh nay uu tien bai giveaway ngan gon.")
	if err != nil {
		t.Fatalf("RememberChatFact returned error: %v", err)
	}
	if len(memory.Facts) != 1 {
		t.Fatalf("expected 1 fact, got %#v", memory.Facts)
	}

	loaded, err := svc.GetChatMemory(context.Background(), "7092158902")
	if err != nil {
		t.Fatalf("GetChatMemory returned error: %v", err)
	}
	if len(loaded.Facts) != 1 || loaded.Facts[0] != "Kenh nay uu tien bai giveaway ngan gon." {
		t.Fatalf("unexpected loaded facts %#v", loaded.Facts)
	}
}

func TestChatUsesPersistedLastTelegramRef(t *testing.T) {
	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer ops-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/dialogs"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dialogs": []telegramops.Dialog{
					{
						ID:       2032305348,
						Ref:      "@vpesportsru",
						Title:    "Burger Game",
						Username: "vpesportsru",
						Type:     "channel",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []telegramops.Message{
					{
						ID:   101,
						Text: "Steam giveaway dang mo.",
						Date: "2026-03-19T00:00:00Z",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer operator.Close()

	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
		memories: map[string]domain.ChatMemory{
			"ws_1:7092158902": {
				WorkspaceID:     "ws_1",
				ChatID:          "7092158902",
				LastTelegramRef: "@vpesportsru",
				Facts:           []string{"Topic chinh la Steam."},
				Preferences:     map[string]any{},
			},
		},
	}

	svc := NewAdminService(st, nil, telegramops.New(operator.URL, "ops-key", 5*time.Second), nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)
	result, err := svc.Chat(context.Background(), "7092158902", "lay bai moi nhat", "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !strings.Contains(result.Reply, "Steam giveaway dang mo.") {
		t.Fatalf("expected latest message in reply, got %q", result.Reply)
	}
	if result.LastTelegramRef != "@vpesportsru" {
		t.Fatalf("expected persisted last ref, got %q", result.LastTelegramRef)
	}
}

func TestChatAutoRemembersStablePreference(t *testing.T) {
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "Da hieu. Minh se ap dung quy tac nay cho cac bai sau.",
					},
				},
			},
		})
	}))
	defer agentServer.Close()

	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
	}
	svc := NewAdminService(st, agent.NewClient(agentServer.URL, "key", "model", 5*time.Second, ""), nil, nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)

	_, err := svc.Chat(context.Background(), "7092158902", "Tu gio dung be nguyen link va @ cua nguoi khac vao bai Telegram nua.", "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	memory, err := svc.GetChatMemory(context.Background(), "7092158902")
	if err != nil {
		t.Fatalf("GetChatMemory returned error: %v", err)
	}
	if len(memory.Facts) == 0 {
		t.Fatalf("expected auto-saved fact, got %#v", memory.Facts)
	}
	if !strings.Contains(strings.ToLower(memory.Facts[0]), "link") {
		t.Fatalf("expected saved fact to mention link handling, got %#v", memory.Facts)
	}
}

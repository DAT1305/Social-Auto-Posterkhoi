package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/telegramops"
)

func TestChatDirectMembershipCheckUsesDialogsNotResolveAsJoined(t *testing.T) {
	var mu sync.Mutex
	calls := []string{}

	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer ops-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/dialogs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dialogs": []telegramops.Dialog{},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/resolve":
			_ = json.NewEncoder(w).Encode(telegramops.Dialog{
				Ref:   "@vpesportsru",
				Title: "Burger Game",
				Type:  "channel",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer operator.Close()

	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
	}

	svc := NewAdminService(st, nil, telegramops.New(operator.URL, "ops-key", 5*time.Second), nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)
	result, err := svc.Chat(context.Background(), "7092158902", "em da truy cap vao group https://t.me/vpesportsru chua", "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !strings.Contains(result.Reply, "Chưa nhé") {
		t.Fatalf("expected unresolved membership reply, got %q", result.Reply)
	}
	if result.LastTelegramRef != "@vpesportsru" {
		t.Fatalf("expected last ref @vpesportsru, got %q", result.LastTelegramRef)
	}

	mu.Lock()
	defer mu.Unlock()
	gotCalls := strings.Join(calls, ",")
	if !strings.Contains(gotCalls, "GET /dialogs") || !strings.Contains(gotCalls, "POST /resolve") {
		t.Fatalf("expected dialogs and resolve calls, got %s", gotCalls)
	}
	if strings.Contains(gotCalls, "POST /join") {
		t.Fatalf("membership check should not join, got calls %s", gotCalls)
	}
}

func TestChatDirectLatestAutoJoinsFromLastRef(t *testing.T) {
	var mu sync.Mutex
	calls := []string{}

	operator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer ops-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/dialogs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dialogs": []telegramops.Dialog{},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/join":
			_ = json.NewEncoder(w).Encode(telegramops.Dialog{
				Ref:   "@vpesportsru",
				Title: "Burger Game",
				Type:  "channel",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []telegramops.Message{
					{
						ID:   101,
						Text: "Steam accounts sale is live tonight.",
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
	}

	svc := NewAdminService(st, nil, telegramops.New(operator.URL, "ops-key", 5*time.Second), nil, nil, nil, "default", "Asia/Ho_Chi_Minh", 2*time.Minute)
	result, err := svc.Chat(context.Background(), "7092158902", "em vao doc bai moi nhat xem no ve gi di", "@vpesportsru")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !strings.Contains(result.Reply, "Steam accounts sale is live tonight.") {
		t.Fatalf("expected latest message in reply, got %q", result.Reply)
	}
	if result.LastTelegramRef != "@vpesportsru" {
		t.Fatalf("expected last ref @vpesportsru, got %q", result.LastTelegramRef)
	}

	mu.Lock()
	defer mu.Unlock()
	gotCalls := strings.Join(calls, ",")
	if !strings.Contains(gotCalls, "GET /dialogs") || !strings.Contains(gotCalls, "POST /join") || !strings.Contains(gotCalls, "POST /latest") {
		t.Fatalf("expected dialogs, join, latest calls, got %s", gotCalls)
	}
}

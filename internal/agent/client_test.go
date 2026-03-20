package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"autocontentuploadai/internal/domain"
)

func TestGeneratePlanHandlesToolCalls(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": func() any {
						if callCount == 1 {
							return map[string]any{
								"role": "assistant",
								"tool_calls": []map[string]any{
									{
										"id":   "tool_1",
										"type": "function",
										"function": map[string]any{
											"name":      "list_channels",
											"arguments": "{}",
										},
									},
								},
							}
						}
						return map[string]any{
							"role":    "assistant",
							"content": `{"title":"Post","body":"Hello world","image_urls":[],"target_channel_ids":["ch_1"],"scheduled_at":"2026-03-18T18:00:00+07:00","metadata":{"source":"test"}}`,
						}
					}(),
				},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "key", "model", 5*time.Second, "")
	client.now = func() time.Time {
		return time.Date(2026, 3, 18, 10, 0, 0, 0, time.UTC)
	}

	plan, meta, err := client.GeneratePlan(context.Background(), domain.Workspace{
		ID:       "ws_1",
		Name:     "default",
		Timezone: "Asia/Ho_Chi_Minh",
	}, []domain.Channel{
		{ID: "ch_1", Name: "telegram", Kind: domain.ChannelKindTelegram},
	}, "test brief")
	if err != nil {
		t.Fatalf("GeneratePlan returned error: %v", err)
	}

	if plan.Body != "Hello world" {
		t.Fatalf("expected body to be parsed, got %q", plan.Body)
	}
	toolCalls := meta["tool_calls"].([]map[string]any)
	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}
}

func TestParseFallbackToolCalls(t *testing.T) {
	calls := parseFallbackToolCalls(`{"tool_name":"connect_current_telegram_chat","arguments":{"name":"myprivate"}}`)
	if len(calls) != 1 {
		t.Fatalf("expected 1 fallback tool call, got %d", len(calls))
	}
	if calls[0].Function.Name != "connect_current_telegram_chat" {
		t.Fatalf("unexpected tool name %s", calls[0].Function.Name)
	}
	if calls[0].Function.Arguments != `{"name":"myprivate"}` {
		t.Fatalf("unexpected arguments %s", calls[0].Function.Arguments)
	}
}

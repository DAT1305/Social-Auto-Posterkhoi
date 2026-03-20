package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/domain"
	"autocontentuploadai/internal/notebooklmops"
)

func TestChatExposesAllNotebookLMTools(t *testing.T) {
	notebookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer nb-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tools":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tools": []map[string]any{
					{"name": "get_health", "description": "health", "input_schema": map[string]any{"type": "object", "properties": map[string]any{}}},
					{"name": "update_notebook", "description": "update", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}}},
					{"name": "remove_notebook", "description": "remove", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}}},
					{"name": "cleanup_data", "description": "cleanup", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "boolean"}}, "required": []string{"confirm"}}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer notebookServer.Close()

	var capturedToolNames []string
	agentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode agent request: %v", err)
		}
		for _, tool := range req.Tools {
			capturedToolNames = append(capturedToolNames, tool.Function.Name)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "NotebookLM tools exposed",
					},
				},
			},
		})
	}))
	defer agentServer.Close()

	st := &sourceTestStore{
		workspace: domain.Workspace{ID: "ws_1", Name: "default", Timezone: "Asia/Ho_Chi_Minh"},
	}
	svc := NewAdminService(
		st,
		agent.NewClient(agentServer.URL, "agent-key", "model", 5*time.Second, ""),
		nil,
		nil,
		notebooklmops.New(notebookServer.URL, "nb-key", 5*time.Second),
		nil,
		"default",
		"Asia/Ho_Chi_Minh",
		2*time.Minute,
	)

	result, err := svc.Chat(context.Background(), "7092158902", "kiem tra notebooklm toolset", "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if result.Reply != "NotebookLM tools exposed" {
		t.Fatalf("unexpected reply %q", result.Reply)
	}

	for _, expected := range []string{
		"notebooklm_get_health",
		"notebooklm_update_notebook",
		"notebooklm_remove_notebook",
		"notebooklm_cleanup_data",
	} {
		if !slices.Contains(capturedToolNames, expected) {
			t.Fatalf("expected tool %s in %#v", expected, capturedToolNames)
		}
	}
}

func TestCleanNotebookLMToolResultStripsBoilerplate(t *testing.T) {
	result := notebooklmops.ToolResult{
		Name: "ask_question",
		JSON: json.RawMessage(`{
			"success": true,
			"data": {
				"answer": "Core answer.\n\nEXTREMELY IMPORTANT: Ask another question.\n1\n2",
				"session_id": "abc123"
			}
		}`),
	}
	cleaned := cleanNotebookLMToolResult("ask_question", result)

	var payload map[string]any
	if err := json.Unmarshal(cleaned.JSON, &payload); err != nil {
		t.Fatalf("failed to decode cleaned payload: %v", err)
	}
	data := payload["data"].(map[string]any)
	answer := data["answer"].(string)
	if answer != "Core answer." {
		t.Fatalf("unexpected cleaned answer %q", answer)
	}
	if slices.Contains([]string{cleaned.Text}, "EXTREMELY IMPORTANT") || cleaned.Text == "" {
		t.Fatalf("expected cleaned text output, got %q", cleaned.Text)
	}
}

func TestCleanNotebookLMToolResultNormalizesOverlayAskError(t *testing.T) {
	raw := notebooklmops.ToolResult{
		Name: "ask_question",
		Text: `{"success":false,"error":"page.click: Timeout 30000ms exceeded.\nCall log:\n - waiting for locator('textarea.query-box-input')\n - <div class=\"cdk-overlay-backdrop cdk-overlay-dark-backdrop cdk-overlay-backdrop-showing\"></div> intercepts pointer events"}`,
		JSON: json.RawMessage(`{"success":false,"error":"page.click: Timeout 30000ms exceeded.\nCall log:\n - waiting for locator('textarea.query-box-input')\n - <div class=\"cdk-overlay-backdrop cdk-overlay-dark-backdrop cdk-overlay-backdrop-showing\"></div> intercepts pointer events"}`),
	}

	cleaned := cleanNotebookLMToolResult("ask_question", raw)
	if strings.Contains(cleaned.Text, "query-box-input") {
		t.Fatalf("expected normalized error, got %s", cleaned.Text)
	}
	if !strings.Contains(strings.ToLower(cleaned.Text), "them nguon") {
		t.Fatalf("expected friendly add source hint, got %s", cleaned.Text)
	}
}

package telegramops

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestListDialogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Fatalf("missing auth header")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"dialogs": []map[string]any{
				{"id": 1, "ref": "@test", "title": "Test", "username": "test", "type": "channel"},
			},
		})
	}))
	defer server.Close()

	client := New(server.URL, "secret", 5*time.Second)
	dialogs, err := client.ListDialogs(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListDialogs returned error: %v", err)
	}
	if len(dialogs) != 1 || dialogs[0].Ref != "@test" {
		t.Fatalf("unexpected dialogs %#v", dialogs)
	}
}

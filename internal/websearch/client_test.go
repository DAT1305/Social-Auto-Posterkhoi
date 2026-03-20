package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("unexpected auth header %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{
					"title":        "Latest Steam Sale",
					"url":          "https://example.com/steam",
					"snippet":      "Fresh content idea",
					"source":       "example.com",
					"published_at": "2026-03-18T10:00:00Z",
				},
			},
		})
	}))
	defer server.Close()

	client := New(server.URL, "test-key", 5*time.Second)
	results, err := client.Search(context.Background(), "steam", "news", 3)
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Title != "Latest Steam Sale" {
		t.Fatalf("unexpected title %q", results[0].Title)
	}
}

func TestFetchArticle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fetch" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"url":          "https://example.com/article",
			"final_url":    "https://example.com/article",
			"title":        "Steam Security Update",
			"source":       "example.com",
			"published_at": "2026-03-18T12:00:00Z",
			"summary":      "Important summary",
			"content":      "Longer article body",
		})
	}))
	defer server.Close()

	client := New(server.URL, "", 5*time.Second)
	article, err := client.FetchArticle(context.Background(), "https://example.com/article")
	if err != nil {
		t.Fatalf("FetchArticle returned error: %v", err)
	}
	if article.Title != "Steam Security Update" {
		t.Fatalf("unexpected article title %q", article.Title)
	}
	if article.Content != "Longer article body" {
		t.Fatalf("unexpected article content %q", article.Content)
	}
}

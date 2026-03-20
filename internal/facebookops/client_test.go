package facebookops

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListPagePosts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("expected GET, got %s", r.Method)
		}
		if !strings.Contains(r.URL.Path, "/123/posts") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("access_token"); got != "token" {
			t.Fatalf("unexpected token: %s", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":            "123_1",
					"message":       "hello",
					"created_time":  "2026-03-19T00:00:00+0000",
					"permalink_url": "https://facebook.test/post/1",
				},
			},
		})
	}))
	defer server.Close()

	client := New(server.URL, 5*time.Second)
	posts, err := client.ListPagePosts(context.Background(), "123", "token", 3)
	if err != nil {
		t.Fatalf("ListPagePosts returned error: %v", err)
	}
	if len(posts) != 1 || posts[0].ID != "123_1" {
		t.Fatalf("unexpected posts: %+v", posts)
	}
}

func TestCommentOnObject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/post_1/comments" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm returned error: %v", err)
		}
		if got := r.Form.Get("message"); got != "nice post" {
			t.Fatalf("unexpected message: %s", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "comment_1",
		})
	}))
	defer server.Close()

	client := New(server.URL, 5*time.Second)
	result, err := client.CommentOnObject(context.Background(), "post_1", "nice post", "token")
	if err != nil {
		t.Fatalf("CommentOnObject returned error: %v", err)
	}
	if result.ID != "comment_1" {
		t.Fatalf("unexpected comment id: %+v", result)
	}
}

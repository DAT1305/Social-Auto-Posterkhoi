package publisher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"autocontentuploadai/internal/domain"
)

func TestFacebookGraphPublisherUsesPhotosEndpointWhenImageExists(t *testing.T) {
	t.Setenv("FB_PAGE_TOKEN_ENV", "secret-token")

	var gotPath string
	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "fb_post_1"})
	}))
	defer server.Close()

	p := NewFacebookGraph(server.URL, 5*time.Second)
	result, err := p.Publish(context.Background(), domain.PublishRequest{
		Channel: domain.Channel{
			ID:         "ch_1",
			Kind:       domain.ChannelKindFacebookPage,
			ExternalID: "12345",
			Config: map[string]any{
				"token_env_key": "FB_PAGE_TOKEN_ENV",
			},
		},
		Post: domain.ScheduledPost{
			ID:        "post_1",
			Body:      "caption",
			ImageURLs: []string{"https://example.com/image.jpg"},
		},
	})
	if err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}

	if gotPath != "/12345/photos" {
		t.Fatalf("expected /12345/photos, got %s", gotPath)
	}
	if !strings.Contains(gotBody, "access_token=secret-token") {
		t.Fatalf("expected access token in body, got %s", gotBody)
	}
	if result.RemoteID != "fb_post_1" {
		t.Fatalf("expected remote id fb_post_1, got %s", result.RemoteID)
	}
}

func TestTelegramPublisherUsesHTMLParseMode(t *testing.T) {
	var gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{"message_id": 44},
		})
	}))
	defer server.Close()

	p := NewTelegram("token", 5*time.Second)
	p.httpClient = server.Client()
	p.baseURL = server.URL

	_, err := p.Publish(context.Background(), domain.PublishRequest{
		Channel: domain.Channel{Kind: domain.ChannelKindTelegram, ExternalID: "123"},
		Post: domain.ScheduledPost{
			Body:     "<b>Hello</b>\n<a href=\"https://example.com\">Read</a>",
			Metadata: map[string]any{"telegram_parse_mode": "HTML"},
		},
	})
	if err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}
	if !strings.Contains(gotBody, "parse_mode=HTML") {
		t.Fatalf("expected parse_mode HTML, got %s", gotBody)
	}
}

func TestTelegramPublisherFallsBackToPlainTextOnEntityParseError(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		if len(requests) == 1 {
			http.Error(w, `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: Unsupported start tag"}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{"message_id": 45},
		})
	}))
	defer server.Close()

	p := NewTelegram("token", 5*time.Second)
	p.httpClient = server.Client()
	p.baseURL = server.URL

	_, err := p.Publish(context.Background(), domain.PublishRequest{
		Channel: domain.Channel{Kind: domain.ChannelKindTelegram, ExternalID: "123"},
		Post: domain.ScheduledPost{
			Body: "<b>Hello</b> <bad>tag</bad>",
		},
	})
	if err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}
	if len(requests) != 2 {
		t.Fatalf("expected 2 publish attempts, got %d", len(requests))
	}
	first, _ := url.QueryUnescape(requests[0])
	second, _ := url.QueryUnescape(requests[1])
	if !strings.Contains(first, "parse_mode=HTML") {
		t.Fatalf("expected first request to use HTML parse mode, got %s", first)
	}
	if strings.Contains(second, "parse_mode=HTML") {
		t.Fatalf("expected fallback request without parse_mode, got %s", second)
	}
	if !strings.Contains(second, "text=Hello tag") {
		t.Fatalf("expected fallback request to strip tags, got %s", second)
	}
}

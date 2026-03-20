package telegramops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

type Dialog struct {
	ID       int64  `json:"id"`
	Ref      string `json:"ref"`
	Title    string `json:"title"`
	Username string `json:"username"`
	Type     string `json:"type"`
}

type Message struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
	Date string `json:"date"`
}

func New(baseURL, apiKey string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *Client) Enabled() bool {
	return strings.TrimSpace(c.baseURL) != ""
}

func (c *Client) Health(ctx context.Context) error {
	if !c.Enabled() {
		return fmt.Errorf("telegram operator is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	return c.doJSON(req, nil)
}

func (c *Client) ResolveChat(ctx context.Context, ref string) (Dialog, error) {
	var payload Dialog
	err := c.post(ctx, "/resolve", map[string]any{"ref": ref}, &payload)
	return payload, err
}

func (c *Client) JoinChat(ctx context.Context, ref string) (Dialog, error) {
	var payload Dialog
	err := c.post(ctx, "/join", map[string]any{"ref": ref}, &payload)
	return payload, err
}

func (c *Client) LeaveChat(ctx context.Context, ref string) (Dialog, error) {
	var payload Dialog
	err := c.post(ctx, "/leave", map[string]any{"ref": ref}, &payload)
	return payload, err
}

func (c *Client) ListDialogs(ctx context.Context, limit int) ([]Dialog, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", fmt.Sprintf("%d", limit))
	}
	endpoint := c.baseURL + "/dialogs"
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Dialogs []Dialog `json:"dialogs"`
	}
	if err := c.doJSON(req, &payload); err != nil {
		return nil, err
	}
	return payload.Dialogs, nil
}

func (c *Client) GetLatestMessages(ctx context.Context, ref string, limit int) ([]Message, error) {
	var payload struct {
		Messages []Message `json:"messages"`
	}
	err := c.post(ctx, "/latest", map[string]any{"ref": ref, "limit": limit}, &payload)
	return payload.Messages, err
}

func (c *Client) SearchMessages(ctx context.Context, ref, query string, limit int) ([]Message, error) {
	var payload struct {
		Messages []Message `json:"messages"`
	}
	err := c.post(ctx, "/search", map[string]any{"ref": ref, "query": query, "limit": limit}, &payload)
	return payload.Messages, err
}

func (c *Client) post(ctx context.Context, path string, body any, dst any) error {
	if !c.Enabled() {
		return fmt.Errorf("telegram operator is not configured")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doJSON(req, dst)
}

func (c *Client) doJSON(req *http.Request, dst any) error {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("telegram operator status %d: %s", resp.StatusCode, string(body))
	}
	if dst == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

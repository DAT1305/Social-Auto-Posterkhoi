package notebooklmops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	baseURL        string
	apiKey         string
	httpClient     *http.Client
	longHTTPClient *http.Client
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type ToolResult struct {
	Name string          `json:"name"`
	Text string          `json:"text"`
	JSON json.RawMessage `json:"json,omitempty"`
}

func New(baseURL, apiKey string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Timeout: timeout,
		},
		longHTTPClient: &http.Client{
			Timeout: 12 * time.Minute,
		},
	}
}

func (c *Client) Enabled() bool {
	return strings.TrimSpace(c.baseURL) != ""
}

func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("notebooklm operator is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := c.doJSON(req, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("notebooklm operator is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/tools", nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Tools []Tool `json:"tools"`
	}
	if err := c.doJSON(req, &payload); err != nil {
		return nil, err
	}
	return payload.Tools, nil
}

func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (ToolResult, error) {
	if !c.Enabled() {
		return ToolResult{}, fmt.Errorf("notebooklm operator is not configured")
	}
	body, err := json.Marshal(map[string]any{
		"name":      strings.TrimSpace(name),
		"arguments": arguments,
	})
	if err != nil {
		return ToolResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/call", bytes.NewReader(body))
	if err != nil {
		return ToolResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	var payload ToolResult
	if err := c.doJSONWithClient(c.httpClientForTool(name), req, &payload); err != nil {
		return ToolResult{}, err
	}
	return payload, nil
}

func (c *Client) doJSON(req *http.Request, dst any) error {
	return c.doJSONWithClient(c.httpClient, req, dst)
}

func (c *Client) doJSONWithClient(httpClient *http.Client, req *http.Request, dst any) error {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return fmt.Errorf("notebooklm operator status %d: %s", resp.StatusCode, string(payload))
	}
	if dst == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func (c *Client) httpClientForTool(name string) *http.Client {
	switch strings.TrimSpace(name) {
	case "setup_auth", "re_auth", "ask_question":
		return c.longHTTPClient
	default:
		return c.httpClient
	}
}

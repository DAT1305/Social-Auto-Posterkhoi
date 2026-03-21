package facebookops

import (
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
	httpClient *http.Client
}

type PagePost struct {
	ID          string `json:"id"`
	Message     string `json:"message"`
	CreatedTime string `json:"created_time"`
	Permalink   string `json:"permalink_url"`
	FullPicture string `json:"full_picture"`
}

type CommentResult struct {
	ID string `json:"id"`
}

func New(baseURL string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *Client) Enabled() bool {
	return strings.TrimSpace(c.baseURL) != ""
}

func (c *Client) ListPagePosts(ctx context.Context, pageID, accessToken string, limit int) ([]PagePost, error) {
	return c.listPosts(ctx, pageID, accessToken, limit)
}

func (c *Client) ListPublicPagePosts(ctx context.Context, pageRef, accessToken string, limit int) ([]PagePost, error) {
	return c.listPosts(ctx, pageRef, accessToken, limit)
}

func (c *Client) listPosts(ctx context.Context, pageRef, accessToken string, limit int) ([]PagePost, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("facebook graph client is not configured")
	}
	if strings.TrimSpace(pageRef) == "" {
		return nil, fmt.Errorf("page id is required")
	}
	if strings.TrimSpace(accessToken) == "" {
		return nil, fmt.Errorf("access token is required")
	}
	if limit <= 0 {
		limit = 5
	}

	query := url.Values{}
	query.Set("fields", "id,message,created_time,permalink_url,full_picture")
	query.Set("limit", fmt.Sprintf("%d", limit))
	query.Set("access_token", accessToken)

	endpoint := fmt.Sprintf("%s/%s/posts?%s", c.baseURL, strings.TrimSpace(pageRef), query.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("facebook graph posts failed: %s", string(payload))
	}

	var parsed struct {
		Data []PagePost `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	return parsed.Data, nil
}

func (c *Client) CommentOnObject(ctx context.Context, objectID, message, accessToken string) (CommentResult, error) {
	if !c.Enabled() {
		return CommentResult{}, fmt.Errorf("facebook graph client is not configured")
	}
	if strings.TrimSpace(objectID) == "" {
		return CommentResult{}, fmt.Errorf("object id is required")
	}
	if strings.TrimSpace(message) == "" {
		return CommentResult{}, fmt.Errorf("comment message is required")
	}
	if strings.TrimSpace(accessToken) == "" {
		return CommentResult{}, fmt.Errorf("access token is required")
	}

	form := url.Values{}
	form.Set("message", strings.TrimSpace(message))
	form.Set("access_token", strings.TrimSpace(accessToken))

	endpoint := fmt.Sprintf("%s/%s/comments", c.baseURL, strings.TrimSpace(objectID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return CommentResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return CommentResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return CommentResult{}, fmt.Errorf("facebook graph comment failed: %s", string(payload))
	}

	var parsed CommentResult
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return CommentResult{}, err
	}
	return parsed, nil
}

package publisher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"autocontentuploadai/internal/domain"
)

type Publisher interface {
	Publish(context.Context, domain.PublishRequest) (domain.PublishResult, error)
}

type Router struct {
	telegram Publisher
	graph    Publisher
	personal Publisher
}

func NewRouter(telegram Publisher, graph Publisher, personal Publisher) *Router {
	return &Router{telegram: telegram, graph: graph, personal: personal}
}

func (r *Router) Publish(ctx context.Context, req domain.PublishRequest) (domain.PublishResult, error) {
	switch req.Channel.Kind {
	case domain.ChannelKindTelegram:
		return r.telegram.Publish(ctx, req)
	case domain.ChannelKindFacebookPage, domain.ChannelKindFacebookGroup:
		return r.graph.Publish(ctx, req)
	case domain.ChannelKindFacebookPersonal:
		return r.personal.Publish(ctx, req)
	default:
		return domain.PublishResult{}, fmt.Errorf("unsupported channel kind: %s", req.Channel.Kind)
	}
}

type TelegramPublisher struct {
	botToken   string
	baseURL    string
	httpClient *http.Client
}

var telegramHTMLTagPattern = regexp.MustCompile(`</?[A-Za-z][^>]*>`)

func NewTelegram(botToken string, timeout time.Duration) *TelegramPublisher {
	return &TelegramPublisher{
		botToken: botToken,
		baseURL:  "https://api.telegram.org",
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (p *TelegramPublisher) Publish(ctx context.Context, req domain.PublishRequest) (domain.PublishResult, error) {
	if p.botToken == "" {
		return domain.PublishResult{}, fmt.Errorf("telegram bot token is not configured")
	}

	method := "sendMessage"
	form := url.Values{}
	form.Set("chat_id", req.Channel.ExternalID)
	form.Set("disable_web_page_preview", "true")
	parseMode := telegramParseMode(req.Post.Metadata)
	if parseMode != "" {
		form.Set("parse_mode", parseMode)
	}

	if len(req.Post.ImageURLs) > 0 {
		method = "sendPhoto"
		form.Set("photo", req.Post.ImageURLs[0])
		form.Set("caption", req.Post.Body)
	} else {
		form.Set("text", req.Post.Body)
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", strings.TrimRight(p.baseURL, "/"), p.botToken, method)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return domain.PublishResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return domain.PublishResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if parseMode != "" && isTelegramEntityParseError(string(body)) {
			fallbackForm := cloneURLValues(form)
			fallbackForm.Del("parse_mode")
			if method == "sendPhoto" {
				fallbackForm.Set("caption", stripTelegramHTML(req.Post.Body))
			} else {
				fallbackForm.Set("text", stripTelegramHTML(req.Post.Body))
			}
			return p.publishWithForm(ctx, method, fallbackForm)
		}
		return domain.PublishResult{}, fmt.Errorf("telegram publish failed: %s", string(body))
	}

	return decodeTelegramPublishResponse(resp.Body)
}

func (p *TelegramPublisher) publishWithForm(ctx context.Context, method string, form url.Values) (domain.PublishResult, error) {
	endpoint := fmt.Sprintf("%s/bot%s/%s", strings.TrimRight(p.baseURL, "/"), p.botToken, method)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return domain.PublishResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return domain.PublishResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return domain.PublishResult{}, fmt.Errorf("telegram publish failed: %s", string(body))
	}

	return decodeTelegramPublishResponse(resp.Body)
}

func decodeTelegramPublishResponse(body io.Reader) (domain.PublishResult, error) {
	var payload struct {
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		return domain.PublishResult{}, err
	}

	return domain.PublishResult{
		RemoteID: fmt.Sprintf("%d", payload.Result.MessageID),
		Status:   "published",
		Metadata: map[string]any{"provider": "telegram"},
	}, nil
}

func telegramParseMode(metadata map[string]any) string {
	if metadata != nil {
		if value, ok := metadata["telegram_parse_mode"].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return "HTML"
}

func isTelegramEntityParseError(body string) bool {
	normalized := strings.ToLower(body)
	return strings.Contains(normalized, "can't parse entities") || strings.Contains(normalized, "unsupported start tag")
}

func stripTelegramHTML(text string) string {
	plain := telegramHTMLTagPattern.ReplaceAllString(text, "")
	plain = strings.ReplaceAll(plain, "&nbsp;", " ")
	plain = strings.ReplaceAll(plain, "&amp;", "&")
	plain = strings.ReplaceAll(plain, "&lt;", "<")
	plain = strings.ReplaceAll(plain, "&gt;", ">")
	return strings.TrimSpace(plain)
}

func cloneURLValues(src url.Values) url.Values {
	dst := url.Values{}
	for key, values := range src {
		dst[key] = append([]string{}, values...)
	}
	return dst
}

type FacebookGraphPublisher struct {
	baseURL    string
	httpClient *http.Client
}

func NewFacebookGraph(baseURL string, timeout time.Duration) *FacebookGraphPublisher {
	return &FacebookGraphPublisher{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (p *FacebookGraphPublisher) Publish(ctx context.Context, req domain.PublishRequest) (domain.PublishResult, error) {
	tokenEnvKey, _ := req.Channel.Config["token_env_key"].(string)
	if tokenEnvKey == "" {
		return domain.PublishResult{}, fmt.Errorf("facebook channel %s is missing token_env_key", req.Channel.ID)
	}
	accessToken := os.Getenv(tokenEnvKey)
	if accessToken == "" {
		return domain.PublishResult{}, fmt.Errorf("facebook access token env %s is empty", tokenEnvKey)
	}

	path := "/feed"
	form := url.Values{}
	form.Set("access_token", accessToken)
	if len(req.Post.ImageURLs) > 0 {
		path = "/photos"
		form.Set("url", req.Post.ImageURLs[0])
		form.Set("caption", req.Post.Body)
	} else {
		form.Set("message", req.Post.Body)
	}

	endpoint := fmt.Sprintf("%s/%s%s", p.baseURL, req.Channel.ExternalID, path)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return domain.PublishResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return domain.PublishResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return domain.PublishResult{}, fmt.Errorf("facebook graph publish failed: %s", string(body))
	}

	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return domain.PublishResult{}, err
	}

	id, _ := payload["id"].(string)
	if id == "" {
		id = fmt.Sprintf("%v", payload["post_id"])
	}

	result := domain.PublishResult{
		RemoteID: id,
		Status:   "published",
		Metadata: payload,
	}
	if autoReply := facebookCommentAutoReply(req.Channel.Config); autoReply != "" && id != "" {
		commentID, commentErr := p.commentOnObject(ctx, id, autoReply, accessToken)
		if commentErr == nil {
			result.Metadata["auto_comment_id"] = commentID
		} else {
			result.Metadata["auto_comment_error"] = commentErr.Error()
		}
	}
	return result, nil
}

func (p *FacebookGraphPublisher) commentOnObject(ctx context.Context, objectID, message, accessToken string) (string, error) {
	form := url.Values{}
	form.Set("message", strings.TrimSpace(message))
	form.Set("access_token", strings.TrimSpace(accessToken))
	endpoint := fmt.Sprintf("%s/%s/comments", p.baseURL, strings.TrimSpace(objectID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return "", fmt.Errorf("facebook graph auto comment failed: %s", string(body))
	}

	var payload struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.ID), nil
}

func facebookCommentAutoReply(config map[string]any) string {
	if config == nil {
		return ""
	}
	raw, _ := config["brand_profile"].(map[string]any)
	if raw == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(raw["comment_auto_reply"]))
}

type FacebookPersonalPublisher struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewFacebookPersonal(baseURL, apiKey string, timeout time.Duration) *FacebookPersonalPublisher {
	return &FacebookPersonalPublisher{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (p *FacebookPersonalPublisher) Publish(ctx context.Context, req domain.PublishRequest) (domain.PublishResult, error) {
	payload := map[string]any{
		"profile_id": req.Channel.ExternalID,
		"post_id":    req.Post.ID,
		"body":       req.Post.Body,
		"image_urls": req.Post.ImageURLs,
		"metadata":   req.Post.Metadata,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return domain.PublishResult{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/publish", bytes.NewReader(body))
	if err != nil {
		return domain.PublishResult{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return domain.PublishResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return domain.PublishResult{}, fmt.Errorf("facebook automation publish failed: %s", string(body))
	}

	var parsed map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return domain.PublishResult{}, err
	}

	remoteID, _ := parsed["id"].(string)
	return domain.PublishResult{
		RemoteID: remoteID,
		Status:   "published",
		Metadata: parsed,
	}, nil
}

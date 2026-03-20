package weboperator

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"regexp"
	"strings"
	"time"

	"autocontentuploadai/internal/websearch"
)

type Server struct {
	apiKey     string
	httpClient *http.Client
	logger     *slog.Logger
}

func New(apiKey string, timeout time.Duration, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		apiKey: apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		logger: logger,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/search", s.handleSearch)
	mux.HandleFunc("/fetch", s.handleFetch)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Query string `json:"query"`
		Mode  string `json:"mode"`
		Limit int    `json:"limit"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	req.Mode = strings.ToLower(strings.TrimSpace(req.Mode))
	if req.Query == "" {
		http.Error(w, `{"error":"query is required"}`, http.StatusBadRequest)
		return
	}
	if req.Limit <= 0 || req.Limit > 10 {
		req.Limit = 5
	}
	if req.Mode == "" {
		req.Mode = "news"
	}

	var (
		results []websearch.Result
		err     error
	)
	switch req.Mode {
	case "news":
		results, err = s.searchGoogleNews(r.Context(), req.Query, req.Limit)
	case "web":
		results, err = s.searchDuckDuckGo(r.Context(), req.Query, req.Limit)
	default:
		http.Error(w, `{"error":"mode must be 'news' or 'web'"}`, http.StatusBadRequest)
		return
	}
	if err != nil {
		s.logger.Error("web operator search failed", "mode", req.Mode, "query", req.Query, "error", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadGateway)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query":   req.Query,
		"mode":    req.Mode,
		"results": results,
	})
}

func (s *Server) handleFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" {
		http.Error(w, `{"error":"url is required"}`, http.StatusBadRequest)
		return
	}

	article, err := s.fetchArticle(r.Context(), req.URL)
	if err != nil {
		s.logger.Error("web operator fetch failed", "url", req.URL, "error", err)
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, article)
}

func (s *Server) authorized(r *http.Request) bool {
	if strings.TrimSpace(s.apiKey) == "" {
		return true
	}
	return r.Header.Get("Authorization") == "Bearer "+s.apiKey
}

type googleNewsRSS struct {
	Channel struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Source  string `xml:"source"`
		} `xml:"item"`
	} `xml:"channel"`
}

func (s *Server) searchGoogleNews(ctx context.Context, query string, limit int) ([]websearch.Result, error) {
	url := "https://news.google.com/rss/search?q=" + neturl.QueryEscape(query) + "&hl=en-US&gl=US&ceid=US:en"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "autocontent-web-operator/1.0")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("google news returned status %d: %s", resp.StatusCode, string(payload))
	}

	var feed googleNewsRSS
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, err
	}

	results := make([]websearch.Result, 0, limit)
	for _, item := range feed.Channel.Items {
		if len(results) >= limit {
			break
		}
		urlValue := strings.TrimSpace(item.Link)
		if resolvedURL, err := s.resolveNewsResultURL(ctx, item.Title, item.Source); err == nil && strings.TrimSpace(resolvedURL) != "" {
			urlValue = resolvedURL
		}
		results = append(results, websearch.Result{
			Title:       strings.TrimSpace(item.Title),
			URL:         urlValue,
			Snippet:     strings.TrimSpace(item.Title),
			Source:      strings.TrimSpace(item.Source),
			PublishedAt: normalizePublishedAt(item.PubDate),
		})
	}
	return results, nil
}

func (s *Server) resolveNewsResultURL(ctx context.Context, title, source string) (string, error) {
	queryTitle := strings.TrimSpace(title)
	source = strings.TrimSpace(source)
	if source != "" {
		suffix := " - " + source
		if strings.HasSuffix(strings.ToLower(queryTitle), strings.ToLower(suffix)) {
			queryTitle = strings.TrimSpace(queryTitle[:len(queryTitle)-len(suffix)])
		}
	}
	query := strings.TrimSpace(queryTitle + " " + source)
	if query == "" {
		return "", fmt.Errorf("empty news query")
	}

	results, err := s.searchDuckDuckGo(ctx, query, 1)
	if err != nil {
		return "", err
	}
	if len(results) == 0 {
		return "", fmt.Errorf("no resolved url")
	}
	resolved := strings.TrimSpace(results[0].URL)
	if resolved == "" || strings.Contains(resolved, "news.google.com/") {
		return "", fmt.Errorf("no usable resolved url")
	}
	return resolved, nil
}

var (
	duckResultRe  = regexp.MustCompile(`(?s)<div class="result results_links results_links_deep web-result[^"]*".*?</div>\s*</div>`)
	duckAnchorRe  = regexp.MustCompile(`(?s)<a[^>]*class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	duckSnippetRe = regexp.MustCompile(`(?s)<a[^>]*class="result__snippet"[^>]*>(.*?)</a>|<div[^>]*class="result__snippet"[^>]*>(.*?)</div>`)
	htmlTagRe     = regexp.MustCompile(`(?s)<[^>]+>`)
	scriptTagRe   = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	styleTagRe    = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	commentRe     = regexp.MustCompile(`(?s)<!--.*?-->`)
	metaTagRe     = regexp.MustCompile(`(?is)<meta[^>]+(?:name|property)=["']([^"']+)["'][^>]+content=["']([^"']*)["'][^>]*>|<meta[^>]+content=["']([^"']*)["'][^>]+(?:name|property)=["']([^"']+)["'][^>]*>`)
	titleTagRe    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	h1TagRe       = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	articleTagRe  = regexp.MustCompile(`(?is)<article[^>]*>(.*?)</article>`)
	pTagRe        = regexp.MustCompile(`(?is)<p[^>]*>(.*?)</p>`)
	timeTagRe     = regexp.MustCompile(`(?is)<time[^>]*(?:datetime=["']([^"']+)["'])?[^>]*>(.*?)</time>`)
)

func (s *Server) searchDuckDuckGo(ctx context.Context, query string, limit int) ([]websearch.Result, error) {
	url := "https://html.duckduckgo.com/html/?q=" + neturl.QueryEscape(query) + "&kl=us-en"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; autocontent-web-operator/1.0)")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("duckduckgo returned status %d: %s", resp.StatusCode, string(payload))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	matches := duckResultRe.FindAllString(string(raw), limit)
	results := make([]websearch.Result, 0, len(matches))
	for _, chunk := range matches {
		anchor := duckAnchorRe.FindStringSubmatch(chunk)
		if len(anchor) < 3 {
			continue
		}
		snippet := ""
		if found := duckSnippetRe.FindStringSubmatch(chunk); len(found) >= 3 {
			snippet = firstNonEmpty(found[1], found[2])
		}
		urlValue := extractDuckDuckGoTarget(anchor[1])
		results = append(results, websearch.Result{
			Title:   cleanHTML(anchor[2]),
			URL:     urlValue,
			Snippet: cleanHTML(snippet),
			Source:  sourceHost(urlValue),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

func normalizePublishedAt(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	formats := []string{
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
	}
	for _, format := range formats {
		parsed, err := time.Parse(format, value)
		if err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return value
}

func extractDuckDuckGoTarget(raw string) string {
	raw = html.UnescapeString(strings.TrimSpace(raw))
	parsed, err := neturl.Parse(raw)
	if err == nil {
		if target := parsed.Query().Get("uddg"); target != "" {
			return target
		}
	}
	return raw
}

func cleanHTML(value string) string {
	cleaned := htmlTagRe.ReplaceAllString(value, " ")
	cleaned = html.UnescapeString(cleaned)
	return strings.Join(strings.Fields(cleaned), " ")
}

func sourceHost(raw string) string {
	parsed, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimPrefix(parsed.Host, "www."), "m.")
}

func (s *Server) fetchArticle(ctx context.Context, rawURL string) (websearch.Article, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return websearch.Article{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; autocontent-web-operator/1.0)")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return websearch.Article{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return websearch.Article{}, fmt.Errorf("article returned status %d: %s", resp.StatusCode, string(payload))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil {
		return websearch.Article{}, err
	}
	htmlDoc := string(raw)
	extracted := extractArticle(htmlDoc)
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if extracted.Source == "" {
		extracted.Source = sourceHost(finalURL)
	}
	extracted.URL = rawURL
	extracted.FinalURL = finalURL
	return extracted, nil
}

func extractArticle(htmlDoc string) websearch.Article {
	cleaned := commentRe.ReplaceAllString(htmlDoc, " ")
	cleaned = scriptTagRe.ReplaceAllString(cleaned, " ")
	cleaned = styleTagRe.ReplaceAllString(cleaned, " ")

	metadata := extractMetaMap(cleaned)
	title := firstNonEmpty(
		metadata["og:title"],
		metadata["twitter:title"],
		extractFirstCapture(h1TagRe, cleaned),
		extractFirstCapture(titleTagRe, cleaned),
	)
	summary := firstNonEmpty(
		metadata["description"],
		metadata["og:description"],
		metadata["twitter:description"],
	)
	publishedAt := firstNonEmpty(
		metadata["article:published_time"],
		metadata["og:published_time"],
		extractFirstCapture(timeTagRe, cleaned),
	)
	body := extractBodyText(cleaned)

	return websearch.Article{
		Title:       cleanHTML(title),
		Source:      strings.TrimSpace(metadata["og:site_name"]),
		PublishedAt: strings.TrimSpace(publishedAt),
		Summary:     cleanHTML(summary),
		Content:     body,
	}
}

func extractMetaMap(htmlDoc string) map[string]string {
	matches := metaTagRe.FindAllStringSubmatch(htmlDoc, -1)
	out := make(map[string]string, len(matches))
	for _, match := range matches {
		key := strings.ToLower(strings.TrimSpace(firstNonEmpty(match[1], match[4])))
		value := strings.TrimSpace(firstNonEmpty(match[2], match[3]))
		if key == "" || value == "" {
			continue
		}
		if _, exists := out[key]; !exists {
			out[key] = value
		}
	}
	return out
}

func extractBodyText(htmlDoc string) string {
	target := htmlDoc
	if article := extractFirstCapture(articleTagRe, htmlDoc); strings.TrimSpace(article) != "" {
		target = article
	}

	paragraphMatches := pTagRe.FindAllStringSubmatch(target, -1)
	parts := make([]string, 0, len(paragraphMatches))
	for _, match := range paragraphMatches {
		text := cleanHTML(match[1])
		if len(text) < 40 {
			continue
		}
		parts = append(parts, text)
		if len(parts) >= 12 {
			break
		}
	}
	body := strings.Join(parts, "\n\n")
	if len(body) > 4000 {
		body = body[:4000]
	}
	return strings.TrimSpace(body)
}

func extractFirstCapture(re *regexp.Regexp, value string) string {
	match := re.FindStringSubmatch(value)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

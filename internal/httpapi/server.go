package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"autocontentuploadai/internal/domain"
)

type Server struct {
	admin        adminService
	ingestAPIKey string
}

type adminService interface {
	Health(ctx context.Context) error
	ListMirrorRules(ctx context.Context) ([]domain.SourceRule, error)
	IngestTelegramSourceEvent(ctx context.Context, sourceChatID, sourceChatName, sourceChatType string, sourceMessageID int64, text string, imageRefs []string) (int, error)
}

func New(admin adminService, ingestAPIKey string) *Server {
	return &Server{admin: admin, ingestAPIKey: ingestAPIKey}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.healthz)
	mux.HandleFunc("/readyz", s.readyz)
	mux.HandleFunc("/internal/telegram-source/rules", s.telegramSourceRules)
	mux.HandleFunc("/internal/telegram-source/events", s.telegramSourceEvents)
	return mux
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if err := s.admin.Health(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) telegramSourceRules(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	rules, err := s.admin.ListMirrorRules(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	type item struct {
		SourceRef       string `json:"source_ref"`
		SourceChatName  string `json:"source_chat_name"`
		SourceChatType  string `json:"source_chat_type"`
		TargetChannelID string `json:"target_channel_id"`
		Enabled         bool   `json:"enabled"`
		RewritePrompt   string `json:"rewrite_prompt"`
	}

	response := make([]item, 0, len(rules))
	for _, rule := range rules {
		response = append(response, item{
			SourceRef:       rule.SourceChatID,
			SourceChatName:  rule.SourceChatName,
			SourceChatType:  rule.SourceChatType,
			TargetChannelID: rule.TargetChannelID,
			Enabled:         rule.Enabled,
			RewritePrompt:   rule.RewritePrompt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"rules": response})
}

func (s *Server) telegramSourceEvents(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var payload struct {
		SourceChatID    string   `json:"source_chat_id"`
		SourceChatName  string   `json:"source_chat_name"`
		SourceChatType  string   `json:"source_chat_type"`
		SourceMessageID int64    `json:"source_message_id"`
		Text            string   `json:"text"`
		ImageRefs       []string `json:"image_refs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(payload.SourceChatID) == "" || payload.SourceMessageID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source_chat_id and source_message_id are required"})
		return
	}

	count, err := s.admin.IngestTelegramSourceEvent(
		r.Context(),
		strings.TrimSpace(payload.SourceChatID),
		strings.TrimSpace(payload.SourceChatName),
		strings.TrimSpace(payload.SourceChatType),
		payload.SourceMessageID,
		payload.Text,
		payload.ImageRefs,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "accepted",
		"scheduled_created": count,
	})
}

func (s *Server) authorized(r *http.Request) bool {
	if s.ingestAPIKey == "" {
		return true
	}
	return strings.TrimSpace(r.Header.Get("Authorization")) == "Bearer "+s.ingestAPIKey
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

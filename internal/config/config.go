package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	AppHost                  string
	AppPort                  string
	AppEnv                   string
	DatabaseURL              string
	DefaultWorkspaceName     string
	DefaultWorkspaceTimezone string
	TelegramBotToken         string
	TelegramPollInterval     time.Duration
	AgentBaseURL             string
	AgentAPIKey              string
	AgentModel               string
	AgentTimeout             time.Duration
	AgentSkillsDir           string
	AgentUserSkillsDir       string
	AgentGuidePath           string
	FacebookGraphBaseURL     string
	FacebookAutomationURL    string
	FacebookAutomationAPIKey string
	SourceIngestAPIKey       string
	TelegramOpsBaseURL       string
	TelegramOpsAPIKey        string
	WebOperatorBaseURL       string
	WebOperatorAPIKey        string
	NotebookLMBaseURL        string
	NotebookLMAPIKey         string
	PublisherHTTPTimeout     time.Duration
	SchedulerPollInterval    time.Duration
	SchedulerBatchSize       int
	JobMaxAttempts           int
	SourceRewriteDelay       time.Duration
}

func Load() (Config, error) {
	_ = godotenv.Load()

	cfg := Config{
		AppHost:                  getEnv("APP_HOST", "0.0.0.0"),
		AppPort:                  getEnv("APP_PORT", "8080"),
		AppEnv:                   getEnv("APP_ENV", "development"),
		DatabaseURL:              os.Getenv("DATABASE_URL"),
		DefaultWorkspaceName:     getEnv("WORKSPACE_DEFAULT_NAME", "default"),
		DefaultWorkspaceTimezone: getEnv("WORKSPACE_DEFAULT_TIMEZONE", "Asia/Ho_Chi_Minh"),
		TelegramBotToken:         os.Getenv("TELEGRAM_BOT_TOKEN"),
		AgentBaseURL:             os.Getenv("AGENT_BASE_URL"),
		AgentAPIKey:              os.Getenv("AGENT_API_KEY"),
		AgentModel:               getEnv("AGENT_MODEL", "gpt-4.1-mini"),
		AgentSkillsDir:           getEnv("AGENT_SKILLS_DIR", "skills"),
		AgentUserSkillsDir:       getEnv("AGENT_USER_SKILLS_DIR", "user_skills"),
		AgentGuidePath:           getEnv("AGENT_GUIDE_PATH", ""),
		FacebookGraphBaseURL:     getEnv("FACEBOOK_GRAPH_BASE_URL", "https://graph.facebook.com/v22.0"),
		FacebookAutomationURL:    getEnv("FACEBOOK_AUTOMATION_BASE_URL", "http://127.0.0.1:8099"),
		FacebookAutomationAPIKey: os.Getenv("FACEBOOK_AUTOMATION_API_KEY"),
		SourceIngestAPIKey:       getEnv("SOURCE_INGEST_API_KEY", "local-source-key"),
		TelegramOpsBaseURL:       getEnv("TELEGRAM_OPS_BASE_URL", ""),
		TelegramOpsAPIKey:        getEnv("TELEGRAM_OPS_API_KEY", ""),
		WebOperatorBaseURL:       getEnv("WEB_OPERATOR_BASE_URL", ""),
		WebOperatorAPIKey:        getEnv("WEB_OPERATOR_API_KEY", ""),
		NotebookLMBaseURL:        getEnv("NOTEBOOKLM_OPERATOR_BASE_URL", ""),
		NotebookLMAPIKey:         getEnv("NOTEBOOKLM_OPERATOR_API_KEY", ""),
	}

	var err error
	if cfg.TelegramPollInterval, err = parseDuration("TELEGRAM_POLL_INTERVAL", "10s"); err != nil {
		return Config{}, err
	}
	if cfg.AgentTimeout, err = parseDuration("AGENT_TIMEOUT", "45s"); err != nil {
		return Config{}, err
	}
	if cfg.PublisherHTTPTimeout, err = parseDuration("PUBLISHER_HTTP_TIMEOUT", "30s"); err != nil {
		return Config{}, err
	}
	if cfg.SchedulerPollInterval, err = parseDuration("SCHEDULER_POLL_INTERVAL", "10s"); err != nil {
		return Config{}, err
	}
	if cfg.SourceRewriteDelay, err = parseDuration("SOURCE_REWRITE_DELAY", "2m"); err != nil {
		return Config{}, err
	}
	if cfg.SchedulerBatchSize, err = parseInt("SCHEDULER_BATCH_SIZE", 10); err != nil {
		return Config{}, err
	}
	if cfg.JobMaxAttempts, err = parseInt("JOB_MAX_ATTEMPTS", 3); err != nil {
		return Config{}, err
	}

	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if cfg.AgentBaseURL == "" {
		return Config{}, errors.New("AGENT_BASE_URL is required")
	}
	if cfg.AgentAPIKey == "" {
		return Config{}, errors.New("AGENT_API_KEY is required")
	}

	return cfg, nil
}

func (c Config) HTTPAddress() string {
	return fmt.Sprintf("%s:%s", c.AppHost, c.AppPort)
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func parseDuration(key, fallback string) (time.Duration, error) {
	return time.ParseDuration(getEnv(key, fallback))
}

func parseInt(key string, fallback int) (int, error) {
	value := getEnv(key, strconv.Itoa(fallback))
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return parsed, nil
}

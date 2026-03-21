package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"autocontentuploadai/internal/agent"
	"autocontentuploadai/internal/config"
	"autocontentuploadai/internal/facebookops"
	"autocontentuploadai/internal/httpapi"
	"autocontentuploadai/internal/notebooklmops"
	"autocontentuploadai/internal/publisher"
	"autocontentuploadai/internal/scheduler"
	"autocontentuploadai/internal/service"
	"autocontentuploadai/internal/store"
	"autocontentuploadai/internal/telegrambot"
	"autocontentuploadai/internal/telegramops"
	"autocontentuploadai/internal/websearch"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	st, err := store.NewPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to connect database", "error", err)
		os.Exit(1)
	}

	agentClient := agent.NewClient(cfg.AgentBaseURL, cfg.AgentAPIKey, cfg.AgentModel, cfg.AgentTimeout, cfg.AgentSkillsDir)
	agentClient.ConfigurePromptSources(cfg.AgentUserSkillsDir, detectAgentGuidePath(cfg.AgentGuidePath))
	agentClient.ReloadSkills()
	telegramOpsClient := telegramops.New(cfg.TelegramOpsBaseURL, cfg.TelegramOpsAPIKey, cfg.AgentTimeout)
	webSearchClient := websearch.New(cfg.WebOperatorBaseURL, cfg.WebOperatorAPIKey, cfg.AgentTimeout)
	notebookLMClient := notebooklmops.New(cfg.NotebookLMBaseURL, cfg.NotebookLMAPIKey, cfg.AgentTimeout)
	facebookOpsClient := facebookops.New(cfg.FacebookGraphBaseURL, cfg.AgentTimeout)
	adminService := service.NewAdminService(st, agentClient, telegramOpsClient, webSearchClient, notebookLMClient, facebookOpsClient, cfg.DefaultWorkspaceName, cfg.DefaultWorkspaceTimezone, cfg.SourceRewriteDelay)
	adminService.ConfigureSkillDirs(cfg.AgentUserSkillsDir, detectSystemSkillsDir())
	if _, err := adminService.EnsureWorkspace(ctx); err != nil {
		logger.Error("failed to ensure workspace", "error", err)
		os.Exit(1)
	}

	router := publisher.NewRouter(
		publisher.NewTelegram(cfg.TelegramBotToken, cfg.PublisherHTTPTimeout),
		publisher.NewFacebookGraph(cfg.FacebookGraphBaseURL, cfg.PublisherHTTPTimeout),
		publisher.NewFacebookPersonal(cfg.FacebookAutomationURL, cfg.FacebookAutomationAPIKey, cfg.PublisherHTTPTimeout),
	)
	sched := scheduler.New(st, router, cfg.SchedulerPollInterval, cfg.SchedulerBatchSize, cfg.JobMaxAttempts, logger)
	bot := telegrambot.New(cfg.TelegramBotToken, adminService, cfg.TelegramPollInterval)

	httpServer := &http.Server{
		Addr:    cfg.HTTPAddress(),
		Handler: httpapi.New(adminService, cfg.SourceIngestAPIKey).Handler(),
	}

	go func() {
		logger.Info("http server started", "addr", cfg.HTTPAddress())
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()

	go func() {
		if err := sched.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("scheduler stopped", "error", err)
			stop()
		}
	}()

	go func() {
		ticker := time.NewTicker(cfg.SchedulerPollInterval)
		defer ticker.Stop()
		for {
			if err := adminService.PollFacebookSourceRules(ctx, cfg.SchedulerBatchSize); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("facebook source poller failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	go func() {
		if err := bot.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("telegram bot stopped", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	_ = httpServer.Shutdown(context.Background())
}

func detectSystemSkillsDir() string {
	if explicit := os.Getenv("SYSTEM_SKILLS_DIR"); explicit != "" {
		return explicit
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(home, ".codex", "skills", ".system"),
		filepath.Join(home, ".codex-cli-alt", "skills", ".system"),
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && info.IsDir() {
			return candidate
		}
	}
	return ""
}

func detectAgentGuidePath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	candidates := []string{"AGENTS.md", "agent.md"}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

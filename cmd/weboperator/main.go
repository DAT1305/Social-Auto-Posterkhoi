package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"autocontentuploadai/internal/weboperator"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := os.Getenv("WEB_OPERATOR_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18110"
	}
	apiKey := os.Getenv("WEB_OPERATOR_API_KEY")
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	server := &http.Server{
		Addr:    addr,
		Handler: weboperator.New(apiKey, 20*time.Second, logger).Handler(),
	}

	go func() {
		logger.Info("web operator started", "addr", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("web operator stopped", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Terrarium-Interactive/office-visualization/backend/internal/hub"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	secret := os.Getenv("AGENT_SHARED_SECRET")
	if secret == "" {
		slog.Error("AGENT_SHARED_SECRET is required and must not be empty")
		os.Exit(1)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	var allowedOrigins []string
	if rawOrigins := os.Getenv("ALLOWED_ORIGINS"); rawOrigins != "" {
		for _, item := range strings.Split(rawOrigins, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				allowedOrigins = append(allowedOrigins, trimmed)
			}
		}
	}

	studioConfig, err := parseStudioConfig(os.Getenv("STUDIO_CONFIG_B64"))
	if err != nil {
		slog.Error("invalid STUDIO_CONFIG_B64", "error", err)
		os.Exit(1)
	}

	h := hub.New(hub.Config{
		AgentSecret:    secret,
		AllowedOrigins: allowedOrigins,
		StudioConfig:   studioConfig,
	})

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           h.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting server", "port", port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	case <-sigCtx.Done():
		slog.Info("shutdown signal received")
	}

	h.Close()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}

func parseStudioConfig(b64 string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" {
		return json.RawMessage(`{}`), nil
	}

	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("base64 decode: %w", err)
	}

	var obj map[string]any
	if err := json.Unmarshal(decoded, &obj); err != nil {
		return nil, fmt.Errorf("JSON object expected: %w", err)
	}
	if obj == nil {
		return nil, errors.New("JSON object expected, got null")
	}

	normalized, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(normalized), nil
}

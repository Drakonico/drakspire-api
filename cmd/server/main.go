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

	"github.com/drakonico/drakspire-api/internal/api"
	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("server exited with error", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	env, err := config.LoadEnv()
	if err != nil {
		return err
	}

	cfg, err := config.LoadFile(env.ConfigPath)
	if err != nil {
		return err
	}

	if cfg.Team.JiraGroupID == "" && len(cfg.Team.Members) == 0 {
		logger.Warn("neither team.jira_group_id nor team.members is configured; /api/members will return an empty list")
	}

	var jiraClient jira.Client
	if env.JiraMode == config.JiraModeMock {
		logger.Warn("running in mock Jira mode; no requests will be sent to Jira Cloud")
		jiraClient = jira.NewMockClient()
	} else {
		jiraClient = jira.NewHTTPClient(env.JiraBaseURL, env.JiraEmail, env.JiraAPIToken)
	}

	svc := engine.New(cfg, env.JiraBaseURL, jiraClient, logger)
	router := api.NewRouter(cfg, svc, env.CORSAllowedOrigin, env.JiraMode, logger)

	server := &http.Server{
		Addr:              ":" + env.Port,
		Handler:           router,
		ReadHeaderTimeout: readHeaderTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting recommendation api server",
			"port", env.Port,
			"jira_mode", env.JiraMode,
			"config_path", env.ConfigPath,
			"categories_count", len(cfg.Categories),
			"cors_allowed_origin", env.CORSAllowedOrigin,
		)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
		logger.Info("shutdown signal received")
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return server.Shutdown(ctx)
	}
}

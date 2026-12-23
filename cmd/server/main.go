package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/drakonico/drakspire-api/internal/api"
	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
	"github.com/drakonico/drakspire-api/internal/logging"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	logLevel, parseErr := logging.ParseLevel(os.Getenv("LOG_LEVEL"))
	if parseErr != nil {
		// Fall back to info so bootstrap errors are still emitted as valid ECS JSON;
		// config.LoadEnv will report the invalid LOG_LEVEL value.
		logLevel = slog.LevelInfo
	}
	logger := logging.New(os.Stdout, logging.Options{
		Level:       logLevel,
		ServiceName: logging.DefaultServiceName,
	})
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("server exited with error",
			logging.EventAttr("event", []string{"process"}, []string{"end"}, "server_exit", "failure"),
			logging.ErrorAttr(err),
		)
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
		logger.Warn("neither team.jira_group_id nor team.members is configured; /api/members will return an empty list",
			logging.EventAttr("event", []string{"configuration"}, []string{"info"}, "config_validation", ""),
		)
	}

	var jiraClient jira.Client
	if env.JiraMode == config.JiraModeMock {
		logger.Warn("running in mock Jira mode; no requests will be sent to Jira Cloud",
			logging.EventAttr("event", []string{"process"}, []string{"info"}, "server_startup", ""),
			slog.Group("labels", slog.String("jira_mode", env.JiraMode)),
		)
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
		startAttrs := []any{
			logging.EventAttr("event", []string{"process"}, []string{"start"}, "server_startup", "success"),
		}
		labelAttrs := []any{
			slog.String("jira_mode", env.JiraMode),
			slog.String("config_path", env.ConfigPath),
			slog.String("categories_count", strconv.Itoa(len(cfg.Categories))),
			slog.String("cors_allowed_origin", env.CORSAllowedOrigin),
		}
		if portNum, portErr := strconv.Atoi(env.Port); portErr == nil {
			startAttrs = append(startAttrs, slog.Group("server", slog.Int("port", portNum)))
		} else {
			labelAttrs = append(labelAttrs, slog.String("server_port", env.Port))
		}
		startAttrs = append(startAttrs, slog.Group("labels", labelAttrs...))

		logger.Info("starting recommendation api server", startAttrs...)
		if serveErr := server.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case serveErr := <-errCh:
		return serveErr
	case <-sigCtx.Done():
		logger.Info("shutdown signal received",
			logging.EventAttr("event", []string{"process"}, []string{"end"}, "server_shutdown", "success"),
		)
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return server.Shutdown(ctx)
	}
}

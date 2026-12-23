package api

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
)

var accountIDPattern = regexp.MustCompile(`^[a-zA-Z0-9:._-]+$`)

// Engine defines the recommendation operations consumed by HTTP handlers.
// Implementations must be safe for concurrent use by multiple goroutines and
// honor ctx cancellation and deadlines.
type Engine interface {
	// GetMembers returns active team members from the configured Jira group or
	// falls back to static config entries when group lookup is unavailable.
	GetMembers(ctx context.Context) (engine.MembersResult, error)

	// Recommend computes WIP warnings, quota evaluations, the primary next task
	// recommendation, and up to engine.MaxUpcomingTasks ordered follow-ups for
	// accountID. Jira failures should be returned as *jira.APIError values so
	// handlers can map them to structured HTTP error envelopes.
	Recommend(ctx context.Context, accountID string) (engine.RecommendationResult, error)
}

type healthResponse struct {
	Status            string                   `json:"status"`
	Mode              string                   `json:"mode"`
	ConfigLoaded      bool                     `json:"config_loaded"`
	CategoriesCount   int                      `json:"categories_count"`
	QuotaWindow       configQuotaWindowPayload `json:"quota_window"`
	TeamCapacityHours float64                  `json:"team_capacity_hours"`
}

type configQuotaWindowPayload struct {
	Type        string `json:"type"`
	RollingDays int    `json:"rolling_days"`
}

// NewRouter constructs the HTTP handler exposing GET /api/health,
// GET /api/members, and GET /api/recommendation wrapped in WithRecovery,
// WithRequestLogging, and WithCORS middleware (in that outer-to-inner order).
//
// If logger is nil, slog.Default() is used. If jiraMode is empty, it defaults
// to config.JiraModeLive for health response reporting.
func NewRouter(cfg *config.Config, svc Engine, corsAllowedOrigin, jiraMode string, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	if jiraMode == "" {
		jiraMode = config.JiraModeLive
	}

	mux := http.NewServeMux()
	h := &handler{
		cfg:      cfg,
		engine:   svc,
		jiraMode: jiraMode,
		logger:   logger,
	}

	mux.HandleFunc("GET /api/health", h.handleHealth)
	mux.HandleFunc("GET /api/members", h.handleMembers)
	mux.HandleFunc("GET /api/recommendation", h.handleRecommendation)

	var root http.Handler = mux
	root = WithCORS(corsAllowedOrigin, logger, root)
	root = WithRequestLogging(logger, root)
	root = WithRecovery(logger, root)
	return root
}

type handler struct {
	cfg      *config.Config
	engine   Engine
	jiraMode string
	logger   *slog.Logger
}

func (h *handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(r.Context(), w, h.logger, http.StatusOK, healthResponse{
		Status:          "ok",
		Mode:            h.jiraMode,
		ConfigLoaded:    true,
		CategoriesCount: len(h.cfg.Categories),
		QuotaWindow: configQuotaWindowPayload{
			Type:        h.cfg.Team.QuotaWindow.Type,
			RollingDays: h.cfg.Team.QuotaWindow.RollingDays,
		},
		TeamCapacityHours: h.cfg.Team.TotalCapacityHours,
	})
}

func (h *handler) handleMembers(w http.ResponseWriter, r *http.Request) {
	res, err := h.engine.GetMembers(r.Context())
	if err != nil {
		writeDomainError(r.Context(), w, h.logger, err)
		return
	}
	writeJSON(r.Context(), w, h.logger, http.StatusOK, res)
}

func (h *handler) handleRecommendation(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get("accountId"))
	if accountID == "" {
		writeError(r.Context(), w, h.logger, http.StatusBadRequest, "INVALID_PARAMETER", "Query parameter 'accountId' is required.", nil)
		return
	}
	if !accountIDPattern.MatchString(accountID) {
		writeError(r.Context(), w, h.logger, http.StatusBadRequest, "INVALID_PARAMETER", "Query parameter 'accountId' contains invalid characters.", nil)
		return
	}

	res, err := h.engine.Recommend(r.Context(), accountID)
	if err != nil {
		writeDomainError(r.Context(), w, h.logger, err)
		return
	}
	writeJSON(r.Context(), w, h.logger, http.StatusOK, res)
}

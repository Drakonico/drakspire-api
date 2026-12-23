package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/drakonico/drakspire-api/internal/jira"
	"github.com/drakonico/drakspire-api/internal/logging"
)

// ErrorEnvelope is the structured JSON wrapper for all 4xx/5xx API responses.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody describes a machine-readable code, human-readable message, and optional details.
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func writeJSON(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.ErrorContext(ctx, "failed to encode JSON response",
			logging.EventAttr("event", []string{"web"}, []string{"error"}, "json_encode", "failure"),
			logging.ErrorAttr(err),
		)
	}
}

func writeError(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, status int, code, message string, details map[string]any) {
	writeJSON(ctx, w, logger, status, ErrorEnvelope{
		Error: ErrorBody{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

func writeDomainError(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, err error) {
	var apiErr *jira.APIError
	if errors.As(err, &apiErr) {
		status := http.StatusBadGateway
		switch apiErr.Kind {
		case jira.KindAuthFailed:
			status = http.StatusBadGateway
		case jira.KindFilterForbidden:
			status = http.StatusForbidden
		case jira.KindFilterNotFound:
			status = http.StatusUnprocessableEntity
		case jira.KindInvalidQuery:
			status = http.StatusUnprocessableEntity
		case jira.KindUpstream:
			status = http.StatusBadGateway
		}

		details := make(map[string]any)
		labelAttrs := make([]any, 0, 2)
		if apiErr.FilterID > 0 {
			details["filter_id"] = apiErr.FilterID
			labelAttrs = append(labelAttrs, slog.String("jira_filter_id", strconv.Itoa(apiErr.FilterID)))
		}
		if apiErr.FilterName != "" {
			details["filter_name"] = apiErr.FilterName
		}
		if len(apiErr.JiraMessages) > 0 {
			details["jira_messages"] = apiErr.JiraMessages
		}
		if apiErr.StatusCode > 0 {
			details["jira_status"] = apiErr.StatusCode
			labelAttrs = append(labelAttrs, slog.String("jira_status_code", strconv.Itoa(apiErr.StatusCode)))
		}
		if len(details) == 0 {
			details = nil
		}

		logAttrs := []any{
			logging.EventAttr("event", []string{"web"}, []string{"error"}, "jira_api_error", "failure"),
			slog.Group("http",
				slog.Group("response", slog.Int("status_code", status)),
			),
			logging.ErrorDetails(apiErr, string(apiErr.Kind), ""),
		}
		if len(labelAttrs) > 0 {
			logAttrs = append(logAttrs, slog.Group("labels", labelAttrs...))
		}

		logger.ErrorContext(ctx, "jira api error", logAttrs...)
		writeError(ctx, w, logger, status, string(apiErr.Kind), apiErr.Message, details)
		return
	}

	logger.ErrorContext(ctx, "internal server error",
		logging.EventAttr("event", []string{"web"}, []string{"error"}, "internal_server_error", "failure"),
		slog.Group("http",
			slog.Group("response", slog.Int("status_code", http.StatusInternalServerError)),
		),
		logging.ErrorAttr(err),
	)
	writeError(ctx, w, logger, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected internal error occurred.", nil)
}

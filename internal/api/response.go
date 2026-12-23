package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/drakonico/drakspire-api/internal/jira"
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

func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.Error("failed to encode JSON response", "error", err.Error())
	}
}

func writeError(w http.ResponseWriter, logger *slog.Logger, status int, code, message string, details map[string]any) {
	writeJSON(w, logger, status, ErrorEnvelope{
		Error: ErrorBody{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

func writeDomainError(w http.ResponseWriter, logger *slog.Logger, err error) {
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
		if apiErr.FilterID > 0 {
			details["filter_id"] = apiErr.FilterID
		}
		if apiErr.FilterName != "" {
			details["filter_name"] = apiErr.FilterName
		}
		if len(apiErr.JiraMessages) > 0 {
			details["jira_messages"] = apiErr.JiraMessages
		}
		if apiErr.StatusCode > 0 {
			details["jira_status"] = apiErr.StatusCode
		}
		if len(details) == 0 {
			details = nil
		}

		logger.Error("jira api error",
			"code", string(apiErr.Kind),
			"status", status,
			"filter_id", apiErr.FilterID,
			"error", apiErr.Error(),
		)
		writeError(w, logger, status, string(apiErr.Kind), apiErr.Message, details)
		return
	}

	logger.Error("internal server error", "error", err.Error())
	writeError(w, logger, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected internal error occurred.", nil)
}

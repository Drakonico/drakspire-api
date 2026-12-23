package jira

import (
	"errors"
	"fmt"
)

// ErrorKind classifies Jira Cloud API errors for structured HTTP mapping.
type ErrorKind string

const (
	// KindAuthFailed indicates Jira rejected the service account credentials (HTTP 401).
	KindAuthFailed ErrorKind = "JIRA_AUTH_FAILED"
	// KindFilterNotFound indicates a configured jira_filter_id does not exist.
	KindFilterNotFound ErrorKind = "JIRA_FILTER_NOT_FOUND"
	// KindFilterForbidden indicates a filter or resource is private or lacks permissions.
	KindFilterForbidden ErrorKind = "JIRA_FILTER_FORBIDDEN"
	// KindInvalidQuery indicates Jira rejected the JQL query (e.g., unbounded query or bad field).
	KindInvalidQuery ErrorKind = "JIRA_INVALID_QUERY"
	// KindUpstream indicates a network failure, timeout, rate limit, or Jira 5xx response.
	KindUpstream ErrorKind = "JIRA_UPSTREAM_ERROR"
)

// APIError is a structured error returned by the Jira Cloud HTTP client.
type APIError struct {
	Kind         ErrorKind
	StatusCode   int
	FilterID     int
	FilterName   string
	Message      string
	JiraMessages []string
	Err          error
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.FilterID > 0 {
		return fmt.Sprintf("%s (filter %d %q): %s", e.Kind, e.FilterID, e.FilterName, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Message)
}

// Unwrap returns the underlying error, if any.
func (e *APIError) Unwrap() error {
	return e.Err
}

// WithFilterContext clones an *APIError to attach filter metadata, or wraps another error.
func WithFilterContext(err error, filterID int, filterName string) error {
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		cloned := *apiErr
		cloned.FilterID = filterID
		if filterName != "" {
			cloned.FilterName = filterName
		}
		return &cloned
	}
	return &APIError{
		Kind:       KindUpstream,
		FilterID:   filterID,
		FilterName: filterName,
		Message:    err.Error(),
		Err:        err,
	}
}

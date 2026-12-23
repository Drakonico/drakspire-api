package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/drakonico/drakspire-api/internal/api"
	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
	"github.com/drakonico/drakspire-api/internal/logging"
)

type mockEngine struct {
	membersRes engine.MembersResult
	membersErr error
	recRes     engine.RecommendationResult
	recErr     error
}

func (m *mockEngine) GetMembers(_ context.Context) (engine.MembersResult, error) {
	return m.membersRes, m.membersErr
}

func (m *mockEngine) Recommend(_ context.Context, _ string) (engine.RecommendationResult, error) {
	return m.recRes, m.recErr
}

func testConfig() *config.Config {
	return &config.Config{
		Team: config.TeamConfig{
			TotalCapacityHours: 160,
			QuotaWindow:        config.QuotaWindowConfig{Type: config.QuotaWindowWeekly},
		},
		Categories: map[string]config.CategoryConfig{
			"bau": {ID: "bau", Priority: 1, Name: "BAU"},
		},
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRouter_Endpoints(t *testing.T) {
	t.Parallel()

	t.Run("GET /api/health returns 200 and config summary", func(t *testing.T) {
		t.Parallel()
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeMock, discardLogger())
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:4321" {
			t.Errorf("unexpected CORS header: %q", rec.Header().Get("Access-Control-Allow-Origin"))
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if body["status"] != "ok" || body["config_loaded"] != true || body["mode"] != config.JiraModeMock {
			t.Errorf("unexpected health payload: %+v", body)
		}
	})

	t.Run("CORS allows comma-separated origins", func(t *testing.T) {
		t.Parallel()
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321, http://127.0.0.1:4321", config.JiraModeMock, discardLogger())
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.Header.Set("Origin", "http://127.0.0.1:4321")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:4321" {
			t.Errorf("CORS header = %q, want http://127.0.0.1:4321", got)
		}

		disallowed := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		disallowed.Header.Set("Origin", "https://evil.example")
		disallowedRec := httptest.NewRecorder()
		router.ServeHTTP(disallowedRec, disallowed)
		if got := disallowedRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("expected empty CORS header for disallowed origin, got %q", got)
		}
	})

	t.Run("OPTIONS preflight returns 204", func(t *testing.T) {
		t.Parallel()
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeLive, discardLogger())
		req := httptest.NewRequest(http.MethodOptions, "/api/recommendation", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
	})

	t.Run("GET /api/members returns members list", func(t *testing.T) {
		t.Parallel()
		svc := &mockEngine{
			membersRes: engine.MembersResult{
				Source:  engine.MemberSourceConfigFallback,
				Members: []engine.Member{{AccountID: "acc-1", DisplayName: "Alex"}},
			},
		}
		router := api.NewRouter(testConfig(), svc, "http://localhost:4321", config.JiraModeLive, discardLogger())
		req := httptest.NewRequest(http.MethodGet, "/api/members", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body engine.MembersResult
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if body.Source != engine.MemberSourceConfigFallback || len(body.Members) != 1 {
			t.Errorf("unexpected members body: %+v", body)
		}
	})

	t.Run("GET /api/recommendation rejects missing accountId", func(t *testing.T) {
		t.Parallel()
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeLive, discardLogger())
		req := httptest.NewRequest(http.MethodGet, "/api/recommendation", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		var env api.ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if env.Error.Code != "INVALID_PARAMETER" {
			t.Errorf("code = %q, want INVALID_PARAMETER", env.Error.Code)
		}
	})

	t.Run("GET /api/recommendation rejects malformed accountId", func(t *testing.T) {
		t.Parallel()
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeLive, discardLogger())
		req := httptest.NewRequest(http.MethodGet, `/api/recommendation?accountId=bad%22OR%201=1`, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("GET /api/recommendation maps Jira forbidden filter error to 403", func(t *testing.T) {
		t.Parallel()
		svc := &mockEngine{
			recErr: &jira.APIError{
				Kind:         jira.KindFilterForbidden,
				StatusCode:   403,
				FilterID:     10002,
				FilterName:   "Level 2 Support",
				Message:      "filter is private",
				JiraMessages: []string{"No permission"},
			},
		}
		router := api.NewRouter(testConfig(), svc, "http://localhost:4321", config.JiraModeLive, discardLogger())
		req := httptest.NewRequest(http.MethodGet, "/api/recommendation?accountId=5b10ac8d82e05b22cc7d4ef5", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		var env api.ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if env.Error.Code != string(jira.KindFilterForbidden) {
			t.Errorf("code = %q, want %q", env.Error.Code, jira.KindFilterForbidden)
		}
		if env.Error.Details["filter_name"] != "Level 2 Support" {
			t.Errorf("details = %+v, want filter_name", env.Error.Details)
		}
	})
}

func decodeJSONLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	rawLines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	out := make([]map[string]any, 0, len(rawLines))
	for _, line := range rawLines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid JSON log line %q: %v", line, err)
		}
		out = append(out, obj)
	}
	return out
}

func findLogByMessage(t *testing.T, logs []map[string]any, msg string) map[string]any {
	t.Helper()
	for _, entry := range logs {
		if entry["message"] == msg {
			return entry
		}
	}
	t.Fatalf("log message %q not found in %v", msg, logs)
	return nil
}

func assertNestedMap(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	val, ok := parent[key].(map[string]any)
	if !ok {
		t.Fatalf("expected object at key %q, got %T (%v)", key, parent[key], parent[key])
	}
	return val
}

func TestRouter_ECSLogging(t *testing.T) {
	t.Parallel()

	t.Run("request logging emits ECS fields and bytes", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{ServiceName: "drakspire-api"})
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeMock, logger)

		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("User-Agent", "ecs-test-agent/1.0")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		entry := findLogByMessage(t, decodeJSONLines(t, &buf), "http request")
		if entry["@timestamp"] == "" {
			t.Errorf("missing @timestamp: %v", entry)
		}
		if assertNestedMap(t, entry, "ecs")["version"] != logging.ECSVersion {
			t.Errorf("unexpected ecs: %v", entry["ecs"])
		}
		if assertNestedMap(t, entry, "service")["name"] != "drakspire-api" {
			t.Errorf("unexpected service: %v", entry["service"])
		}
		if assertNestedMap(t, entry, "log")["level"] != "info" {
			t.Errorf("unexpected log: %v", entry["log"])
		}

		ev := assertNestedMap(t, entry, "event")
		if ev["outcome"] != "success" || ev["action"] != "http_request" {
			t.Errorf("unexpected event: %v", ev)
		}
		if dur, ok := ev["duration"].(float64); !ok || dur < 0 {
			t.Errorf("event.duration = %v, want non-negative integer", ev["duration"])
		}

		httpObj := assertNestedMap(t, entry, "http")
		if assertNestedMap(t, httpObj, "request")["method"] != http.MethodGet {
			t.Errorf("unexpected http.request: %v", httpObj["request"])
		}
		respObj := assertNestedMap(t, httpObj, "response")
		if respObj["status_code"] != float64(http.StatusOK) {
			t.Errorf("http.response.status_code = %v, want 200", respObj["status_code"])
		}
		if respObj["bytes"] != float64(rec.Body.Len()) {
			t.Errorf("http.response.bytes = %v, want %d", respObj["bytes"], rec.Body.Len())
		}
		if assertNestedMap(t, entry, "url")["path"] != "/api/health" {
			t.Errorf("unexpected url: %v", entry["url"])
		}
		if assertNestedMap(t, entry, "client")["address"] != "127.0.0.1" {
			t.Errorf("unexpected client: %v", entry["client"])
		}
		if assertNestedMap(t, entry, "user_agent")["original"] != "ecs-test-agent/1.0" {
			t.Errorf("unexpected user_agent: %v", entry["user_agent"])
		}
	})

	t.Run("CORS rejection emits ECS warn with flat labels", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{})
		router := api.NewRouter(testConfig(), &mockEngine{}, "http://localhost:4321", config.JiraModeMock, logger)

		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		entry := findLogByMessage(t, decodeJSONLines(t, &buf), "cors origin rejected")
		if assertNestedMap(t, entry, "log")["level"] != "warn" {
			t.Errorf("unexpected log.level: %v", entry["log"])
		}
		ev := assertNestedMap(t, entry, "event")
		if ev["outcome"] != "failure" || ev["action"] != "cors_origin_rejected" {
			t.Errorf("unexpected event: %v", ev)
		}
		labels := assertNestedMap(t, entry, "labels")
		if labels["cors_origin"] != "https://evil.example" || labels["cors_allowed_origins"] != "http://localhost:4321" {
			t.Errorf("unexpected labels: %v", labels)
		}
	})

	t.Run("panic recovery emits ECS error object and stack_trace", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{})
		handler := api.WithRecovery(logger, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			panic("kaboom")
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		entry := findLogByMessage(t, decodeJSONLines(t, &buf), "panic recovered")
		errObj := assertNestedMap(t, entry, "error")
		if errObj["message"] != "kaboom" || errObj["type"] != "string" {
			t.Errorf("unexpected error object: %v", errObj)
		}
		if stack, ok := errObj["stack_trace"].(string); !ok || stack == "" {
			t.Errorf("expected non-empty error.stack_trace, got %v", errObj["stack_trace"])
		}
	})

	t.Run("jira api error emits ECS error code and string labels", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{})
		svc := &mockEngine{
			recErr: &jira.APIError{
				Kind:       jira.KindFilterForbidden,
				StatusCode: 403,
				FilterID:   10002,
				Message:    "filter is private",
			},
		}
		router := api.NewRouter(testConfig(), svc, "http://localhost:4321", config.JiraModeLive, logger)

		req := httptest.NewRequest(http.MethodGet, "/api/recommendation?accountId=acc-1", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		logs := decodeJSONLines(t, &buf)
		entry := findLogByMessage(t, logs, "jira api error")
		errObj := assertNestedMap(t, entry, "error")
		if errObj["code"] != string(jira.KindFilterForbidden) || errObj["type"] != "*jira.APIError" {
			t.Errorf("unexpected error object: %v", errObj)
		}
		labels := assertNestedMap(t, entry, "labels")
		if labels["jira_filter_id"] != "10002" || labels["jira_status_code"] != "403" {
			t.Errorf("unexpected labels: %v", labels)
		}
		reqEntry := findLogByMessage(t, logs, "http request")
		if assertNestedMap(t, reqEntry, "event")["outcome"] != "failure" {
			t.Errorf("expected failure outcome for 403, got %v", reqEntry["event"])
		}
	})
}

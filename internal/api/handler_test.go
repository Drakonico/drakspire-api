package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/drakonico/drakspire-api/internal/api"
	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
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

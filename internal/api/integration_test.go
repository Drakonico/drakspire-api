package api_test

import (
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
)

const integrationYAML = `
team:
  total_capacity_hours: 100
  quota_window:
    type: "weekly"
  jira_group_id: "00000000-0000-4000-8000-000000000001"
  members:
    - display_name: "Fallback Eng"
      account_id: "712020:fallback-0000"
jira:
  todo_statuses:
    - "To Do"
    - "Paused"
  in_progress_statuses:
    - "In Progress"
    - "In Review"
  done_statuses:
    - "Done"
  done_date_field: "resolutiondate"
  default_estimate_hours: 1.5
categories:
  bau:
    priority: 1
    name: "BAU"
    max_capacity_percent: 20
    filters:
      bau_filter:
        priority: 1
        name: "BAU Filter"
        jira_filter_id: 10001
  main:
    priority: 2
    name: "Main work"
    max_capacity_percent: null
    filters:
      main_filter:
        priority: 1
        name: "Main Filter"
        jira_filter_id: 10002
`

func newFakeJiraCloudServer(t *testing.T, expectedEmail, expectedToken string, handler func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/search" {
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"errorMessages":["The requested API has been removed. Please migrate to /rest/api/3/search/jql."]}`))
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != expectedEmail || pass != expectedToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorMessages":["Client must be authenticated to access this resource."]}`))
			return
		}
		handler(w, r)
	}))
}

func TestIntegration_DefaultCORS_AllowsLocalhostAnd127(t *testing.T) {
	t.Setenv("JIRA_MODE", "jira")
	t.Setenv("JIRA_BASE_URL", "https://example.atlassian.net")
	t.Setenv("JIRA_EMAIL", "svc@example.com")
	t.Setenv("JIRA_API_TOKEN", "tok-123")
	t.Setenv("CORS_ALLOWED_ORIGIN", "") // Explicitly unset to verify the default local origins

	env, err := config.LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv error: %v", err)
	}
	cfg, err := config.Parse(strings.NewReader(integrationYAML))
	if err != nil {
		t.Fatalf("Parse config error: %v", err)
	}

	router := api.NewRouter(cfg, &mockEngine{
		membersRes: engine.MembersResult{
			Source:  engine.MemberSourceJiraGroup,
			Members: []engine.Member{{AccountID: "712020:00000000-0000-4000-8000-000000000001", DisplayName: "Alex Rivera"}},
		},
	}, env.CORSAllowedOrigin, env.JiraMode, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, origin := range []string{"http://localhost:4321", "http://127.0.0.1:4321"} {
		req := httptest.NewRequest(http.MethodGet, "/api/members", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("origin %s: status = %d, want 200", origin, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
			t.Errorf("origin %s: Access-Control-Allow-Origin = %q, want %q", origin, got, origin)
		}
	}

	evilReq := httptest.NewRequest(http.MethodGet, "/api/members", nil)
	evilReq.Header.Set("Origin", "https://evil.example")
	evilRec := httptest.NewRecorder()
	router.ServeHTTP(evilRec, evilReq)
	if got := evilRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("disallowed origin leaked Access-Control-Allow-Origin = %q", got)
	}
}

func TestIntegration_LiveJiraCloudWireFlow(t *testing.T) {
	const (
		svcEmail  = "svc@serviceaccount.atlassian.com"
		svcToken  = "real-looking-token"
		accountID = "712020:00000000-0000-4000-8000-000000000001"
	)

	var fakeJira *httptest.Server
	fakeJira = newFakeJiraCloudServer(t, svcEmail, svcToken, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/api/3/group/member":
			if r.URL.Query().Get("groupId") != "00000000-0000-4000-8000-000000000001" {
				t.Errorf("unexpected groupId: %q", r.URL.Query().Get("groupId"))
			}
			if r.URL.Query().Get("startAt") == "0" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"startAt":    0,
					"maxResults": 50,
					"isLast":     false,
					"values": []map[string]any{
						{"accountId": "bot-app", "displayName": "Jira Bot", "accountType": "app", "active": true},
						{"accountId": accountID, "displayName": "Alex Rivera", "accountType": "atlassian", "active": true, "avatarUrls": map[string]string{"48x48": "https://avatar/alex.png"}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"startAt":    2,
				"maxResults": 50,
				"isLast":     true,
				"values": []map[string]any{
					{"accountId": "712020:inactive", "displayName": "Former Dev", "accountType": "atlassian", "active": false},
					{"accountId": "712020:teammate-1", "displayName": "Teammate", "accountType": "atlassian", "active": true},
				},
			})

		case "/rest/api/3/filter/10001":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"id":      "10001",
				"name":    "BAU Filter",
				"jql":     `project = BAU ORDER BY priority DESC, created ASC`,
				"viewUrl": fakeJira.URL + "/issues/?filter=10001",
			})

		case "/rest/api/3/filter/10002":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"id":      "10002",
				"name":    "Main Filter",
				"jql":     `project = MAIN ORDER BY rank ASC`,
				"viewUrl": fakeJira.URL + "/issues/?filter=10002",
			})

		case "/rest/api/3/search/jql":
			var req jira.SearchRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode search request: %v", err)
			}
			// Simulate real Jira Cloud v3 behavior: omitting fields returns only IDs.
			if len(req.Fields) == 0 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"issues": []map[string]string{{"id": "10001"}},
					"isLast": true,
				})
				return
			}

			switch {
			case strings.Contains(req.JQL, "assignee IS EMPTY") && strings.Contains(req.JQL, "filter = 10001 "):
				t.Errorf("must not query exhausted BAU category for candidates: %s", req.JQL)
				w.WriteHeader(http.StatusInternalServerError)
			case strings.Contains(req.JQL, "assignee IS EMPTY") && strings.Contains(req.JQL, "filter = 10002 "):
				if !strings.HasSuffix(req.JQL, "ORDER BY rank ASC") {
					t.Errorf("candidate JQL dropped filter ORDER BY: %s", req.JQL)
				}
				h4 := int64(4 * 3600)
				_ = json.NewEncoder(w).Encode(jira.SearchResponse{
					Issues: []jira.Issue{
						{Key: "MAIN-10", Fields: jira.IssueFields{Summary: "Primary task", Status: &jira.NamedField{Name: "To Do"}, Priority: &jira.NamedField{Name: "High"}, IssueType: &jira.NamedField{Name: "Story"}, Assignee: &jira.User{AccountID: accountID}, TimeOriginalEstimate: &h4}},
						{Key: "MAIN-11", Fields: jira.IssueFields{Summary: "Follow-up task", Status: &jira.NamedField{Name: "Paused"}, Priority: &jira.NamedField{Name: "Medium"}, IssueType: &jira.NamedField{Name: "Task"}, TimeOriginalEstimate: nil}},
					},
					IsLast: true,
				})
			case strings.Contains(req.JQL, `assignee = "`+accountID+`"`) && strings.Contains(req.JQL, "filter = 10001 "):
				_ = json.NewEncoder(w).Encode(jira.SearchResponse{
					Issues: []jira.Issue{
						{Key: "BAU-7", Fields: jira.IssueFields{Summary: "Active BAU item", Status: &jira.NamedField{Name: "In Progress"}, Priority: &jira.NamedField{Name: "High"}}},
					},
					IsLast: true,
				})
			case strings.Contains(req.JQL, `assignee = "`+accountID+`"`) && strings.Contains(req.JQL, "filter = 10002 "):
				_ = json.NewEncoder(w).Encode(jira.SearchResponse{
					Issues: []jira.Issue{
						{Key: "MAIN-3", Fields: jira.IssueFields{Summary: "Active Main item", Status: &jira.NamedField{Name: "In Review"}, Priority: &jira.NamedField{Name: "Medium"}}},
					},
					IsLast: true,
				})
			case strings.Contains(req.JQL, "OR (status IN") && strings.Contains(req.JQL, "filter = 10001 "):
				if !strings.Contains(req.JQL, "resolutiondate >= startOfWeek()") {
					t.Errorf("quota JQL missing window expression: %s", req.JQL)
				}
				hasTimeSpent := false
				for _, f := range req.Fields {
					if f == "timespent" {
						hasTimeSpent = true
						break
					}
				}
				if !hasTimeSpent {
					t.Errorf("quota search missing 'timespent' in fields: %+v", req.Fields)
				}
				// Multi-page cursor pagination: 12h + 10h = 22h (> 20h BAU cap).
				if req.NextPageToken == "" {
					h12 := int64(12 * 3600)
					s15 := int64(15 * 3600)
					_ = json.NewEncoder(w).Encode(jira.SearchResponse{
						Issues:        []jira.Issue{{Key: "BAU-1", Fields: jira.IssueFields{Summary: "Completed incident", Status: &jira.NamedField{Name: "Done"}, TimeOriginalEstimate: &h12, TimeSpent: &s15}}},
						NextPageToken: "page-2",
						IsLast:        false,
					})
					return
				}
				h10 := int64(10 * 3600)
				_ = json.NewEncoder(w).Encode(jira.SearchResponse{
					Issues: []jira.Issue{{Key: "BAU-2", Fields: jira.IssueFields{Summary: "Ongoing incident", Status: &jira.NamedField{Name: "In Progress"}, TimeOriginalEstimate: &h10}}},
					IsLast: true,
				})
			default:
				_ = json.NewEncoder(w).Encode(jira.SearchResponse{Issues: []jira.Issue{}, IsLast: true})
			}

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer fakeJira.Close()

	cfg, err := config.Parse(strings.NewReader(integrationYAML))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	client := jira.NewHTTPClient(fakeJira.URL, svcEmail, svcToken)
	svc := engine.New(cfg, fakeJira.URL, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	router := api.NewRouter(cfg, svc, "http://localhost:4321,http://127.0.0.1:4321", config.JiraModeLive, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. /api/members with real pagination + active/atlassian filtering
	mReq := httptest.NewRequest(http.MethodGet, "/api/members", nil)
	mReq.Header.Set("Origin", "http://127.0.0.1:4321")
	mRec := httptest.NewRecorder()
	router.ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("members status = %d, body = %s", mRec.Code, mRec.Body.String())
	}
	var members engine.MembersResult
	if err := json.Unmarshal(mRec.Body.Bytes(), &members); err != nil {
		t.Fatalf("decode members: %v", err)
	}
	if members.Source != engine.MemberSourceJiraGroup || len(members.Members) != 2 || members.Members[0].AccountID != accountID {
		t.Fatalf("unexpected members: %+v", members)
	}

	// 2. /api/recommendation end-to-end
	rReq := httptest.NewRequest(http.MethodGet, "/api/recommendation?accountId="+accountID, nil)
	rReq.Header.Set("Origin", "http://127.0.0.1:4321")
	rRec := httptest.NewRecorder()
	router.ServeHTTP(rRec, rReq)
	if rRec.Code != http.StatusOK {
		t.Fatalf("recommendation status = %d, body = %s", rRec.Code, rRec.Body.String())
	}
	if rRec.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:4321" {
		t.Errorf("missing CORS header on recommendation response")
	}

	var result engine.RecommendationResult
	if err := json.Unmarshal(rRec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode recommendation: %v", err)
	}
	if len(result.ActiveTasks) != 2 || result.ActiveTasks[0].CategoryID != "bau" || result.ActiveTasks[1].CategoryID != "main" {
		t.Errorf("unexpected active_tasks: %+v", result.ActiveTasks)
	}
	if result.Recommendation == nil || result.Recommendation.Key != "MAIN-10" || result.Recommendation.AssignmentStatus != engine.AssignmentAssignedToUser {
		t.Errorf("unexpected recommendation: %+v", result.Recommendation)
	}
	if len(result.UpcomingTasks) != 1 || result.UpcomingTasks[0].Key != "MAIN-11" || !result.UpcomingTasks[0].EstimateIsDefault || result.UpcomingTasks[0].EstimateHours != 1.5 {
		t.Errorf("unexpected upcoming_tasks: %+v", result.UpcomingTasks)
	}
	if result.CategoryEvaluations[0].Outcome != engine.OutcomeQuotaExhausted || *result.CategoryEvaluations[0].ConsumedHours != 22 {
		t.Errorf("expected paginated BAU quota 22h exhausted, got %+v", result.CategoryEvaluations[0])
	}
	quotaIssues := result.CategoryEvaluations[0].QuotaIssues
	if len(quotaIssues) != 2 ||
		quotaIssues[0].Key != "BAU-1" || quotaIssues[0].Status != "Done" || quotaIssues[0].StatusCategory != engine.StatusCategoryDone || quotaIssues[0].QuotaHours != 12 || quotaIssues[0].TimeSpentHours == nil || *quotaIssues[0].TimeSpentHours != 15 ||
		quotaIssues[1].Key != "BAU-2" || quotaIssues[1].Status != "In Progress" || quotaIssues[1].StatusCategory != engine.StatusCategoryInProgress || quotaIssues[1].QuotaHours != 10 || quotaIssues[1].TimeSpentHours != nil {
		t.Errorf("unexpected BAU quota_issues: %+v", quotaIssues)
	}
	if len(result.CategoryEvaluations[0].Filters) != 1 ||
		result.CategoryEvaluations[0].Filters[0].URL != fakeJira.URL+"/issues/?filter=10001" ||
		result.CategoryEvaluations[0].Filters[0].Priority != 1 ||
		result.CategoryEvaluations[0].Filters[0].Outcome != engine.FilterOutcomeNotEvaluated {
		t.Errorf("unexpected BAU filter link/outcome: %+v", result.CategoryEvaluations[0].Filters)
	}
	if len(result.CategoryEvaluations[1].Filters) != 1 ||
		result.CategoryEvaluations[1].Filters[0].Priority != 1 ||
		result.CategoryEvaluations[1].Filters[0].Outcome != engine.FilterOutcomeSelected {
		t.Errorf("unexpected main filter link/outcome: %+v", result.CategoryEvaluations[1].Filters)
	}
}

func TestIntegration_JiraErrorsPropagatedThroughAPI(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		path       string
		body       string
		wantHTTP   int
		wantCode   string
	}{
		{
			name:       "401 bad token maps to 502 JIRA_AUTH_FAILED",
			statusCode: http.StatusUnauthorized,
			path:       "/rest/api/3/filter/10001",
			body:       `{"errorMessages":["Unauthorized"]}`,
			wantHTTP:   http.StatusBadGateway,
			wantCode:   string(jira.KindAuthFailed),
		},
		{
			name:       "403 private filter maps to 403 JIRA_FILTER_FORBIDDEN",
			statusCode: http.StatusForbidden,
			path:       "/rest/api/3/filter/10001",
			body:       `{"errorMessages":["Filter is private"]}`,
			wantHTTP:   http.StatusForbidden,
			wantCode:   string(jira.KindFilterForbidden),
		},
		{
			name:       "400 unbounded search maps to 422 JIRA_INVALID_QUERY",
			statusCode: http.StatusBadRequest,
			path:       "/rest/api/3/search/jql",
			body:       `{"errorMessages":["Unbounded JQL queries are not allowed here."]}`,
			wantHTTP:   http.StatusUnprocessableEntity,
			wantCode:   string(jira.KindInvalidQuery),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeJira := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == tt.path {
					w.WriteHeader(tt.statusCode)
					_, _ = w.Write([]byte(tt.body))
					return
				}
				if r.URL.Path == "/rest/api/3/filter/10001" {
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "10001", "name": "BAU Filter", "jql": "project = BAU"})
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"issues":[],"isLast":true}`))
			}))
			defer fakeJira.Close()

			cfg, _ := config.Parse(strings.NewReader(integrationYAML))
			client := jira.NewHTTPClient(fakeJira.URL, "svc@example.com", "tok")
			svc := engine.New(cfg, fakeJira.URL, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
			router := api.NewRouter(cfg, svc, "http://localhost:4321", config.JiraModeLive, slog.New(slog.NewTextHandler(io.Discard, nil)))

			req := httptest.NewRequest(http.MethodGet, "/api/recommendation?accountId=712020:00000000-0000-4000-8000-000000000001", nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantHTTP {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tt.wantHTTP, rec.Body.String())
			}
			var env api.ErrorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode error envelope: %v", err)
			}
			if env.Error.Code != tt.wantCode {
				t.Errorf("code = %q, want %q", env.Error.Code, tt.wantCode)
			}
		})
	}
}

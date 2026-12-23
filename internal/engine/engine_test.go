package engine_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
)

type mockJiraClient struct {
	filters        map[int]jira.Filter
	filterErrs     map[int]error
	searchAllFunc  func(ctx context.Context, jql string, fields []string) ([]jira.Issue, error)
	searchJQLFunc  func(ctx context.Context, req jira.SearchRequest) (jira.SearchResponse, error)
	groupMembers   []jira.User
	groupMemberErr error
	recordedJQL    []string
}

func (m *mockJiraClient) GetFilter(_ context.Context, filterID int) (jira.Filter, error) {
	if err, ok := m.filterErrs[filterID]; ok {
		return jira.Filter{}, err
	}
	f, ok := m.filters[filterID]
	if !ok {
		return jira.Filter{}, &jira.APIError{Kind: jira.KindFilterNotFound, FilterID: filterID, Message: "not found"}
	}
	return f, nil
}

func (m *mockJiraClient) SearchJQL(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
	if len(req.Fields) == 0 {
		return jira.SearchResponse{}, &jira.APIError{
			Kind:    jira.KindInvalidQuery,
			Message: "mock assertion failed: SearchJQL must pass explicit fields for /rest/api/3/search/jql",
		}
	}
	m.recordedJQL = append(m.recordedJQL, req.JQL)
	if m.searchJQLFunc != nil {
		return m.searchJQLFunc(context.Background(), req)
	}
	return jira.SearchResponse{Issues: []jira.Issue{}, IsLast: true}, nil
}

func (m *mockJiraClient) SearchAllJQL(ctx context.Context, jql string, fields []string) ([]jira.Issue, error) {
	if len(fields) == 0 {
		return nil, &jira.APIError{
			Kind:    jira.KindInvalidQuery,
			Message: "mock assertion failed: SearchAllJQL must pass explicit fields for /rest/api/3/search/jql",
		}
	}
	m.recordedJQL = append(m.recordedJQL, jql)
	if m.searchAllFunc != nil {
		return m.searchAllFunc(ctx, jql, fields)
	}
	return []jira.Issue{}, nil
}

func (m *mockJiraClient) GetGroupMembers(_ context.Context, _ string) ([]jira.User, error) {
	if m.groupMemberErr != nil {
		return nil, m.groupMemberErr
	}
	return m.groupMembers, nil
}

func floatPtr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64     { return &v }

func makeIssue(key, summary, status, priority, issueType, assigneeID string, estSeconds *int64) jira.Issue {
	var assignee *jira.User
	if assigneeID != "" {
		assignee = &jira.User{AccountID: assigneeID}
	}
	return jira.Issue{
		Key: key,
		Fields: jira.IssueFields{
			Summary:              summary,
			Status:               &jira.NamedField{Name: status},
			Priority:             &jira.NamedField{Name: priority},
			IssueType:            &jira.NamedField{Name: issueType},
			Assignee:             assignee,
			TimeOriginalEstimate: estSeconds,
		},
	}
}

func baseConfig() *config.Config {
	return &config.Config{
		Team: config.TeamConfig{
			TotalCapacityHours: 100,
			QuotaWindow:        config.QuotaWindowConfig{Type: config.QuotaWindowWeekly},
			JiraGroupID:        "grp-1",
			Members: []config.MemberConfig{
				{DisplayName: "Fallback User", AccountID: "fallback-1"},
			},
		},
		Jira: config.JiraConfig{
			TodoStatuses:         []string{"To Do", "Ready for Dev"},
			InProgressStatuses:   []string{"In Progress", "In Review"},
			DoneStatuses:         []string{"Done", "Closed"},
			DoneDateField:        "resolutiondate",
			DefaultEstimateHours: 2.5,
		},
		Categories: map[string]config.CategoryConfig{
			"bau": {
				ID:                 "bau",
				Priority:           1,
				Name:               "Operations / BAU",
				MaxCapacityPercent: floatPtr(20), // limit = 20h
				Filters: map[string]config.FilterConfig{
					"critical_incidents": {ID: "critical_incidents", Priority: 1, Name: "Critical Incidents", JiraFilterID: 10001},
					"support":            {ID: "support", Priority: 2, Name: "Support", JiraFilterID: 10002},
				},
			},
			"projects": {
				ID:                 "projects",
				Priority:           2,
				Name:               "Initiatives & Projects",
				MaxCapacityPercent: nil,
				Filters: map[string]config.FilterConfig{
					"backlog": {ID: "backlog", Priority: 1, Name: "Backlog", JiraFilterID: 10010},
				},
			},
		},
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestQuotaWindowExpr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		win  config.QuotaWindowConfig
		want string
	}{
		{name: "weekly", win: config.QuotaWindowConfig{Type: config.QuotaWindowWeekly}, want: "startOfWeek()"},
		{name: "monthly", win: config.QuotaWindowConfig{Type: config.QuotaWindowMonthly}, want: "startOfMonth()"},
		{name: "rolling_days", win: config.QuotaWindowConfig{Type: config.QuotaWindowRollingDays, RollingDays: 14}, want: "-14d"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := engine.QuotaWindowExpr(tt.win); got != tt.want {
				t.Errorf("QuotaWindowExpr(%+v) = %q, want %q", tt.win, got, tt.want)
			}
		})
	}
}

func TestService_GetMembers_FallbackBehavior(t *testing.T) {
	t.Parallel()

	t.Run("returns Jira group members when available", func(t *testing.T) {
		t.Parallel()
		mock := &mockJiraClient{
			groupMembers: []jira.User{{AccountID: "u-1", DisplayName: "Alex", AvatarURL: "https://img/a.png"}},
		}
		svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.GetMembers(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Source != engine.MemberSourceJiraGroup || len(res.Members) != 1 || res.Members[0].AccountID != "u-1" {
			t.Errorf("unexpected result: %+v", res)
		}
	})

	t.Run("falls back to config members on permission error", func(t *testing.T) {
		t.Parallel()
		mock := &mockJiraClient{
			groupMemberErr: &jira.APIError{Kind: jira.KindFilterForbidden, StatusCode: 403, Message: "forbidden"},
		}
		svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.GetMembers(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Source != engine.MemberSourceConfigFallback || len(res.Members) != 1 || res.Members[0].AccountID != "fallback-1" {
			t.Errorf("unexpected fallback result: %+v", res)
		}
	})

	t.Run("falls back to config members when Jira group is empty", func(t *testing.T) {
		t.Parallel()
		mock := &mockJiraClient{groupMembers: []jira.User{}}
		svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.GetMembers(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Source != engine.MemberSourceConfigFallback || len(res.Members) != 1 {
			t.Errorf("unexpected fallback result: %+v", res)
		}
	})
}

func TestService_Recommend_SelectsFirstCategoryAndPreservesOrderBy(t *testing.T) {
	t.Parallel()

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			10001: {ID: 10001, Name: "Critical Incidents", OrderBy: "priority DESC, created ASC"},
			10002: {ID: 10002, Name: "Support", OrderBy: "created ASC"},
			10010: {ID: 10010, Name: "Backlog", OrderBy: "rank ASC"},
		},
		searchAllFunc: func(_ context.Context, jql string, _ []string) ([]jira.Issue, error) {
			if strings.Contains(jql, `assignee = "eng-1"`) {
				// Return duplicate OPS-99 across two filters to verify WIP deduplication.
				return []jira.Issue{
					makeIssue("OPS-99", "Active outage", "In Progress", "Highest", "Incident", "eng-1", int64Ptr(3600)),
				}, nil
			}
			if strings.HasPrefix(jql, "filter = 10001 ") {
				return []jira.Issue{
					makeIssue("OPS-1", "Done incident", "Done", "High", "Incident", "eng-2", int64Ptr(8*3600)),
				}, nil
			}
			if strings.HasPrefix(jql, "filter = 10002 ") {
				// Duplicate OPS-1 plus a nil-estimate task (uses default 2.5h).
				return []jira.Issue{
					makeIssue("OPS-1", "Done incident", "Done", "High", "Incident", "eng-2", int64Ptr(8*3600)),
					makeIssue("OPS-2", "Untimed ticket", "In Review", "Medium", "Task", "eng-2", nil),
				}, nil
			}
			return nil, nil
		},
		searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
			if strings.HasPrefix(req.JQL, "filter = 10001 ") {
				if !strings.HasSuffix(req.JQL, "ORDER BY priority DESC, created ASC") {
					t.Errorf("candidate JQL lost ORDER BY: %s", req.JQL)
				}
				return jira.SearchResponse{
					Issues: []jira.Issue{
						makeIssue("OPS-10", "Fix alert noise", "Ready for Dev", "High", "Bug", "eng-1", int64Ptr(0)),
					},
					IsLast: true,
				}, nil
			}
			return jira.SearchResponse{IsLast: true}, nil
		},
	}

	svc := engine.New(baseConfig(), "https://org.atlassian.net/", mock, discardLogger())
	res, err := svc.Recommend(context.Background(), "eng-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != engine.StatusRecommended {
		t.Fatalf("status = %q, want recommended", res.Status)
	}
	if len(res.ActiveTasks) != 1 || res.ActiveTasks[0].Key != "OPS-99" {
		t.Fatalf("expected 1 deduplicated active task OPS-99, got %+v", res.ActiveTasks)
	}
	if res.ActiveTasks[0].URL != "https://org.atlassian.net/browse/OPS-99" {
		t.Errorf("unexpected active task URL: %q", res.ActiveTasks[0].URL)
	}

	rec := res.Recommendation
	if rec == nil || rec.Key != "OPS-10" {
		t.Fatalf("expected recommendation OPS-10, got %+v", rec)
	}
	if rec.EstimateHours != 0 || rec.EstimateIsDefault {
		t.Errorf("explicit 0 estimate must not be replaced by default: hours=%v isDefault=%v", rec.EstimateHours, rec.EstimateIsDefault)
	}
	if rec.AssignmentStatus != engine.AssignmentAssignedToUser {
		t.Errorf("assignment_status = %q, want assigned_to_user", rec.AssignmentStatus)
	}
	if rec.CategoryID != "bau" || rec.FilterName != "Critical Incidents" {
		t.Errorf("unexpected recommendation origin: %+v", rec)
	}

	if len(res.CategoryEvaluations) != 2 {
		t.Fatalf("got %d evaluations, want 2", len(res.CategoryEvaluations))
	}
	bau := res.CategoryEvaluations[0]
	if bau.Outcome != engine.OutcomeSelected || bau.IsExhausted {
		t.Errorf("unexpected bau evaluation: %+v", bau)
	}
	// Deduplicated OPS-1 (8h) + OPS-2 nil->default (2.5h) = 10.5h.
	if bau.ConsumedHours == nil || *bau.ConsumedHours != 10.5 {
		t.Errorf("bau.ConsumedHours = %v, want 10.5", bau.ConsumedHours)
	}
	if bau.LimitHours == nil || *bau.LimitHours != 20 {
		t.Errorf("bau.LimitHours = %v, want 20", bau.LimitHours)
	}
	proj := res.CategoryEvaluations[1]
	if proj.Outcome != engine.OutcomeNotEvaluated || proj.ConsumedHours != nil {
		t.Errorf("unexpected projects evaluation: %+v", proj)
	}
}

func TestService_Recommend_QuotaExhaustedSkipsToNextCategory(t *testing.T) {
	t.Parallel()

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			10001: {ID: 10001, Name: "Critical Incidents"},
			10002: {ID: 10002, Name: "Support"},
			10010: {ID: 10010, Name: "Backlog", OrderBy: "rank ASC"},
		},
		searchAllFunc: func(_ context.Context, jql string, _ []string) ([]jira.Issue, error) {
			if strings.Contains(jql, `assignee = "eng-1"`) {
				return nil, nil
			}
			// Exactly equal to limit (20h) => exhausted.
			if strings.HasPrefix(jql, "filter = 10001 ") {
				return []jira.Issue{
					makeIssue("OPS-1", "Big incident", "In Progress", "High", "Incident", "eng-2", int64Ptr(20*3600)),
				}, nil
			}
			return nil, nil
		},
		searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
			if strings.HasPrefix(req.JQL, "filter = 10001 ") || strings.HasPrefix(req.JQL, "filter = 10002 ") {
				t.Errorf("must not query candidates in exhausted category: %s", req.JQL)
			}
			if strings.HasPrefix(req.JQL, "filter = 10010 ") {
				return jira.SearchResponse{
					Issues: []jira.Issue{
						makeIssue("DEV-123", "Implement idempotency", "To Do", "Medium", "Story", "", nil),
					},
					IsLast: true,
				}, nil
			}
			return jira.SearchResponse{IsLast: true}, nil
		},
	}

	svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
	res, err := svc.Recommend(context.Background(), "eng-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != engine.StatusRecommended || res.Recommendation == nil || res.Recommendation.Key != "DEV-123" {
		t.Fatalf("expected DEV-123 recommendation, got %+v", res)
	}
	if !res.Recommendation.EstimateIsDefault || res.Recommendation.EstimateHours != 2.5 {
		t.Errorf("expected default estimate 2.5h, got hours=%v isDefault=%v", res.Recommendation.EstimateHours, res.Recommendation.EstimateIsDefault)
	}
	if res.Recommendation.AssignmentStatus != engine.AssignmentUnassigned {
		t.Errorf("assignment_status = %q, want unassigned", res.Recommendation.AssignmentStatus)
	}
	if res.CategoryEvaluations[0].Outcome != engine.OutcomeQuotaExhausted || !res.CategoryEvaluations[0].IsExhausted {
		t.Errorf("expected bau quota_exhausted, got %+v", res.CategoryEvaluations[0])
	}
	if res.CategoryEvaluations[1].Outcome != engine.OutcomeSelected {
		t.Errorf("expected projects selected, got %+v", res.CategoryEvaluations[1])
	}
}

func TestService_Recommend_NoFallbackToExhaustedCategory(t *testing.T) {
	t.Parallel()

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			10001: {ID: 10001, Name: "Critical Incidents"},
			10002: {ID: 10002, Name: "Support"},
			10010: {ID: 10010, Name: "Backlog"},
		},
		searchAllFunc: func(_ context.Context, jql string, _ []string) ([]jira.Issue, error) {
			if strings.Contains(jql, `assignee = "eng-1"`) {
				return []jira.Issue{
					makeIssue("DEV-7", "Open PR", "In Review", "Medium", "Story", "eng-1", int64Ptr(3600)),
				}, nil
			}
			if strings.HasPrefix(jql, "filter = 10001 ") {
				return []jira.Issue{
					makeIssue("OPS-5", "Over quota", "Done", "High", "Incident", "eng-2", int64Ptr(25*3600)),
				}, nil
			}
			return nil, nil
		},
		searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
			if strings.HasPrefix(req.JQL, "filter = 10001 ") || strings.HasPrefix(req.JQL, "filter = 10002 ") {
				t.Errorf("must never fall back to exhausted category filter: %s", req.JQL)
			}
			return jira.SearchResponse{Issues: []jira.Issue{}, IsLast: true}, nil
		},
	}

	svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
	res, err := svc.Recommend(context.Background(), "eng-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != engine.StatusEmptyBacklog || res.Recommendation != nil {
		t.Fatalf("expected empty_backlog with nil recommendation, got %+v", res)
	}
	if len(res.ActiveTasks) != 1 || res.ActiveTasks[0].Key != "DEV-7" {
		t.Errorf("expected active tasks to still be returned, got %+v", res.ActiveTasks)
	}
	if res.CategoryEvaluations[0].Outcome != engine.OutcomeQuotaExhausted {
		t.Errorf("bau outcome = %q, want quota_exhausted", res.CategoryEvaluations[0].Outcome)
	}
	if res.CategoryEvaluations[1].Outcome != engine.OutcomeNoCandidates {
		t.Errorf("projects outcome = %q, want no_candidates", res.CategoryEvaluations[1].Outcome)
	}
}

func TestService_Recommend_FilterFallthroughWithinCategory(t *testing.T) {
	t.Parallel()

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			10001: {ID: 10001, Name: "Critical Incidents"},
			10002: {ID: 10002, Name: "Support", OrderBy: "created ASC"},
			10010: {ID: 10010, Name: "Backlog"},
		},
		searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
			if strings.HasPrefix(req.JQL, "filter = 10002 ") {
				return jira.SearchResponse{
					Issues: []jira.Issue{
						makeIssue("SUP-4", "Support ticket", "To Do", "Low", "Task", "", int64Ptr(3600)),
					},
					IsLast: true,
				}, nil
			}
			return jira.SearchResponse{IsLast: true}, nil
		},
	}

	svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
	res, err := svc.Recommend(context.Background(), "eng-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Recommendation == nil || res.Recommendation.Key != "SUP-4" || res.Recommendation.FilterName != "Support" {
		t.Fatalf("expected SUP-4 from Support filter, got %+v", res.Recommendation)
	}
}

func TestService_Recommend_PropagatesStructuredFilterError(t *testing.T) {
	t.Parallel()

	mock := &mockJiraClient{
		filterErrs: map[int]error{
			10001: &jira.APIError{
				Kind:       jira.KindFilterForbidden,
				StatusCode: 403,
				Message:    "private filter",
			},
		},
	}

	svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
	_, err := svc.Recommend(context.Background(), "eng-1")
	var apiErr *jira.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *jira.APIError, got %v", err)
	}
	if apiErr.FilterID != 10001 || apiErr.FilterName != "Critical Incidents" || apiErr.Kind != jira.KindFilterForbidden {
		t.Errorf("unexpected error metadata: %+v", apiErr)
	}
}

func TestService_Recommend_UpcomingTasksCapAndOrdering(t *testing.T) {
	t.Parallel()

	t.Run("caps upcoming tasks at 5 when a filter returns 7 candidates", func(t *testing.T) {
		t.Parallel()
		mock := &mockJiraClient{
			filters: map[int]jira.Filter{
				10001: {ID: 10001, Name: "Critical Incidents", OrderBy: "priority DESC"},
				10002: {ID: 10002, Name: "Support"},
				10010: {ID: 10010, Name: "Backlog"},
			},
			searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
				if strings.HasPrefix(req.JQL, "filter = 10001 ") {
					return jira.SearchResponse{
						Issues: []jira.Issue{
							makeIssue("T-1", "Task 1", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-2", "Task 2", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-3", "Task 3", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-4", "Task 4", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-5", "Task 5", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-6", "Task 6", "To Do", "High", "Task", "", int64Ptr(3600)),
							makeIssue("T-7", "Task 7", "To Do", "High", "Task", "", int64Ptr(3600)),
						},
						IsLast: true,
					}, nil
				}
				return jira.SearchResponse{IsLast: true}, nil
			},
		}

		svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.Recommend(context.Background(), "eng-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Recommendation == nil || res.Recommendation.Key != "T-1" {
			t.Fatalf("expected primary T-1, got %+v", res.Recommendation)
		}
		if len(res.UpcomingTasks) != engine.MaxUpcomingTasks {
			t.Fatalf("len(UpcomingTasks) = %d, want %d", len(res.UpcomingTasks), engine.MaxUpcomingTasks)
		}
		want := []string{"T-2", "T-3", "T-4", "T-5", "T-6"}
		for i, key := range want {
			if res.UpcomingTasks[i].Key != key {
				t.Errorf("UpcomingTasks[%d].Key = %q, want %q", i, res.UpcomingTasks[i].Key, key)
			}
		}
	})

	t.Run("fills across filters and eligible categories with deduplication", func(t *testing.T) {
		t.Parallel()
		mock := &mockJiraClient{
			filters: map[int]jira.Filter{
				10001: {ID: 10001, Name: "Critical Incidents"},
				10002: {ID: 10002, Name: "Support"},
				10010: {ID: 10010, Name: "Backlog"},
			},
			searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
				switch {
				case strings.HasPrefix(req.JQL, "filter = 10001 "):
					return jira.SearchResponse{
						Issues: []jira.Issue{
							makeIssue("OPS-1", "One", "To Do", "High", "Incident", "", int64Ptr(3600)),
						},
						IsLast: true,
					}, nil
				case strings.HasPrefix(req.JQL, "filter = 10002 "):
					return jira.SearchResponse{
						Issues: []jira.Issue{
							makeIssue("OPS-1", "Duplicate One", "To Do", "High", "Incident", "", int64Ptr(3600)),
							makeIssue("SUP-1", "Two", "To Do", "Medium", "Task", "", int64Ptr(3600)),
						},
						IsLast: true,
					}, nil
				case strings.HasPrefix(req.JQL, "filter = 10010 "):
					return jira.SearchResponse{
						Issues: []jira.Issue{
							makeIssue("DEV-1", "Three", "To Do", "Medium", "Story", "", int64Ptr(3600)),
							makeIssue("SUP-1", "Duplicate Two", "To Do", "Medium", "Task", "", int64Ptr(3600)),
							makeIssue("DEV-2", "Four", "To Do", "Low", "Story", "", int64Ptr(3600)),
						},
						IsLast: true,
					}, nil
				default:
					return jira.SearchResponse{IsLast: true}, nil
				}
			},
		}

		svc := engine.New(baseConfig(), "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.Recommend(context.Background(), "eng-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Recommendation == nil || res.Recommendation.Key != "OPS-1" {
			t.Fatalf("expected primary OPS-1, got %+v", res.Recommendation)
		}
		want := []string{"SUP-1", "DEV-1", "DEV-2"}
		if len(res.UpcomingTasks) != len(want) {
			t.Fatalf("got %d upcoming tasks, want %d: %+v", len(res.UpcomingTasks), len(want), res.UpcomingTasks)
		}
		for i, key := range want {
			if res.UpcomingTasks[i].Key != key {
				t.Errorf("UpcomingTasks[%d].Key = %q, want %q", i, res.UpcomingTasks[i].Key, key)
			}
		}
		// Primary decision transparency stays "not_evaluated" for later categories.
		if res.CategoryEvaluations[1].Outcome != engine.OutcomeNotEvaluated {
			t.Errorf("projects outcome = %q, want not_evaluated", res.CategoryEvaluations[1].Outcome)
		}
	})

	t.Run("skips exhausted subsequent category when filling upcoming tasks", func(t *testing.T) {
		t.Parallel()
		cfg := baseConfig()
		cfg.Categories = map[string]config.CategoryConfig{
			"cat-1": {
				ID:                 "cat-1",
				Priority:           1,
				Name:               "First",
				MaxCapacityPercent: nil,
				Filters:            map[string]config.FilterConfig{"f1": {ID: "f1", Priority: 1, Name: "F1", JiraFilterID: 1}},
			},
			"cat-2": {
				ID:                 "cat-2",
				Priority:           2,
				Name:               "Second (Exhausted)",
				MaxCapacityPercent: floatPtr(10), // 10h
				Filters:            map[string]config.FilterConfig{"f2": {ID: "f2", Priority: 1, Name: "F2", JiraFilterID: 2}},
			},
			"cat-3": {
				ID:                 "cat-3",
				Priority:           3,
				Name:               "Third",
				MaxCapacityPercent: nil,
				Filters:            map[string]config.FilterConfig{"f3": {ID: "f3", Priority: 1, Name: "F3", JiraFilterID: 3}},
			},
		}

		mock := &mockJiraClient{
			filters: map[int]jira.Filter{
				1: {ID: 1, Name: "F1"},
				2: {ID: 2, Name: "F2"},
				3: {ID: 3, Name: "F3"},
			},
			searchAllFunc: func(_ context.Context, jql string, _ []string) ([]jira.Issue, error) {
				if strings.HasPrefix(jql, "filter = 2 ") && strings.Contains(jql, "OR (status IN") {
					return []jira.Issue{
						makeIssue("EXH-9", "Over cap", "Done", "High", "Task", "eng-2", int64Ptr(12*3600)),
					}, nil
				}
				return nil, nil
			},
			searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
				switch {
				case strings.HasPrefix(req.JQL, "filter = 1 "):
					return jira.SearchResponse{
						Issues: []jira.Issue{makeIssue("A-1", "Primary", "To Do", "High", "Task", "", int64Ptr(3600))},
						IsLast: true,
					}, nil
				case strings.HasPrefix(req.JQL, "filter = 2 "):
					t.Errorf("must not pull upcoming tasks from quota-exhausted category: %s", req.JQL)
					return jira.SearchResponse{IsLast: true}, nil
				case strings.HasPrefix(req.JQL, "filter = 3 "):
					return jira.SearchResponse{
						Issues: []jira.Issue{makeIssue("C-1", "From third", "To Do", "Medium", "Task", "", int64Ptr(3600))},
						IsLast: true,
					}, nil
				default:
					return jira.SearchResponse{IsLast: true}, nil
				}
			},
		}

		svc := engine.New(cfg, "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.Recommend(context.Background(), "eng-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.UpcomingTasks) != 1 || res.UpcomingTasks[0].Key != "C-1" {
			t.Fatalf("expected upcoming [C-1], got %+v", res.UpcomingTasks)
		}
	})
}

func TestService_Recommend_WIPCheckedAcrossAllCategories(t *testing.T) {
	t.Parallel()

	cfg := baseConfig()
	cfg.Categories = map[string]config.CategoryConfig{
		"later": {
			ID:                 "later",
			Priority:           3,
			Name:               "Later Category",
			MaxCapacityPercent: nil,
			Filters:            map[string]config.FilterConfig{"later_filter": {ID: "later_filter", Priority: 1, Name: "Later Filter", JiraFilterID: 300}},
		},
		"exhausted": {
			ID:                 "exhausted",
			Priority:           1,
			Name:               "Exhausted Category",
			MaxCapacityPercent: floatPtr(10), // 10h
			Filters:            map[string]config.FilterConfig{"exhausted_filter": {ID: "exhausted_filter", Priority: 1, Name: "Exhausted Filter", JiraFilterID: 100}},
		},
		"selected": {
			ID:                 "selected",
			Priority:           2,
			Name:               "Selected Category",
			MaxCapacityPercent: nil,
			Filters:            map[string]config.FilterConfig{"selected_filter": {ID: "selected_filter", Priority: 1, Name: "Selected Filter", JiraFilterID: 200}},
		},
	}

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			100: {ID: 100, Name: "Exhausted Filter"},
			200: {ID: 200, Name: "Selected Filter"},
			300: {ID: 300, Name: "Later Filter"},
		},
		searchAllFunc: func(_ context.Context, jql string, _ []string) ([]jira.Issue, error) {
			if strings.Contains(jql, `assignee = "eng-1"`) {
				switch {
				case strings.HasPrefix(jql, "filter = 100 "):
					return []jira.Issue{makeIssue("EXH-1", "Open in exhausted", "In Progress", "High", "Incident", "eng-1", int64Ptr(3600))}, nil
				case strings.HasPrefix(jql, "filter = 200 "):
					return []jira.Issue{makeIssue("SEL-1", "Open in selected", "In Review", "Medium", "Story", "eng-1", int64Ptr(3600))}, nil
				case strings.HasPrefix(jql, "filter = 300 "):
					return []jira.Issue{makeIssue("LATER-1", "Open in not evaluated", "In Progress", "Low", "Task", "eng-1", int64Ptr(3600))}, nil
				}
			}
			if strings.HasPrefix(jql, "filter = 100 ") && strings.Contains(jql, "OR (status IN") {
				return []jira.Issue{makeIssue("EXH-9", "Over quota", "Done", "High", "Incident", "eng-2", int64Ptr(12*3600))}, nil
			}
			return nil, nil
		},
		searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
			if strings.HasPrefix(req.JQL, "filter = 200 ") {
				return jira.SearchResponse{
					Issues: []jira.Issue{makeIssue("SEL-2", "Recommended", "To Do", "High", "Story", "", int64Ptr(3600))},
					IsLast: true,
				}, nil
			}
			return jira.SearchResponse{IsLast: true}, nil
		},
	}

	svc := engine.New(cfg, "https://org.atlassian.net", mock, discardLogger())
	res, err := svc.Recommend(context.Background(), "eng-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Recommendation == nil || res.Recommendation.Key != "SEL-2" {
		t.Fatalf("expected recommendation SEL-2, got %+v", res.Recommendation)
	}
	if len(res.ActiveTasks) != 3 {
		t.Fatalf("got %d active tasks, want 3 across all categories: %+v", len(res.ActiveTasks), res.ActiveTasks)
	}

	wantTasks := []struct {
		key          string
		categoryID   string
		categoryName string
		filterName   string
	}{
		{"EXH-1", "exhausted", "Exhausted Category", "Exhausted Filter"},
		{"SEL-1", "selected", "Selected Category", "Selected Filter"},
		{"LATER-1", "later", "Later Category", "Later Filter"},
	}
	for i, w := range wantTasks {
		got := res.ActiveTasks[i]
		if got.Key != w.key || got.CategoryID != w.categoryID || got.CategoryName != w.categoryName || got.FilterName != w.filterName {
			t.Errorf("ActiveTasks[%d] = %+v, want %+v", i, got, w)
		}
	}

	if res.CategoryEvaluations[0].Outcome != engine.OutcomeQuotaExhausted || res.CategoryEvaluations[0].Priority != 1 {
		t.Errorf("eval[0] = %+v, want quota_exhausted priority 1", res.CategoryEvaluations[0])
	}
	if res.CategoryEvaluations[1].Outcome != engine.OutcomeSelected || res.CategoryEvaluations[1].Priority != 2 {
		t.Errorf("eval[1] = %+v, want selected priority 2", res.CategoryEvaluations[1])
	}
	if res.CategoryEvaluations[2].Outcome != engine.OutcomeNotEvaluated || res.CategoryEvaluations[2].Priority != 3 {
		t.Errorf("eval[2] = %+v, want not_evaluated priority 3", res.CategoryEvaluations[2])
	}
}

func TestService_WithMockClient_EndToEnd(t *testing.T) {
	t.Parallel()

	cfg, err := config.LoadFile("../../config.example.yaml")
	if err != nil {
		t.Fatalf("load config.example.yaml: %v", err)
	}

	svc := engine.New(cfg, "https://mock-jira.example.atlassian.net", jira.NewMockClient(), discardLogger())

	members, err := svc.GetMembers(context.Background())
	if err != nil {
		t.Fatalf("GetMembers error: %v", err)
	}
	if members.Source != engine.MemberSourceJiraGroup || len(members.Members) != 3 {
		t.Fatalf("unexpected mock members: %+v", members)
	}

	// Alex: 2 deduplicated WIP tasks (OPS-104 in BAU + DEV-209 in Projects),
	// BAU quota exhausted (34h / 32h), DEV-312 assigned to user (4h), 5 upcoming (capped from 7).
	alex, err := svc.Recommend(context.Background(), "mock-eng-alex")
	if err != nil {
		t.Fatalf("Recommend(alex) error: %v", err)
	}
	if alex.Status != engine.StatusRecommended || alex.Recommendation == nil || alex.Recommendation.Key != "DEV-312" {
		t.Fatalf("unexpected alex recommendation: %+v", alex)
	}
	if len(alex.UpcomingTasks) != 5 {
		t.Fatalf("alex UpcomingTasks = %d, want 5", len(alex.UpcomingTasks))
	}
	if alex.UpcomingTasks[0].Key != "DEV-315" || alex.UpcomingTasks[4].Key != "DEV-329" {
		t.Errorf("unexpected alex upcoming range: first=%q last=%q", alex.UpcomingTasks[0].Key, alex.UpcomingTasks[4].Key)
	}
	for _, task := range alex.UpcomingTasks {
		if task.Key == "DEV-334" {
			t.Errorf("DEV-334 should be excluded by 5-item cap")
		}
	}
	if len(alex.ActiveTasks) != 2 {
		t.Fatalf("alex ActiveTasks = %d, want 2 (OPS-104 deduplicated + DEV-209)", len(alex.ActiveTasks))
	}
	if alex.ActiveTasks[0].CategoryID != "bau" || alex.ActiveTasks[1].CategoryID != "projects" {
		t.Errorf("unexpected alex ActiveTasks categories: %+v", alex.ActiveTasks)
	}
	if alex.Recommendation.AssignmentStatus != engine.AssignmentAssignedToUser || alex.Recommendation.EstimateHours != 4 {
		t.Errorf("unexpected alex assignment/estimate: %+v", alex.Recommendation)
	}
	if alex.CategoryEvaluations[0].Outcome != engine.OutcomeQuotaExhausted || *alex.CategoryEvaluations[0].ConsumedHours != 34 || alex.CategoryEvaluations[0].Priority != 1 {
		t.Errorf("unexpected alex BAU quota evaluation: %+v", alex.CategoryEvaluations[0])
	}
	if len(alex.CategoryEvaluations[0].Filters) != 2 ||
		alex.CategoryEvaluations[0].Filters[0].JiraFilterID != 10001 ||
		alex.CategoryEvaluations[0].Filters[0].Priority != 1 ||
		alex.CategoryEvaluations[0].Filters[0].Outcome != engine.FilterOutcomeNotEvaluated ||
		alex.CategoryEvaluations[0].Filters[0].URL != "https://mock-jira.example.atlassian.net/issues/?filter=10001" ||
		alex.CategoryEvaluations[0].Filters[1].JiraFilterID != 10002 ||
		alex.CategoryEvaluations[0].Filters[1].Priority != 2 ||
		alex.CategoryEvaluations[0].Filters[1].Outcome != engine.FilterOutcomeNotEvaluated ||
		alex.CategoryEvaluations[0].Filters[1].URL != "https://mock-jira.example.atlassian.net/issues/?filter=10002" {
		t.Errorf("unexpected alex BAU filter links: %+v", alex.CategoryEvaluations[0].Filters)
	}
	if alex.CategoryEvaluations[1].Priority != 2 {
		t.Errorf("expected projects priority 2, got %+v", alex.CategoryEvaluations[1])
	}
	if len(alex.CategoryEvaluations[1].Filters) != 1 ||
		alex.CategoryEvaluations[1].Filters[0].JiraFilterID != 10010 ||
		alex.CategoryEvaluations[1].Filters[0].Priority != 1 ||
		alex.CategoryEvaluations[1].Filters[0].Outcome != engine.FilterOutcomeSelected ||
		alex.CategoryEvaluations[1].Filters[0].URL != "https://mock-jira.example.atlassian.net/issues/?filter=10010" {
		t.Errorf("unexpected alex projects filter links: %+v", alex.CategoryEvaluations[1].Filters)
	}

	// Sam: 1 WIP task (DEV-215), DEV-315 unassigned (DEV-312 is assigned to Alex so filtered out by JQL), 4 upcoming.
	sam, err := svc.Recommend(context.Background(), "mock-eng-sam")
	if err != nil {
		t.Fatalf("Recommend(sam) error: %v", err)
	}
	if sam.Recommendation == nil || sam.Recommendation.Key != "DEV-315" || sam.Recommendation.AssignmentStatus != engine.AssignmentUnassigned {
		t.Errorf("unexpected sam recommendation: %+v", sam.Recommendation)
	}
	if len(sam.UpcomingTasks) != 4 || sam.UpcomingTasks[0].Key != "DEV-318" || !sam.UpcomingTasks[0].EstimateIsDefault {
		t.Errorf("unexpected sam UpcomingTasks: %+v", sam.UpcomingTasks)
	}
	if len(sam.ActiveTasks) != 1 || sam.ActiveTasks[0].Key != "DEV-215" {
		t.Errorf("unexpected sam ActiveTasks: %+v", sam.ActiveTasks)
	}

	// Jordan: 0 WIP tasks, DEV-315 unassigned, 4 upcoming.
	jordan, err := svc.Recommend(context.Background(), "mock-eng-jordan")
	if err != nil {
		t.Fatalf("Recommend(jordan) error: %v", err)
	}
	if len(jordan.ActiveTasks) != 0 || jordan.Recommendation == nil || jordan.Recommendation.Key != "DEV-315" {
		t.Errorf("unexpected jordan result: %+v", jordan)
	}
	if len(jordan.UpcomingTasks) != 4 {
		t.Errorf("jordan UpcomingTasks = %d, want 4", len(jordan.UpcomingTasks))
	}

	// Raising BAU quota genuinely changes the evaluated result (no canned outputs):
	// 50% of 160h = 80h (> 34h consumed) => BAU selected, recommends OPS-118 first!
	raisedCfg, err := config.LoadFile("../../config.example.yaml")
	if err != nil {
		t.Fatalf("reload config.example.yaml: %v", err)
	}
	bau := raisedCfg.Categories["bau"]
	bau.MaxCapacityPercent = floatPtr(50)
	raisedCfg.Categories["bau"] = bau
	raisedSvc := engine.New(raisedCfg, "https://mock-jira.example.atlassian.net", jira.NewMockClient(), discardLogger())

	raisedRes, err := raisedSvc.Recommend(context.Background(), "mock-eng-jordan")
	if err != nil {
		t.Fatalf("Recommend(raised BAU) error: %v", err)
	}
	if raisedRes.Recommendation == nil || raisedRes.Recommendation.Key != "OPS-118" {
		t.Errorf("expected OPS-118 when BAU quota is raised above 34h, got %+v", raisedRes.Recommendation)
	}
	if raisedRes.CategoryEvaluations[0].Outcome != engine.OutcomeSelected {
		t.Errorf("expected BAU outcome selected, got %+v", raisedRes.CategoryEvaluations[0])
	}
}

func TestService_Recommend_FilterPriorityOrderWithinCategory(t *testing.T) {
	t.Parallel()

	t.Run("picks from highest-priority filter regardless of map key order", func(t *testing.T) {
		t.Parallel()
		cfg := baseConfig()
		cfg.Categories = map[string]config.CategoryConfig{
			"bau": {
				ID:                 "bau",
				Priority:           1,
				Name:               "BAU",
				MaxCapacityPercent: nil,
				Filters: map[string]config.FilterConfig{
					"alpha_support":  {ID: "alpha_support", Name: "Lower Priority Support", JiraFilterID: 202, Priority: 2},
					"zeta_incidents": {ID: "zeta_incidents", Name: "Higher Priority Incidents", JiraFilterID: 101, Priority: 1},
				},
			},
		}

		mock := &mockJiraClient{
			filters: map[int]jira.Filter{
				101: {ID: 101, Name: "Higher Priority Incidents"},
				202: {ID: 202, Name: "Lower Priority Support"},
			},
			searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
				if strings.HasPrefix(req.JQL, "filter = 101 ") {
					return jira.SearchResponse{
						Issues: []jira.Issue{makeIssue("INC-1", "Outage", "To Do", "Highest", "Incident", "", int64Ptr(3600))},
						IsLast: true,
					}, nil
				}
				if strings.HasPrefix(req.JQL, "filter = 202 ") {
					return jira.SearchResponse{
						Issues: []jira.Issue{makeIssue("SUP-1", "Ticket", "To Do", "Medium", "Task", "", int64Ptr(3600))},
						IsLast: true,
					}, nil
				}
				return jira.SearchResponse{IsLast: true}, nil
			},
		}

		svc := engine.New(cfg, "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.Recommend(context.Background(), "eng-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Recommendation == nil || res.Recommendation.Key != "INC-1" || res.Recommendation.FilterName != "Higher Priority Incidents" {
			t.Fatalf("expected INC-1 from priority-1 filter, got %+v", res.Recommendation)
		}
		if len(res.UpcomingTasks) != 1 || res.UpcomingTasks[0].Key != "SUP-1" {
			t.Errorf("expected SUP-1 queued next from priority-2 filter, got %+v", res.UpcomingTasks)
		}
		filters := res.CategoryEvaluations[0].Filters
		if len(filters) != 2 {
			t.Fatalf("expected 2 filter evaluations, got %+v", filters)
		}
		if filters[0].JiraFilterID != 101 || filters[0].Priority != 1 || filters[0].Outcome != engine.FilterOutcomeSelected {
			t.Errorf("filters[0] = %+v, want P1 (101) selected", filters[0])
		}
		if filters[1].JiraFilterID != 202 || filters[1].Priority != 2 || filters[1].Outcome != engine.FilterOutcomeNotEvaluated {
			t.Errorf("filters[1] = %+v, want P2 (202) not_evaluated", filters[1])
		}
	})

	t.Run("falls through from empty P1 filter to P2 filter and marks outcomes", func(t *testing.T) {
		t.Parallel()
		cfg := baseConfig()
		cfg.Categories = map[string]config.CategoryConfig{
			"bau": {
				ID:                 "bau",
				Priority:           1,
				Name:               "BAU",
				MaxCapacityPercent: nil,
				Filters: map[string]config.FilterConfig{
					"alpha_support":  {ID: "alpha_support", Name: "Lower Priority Support", JiraFilterID: 202, Priority: 2},
					"zeta_incidents": {ID: "zeta_incidents", Name: "Higher Priority Incidents", JiraFilterID: 101, Priority: 1},
				},
			},
		}

		mock := &mockJiraClient{
			filters: map[int]jira.Filter{
				101: {ID: 101, Name: "Higher Priority Incidents"},
				202: {ID: 202, Name: "Lower Priority Support"},
			},
			searchJQLFunc: func(_ context.Context, req jira.SearchRequest) (jira.SearchResponse, error) {
				if strings.HasPrefix(req.JQL, "filter = 202 ") {
					return jira.SearchResponse{
						Issues: []jira.Issue{makeIssue("SUP-9", "Support task", "To Do", "Medium", "Task", "", int64Ptr(3600))},
						IsLast: true,
					}, nil
				}
				return jira.SearchResponse{IsLast: true}, nil
			},
		}

		svc := engine.New(cfg, "https://org.atlassian.net", mock, discardLogger())
		res, err := svc.Recommend(context.Background(), "eng-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Recommendation == nil || res.Recommendation.Key != "SUP-9" {
			t.Fatalf("expected SUP-9 from P2 filter, got %+v", res.Recommendation)
		}
		filters := res.CategoryEvaluations[0].Filters
		if filters[0].JiraFilterID != 101 || filters[0].Outcome != engine.FilterOutcomeNoCandidates {
			t.Errorf("filters[0] = %+v, want P1 (101) no_candidates", filters[0])
		}
		if filters[1].JiraFilterID != 202 || filters[1].Outcome != engine.FilterOutcomeSelected {
			t.Errorf("filters[1] = %+v, want P2 (202) selected", filters[1])
		}
	})
}

func TestEvaluateCategoryQuota_IssueBreakdownDeduplicatedAndSorted(t *testing.T) {
	cfg := baseConfig()
	bau := cfg.Categories["bau"]
	spent16h30 := int64(16*3600 + 1800)
	spent3h := int64(3 * 3600)

	mock := &mockJiraClient{
		filters: map[int]jira.Filter{
			10001: {ID: 10001, Name: "Critical Incidents"},
			10002: {ID: 10002, Name: "Level 2 Support"},
		},
		searchAllFunc: func(_ context.Context, jql string, fields []string) ([]jira.Issue, error) {
			hasTimeSpent := false
			for _, f := range fields {
				if f == "timespent" {
					hasTimeSpent = true
					break
				}
			}
			if !hasTimeSpent {
				t.Errorf("quota search missing 'timespent' in fields: %+v", fields)
			}
			if strings.HasPrefix(jql, "filter = 10001 ") {
				i1 := makeIssue("OPS-1", "Shared incident", "In Progress", "Highest", "Incident", "eng-1", int64Ptr(8*3600))
				i1.Fields.TimeSpent = &spent3h
				i2 := makeIssue("OPS-2", "Big incident", "Done", "High", "Incident", "eng-1", int64Ptr(14*3600))
				i2.Fields.TimeSpent = &spent16h30
				return []jira.Issue{i1, i2}, nil
			}
			if strings.HasPrefix(jql, "filter = 10002 ") {
				// Duplicate OPS-1 must be deduplicated, OPS-3 has nil estimate (default 2.5h) and nil timespent.
				dup := makeIssue("OPS-1", "Shared incident", "In Progress", "Highest", "Incident", "eng-1", int64Ptr(8*3600))
				i3 := makeIssue("OPS-3", "Unestimated support", "Done", "Low", "Task", "eng-2", nil)
				return []jira.Issue{dup, i3}, nil
			}
			return nil, nil
		},
	}

	svc := engine.New(cfg, "https://org.atlassian.net", mock, discardLogger())
	metrics, err := svc.EvaluateCategoryQuota(context.Background(), bau)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(metrics.Issues) != 3 {
		t.Fatalf("got %d quota issues, want 3: %+v", len(metrics.Issues), metrics.Issues)
	}

	// Sorted by QuotaHours desc, Key asc: OPS-2 (14h), OPS-1 (8h), OPS-3 (2.5h default)
	got0 := metrics.Issues[0]
	if got0.Key != "OPS-2" || got0.QuotaHours != 14 || got0.EstimateIsDefault || got0.Status != "Done" || got0.StatusCategory != engine.StatusCategoryDone || got0.FilterName != "Critical Incidents" || got0.URL != "https://org.atlassian.net/browse/OPS-2" || got0.TimeSpentHours == nil || *got0.TimeSpentHours != 16.5 {
		t.Errorf("unexpected metrics.Issues[0]: %+v", got0)
	}
	got1 := metrics.Issues[1]
	if got1.Key != "OPS-1" || got1.QuotaHours != 8 || got1.StatusCategory != engine.StatusCategoryInProgress || got1.TimeSpentHours == nil || *got1.TimeSpentHours != 3 {
		t.Errorf("unexpected metrics.Issues[1]: %+v", got1)
	}
	got2 := metrics.Issues[2]
	if got2.Key != "OPS-3" || got2.QuotaHours != 2.5 || !got2.EstimateIsDefault || got2.StatusCategory != engine.StatusCategoryDone || got2.FilterName != "Support" || got2.TimeSpentHours != nil {
		t.Errorf("unexpected metrics.Issues[2]: %+v", got2)
	}
}

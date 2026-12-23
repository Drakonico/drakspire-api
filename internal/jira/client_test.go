package jira_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/drakonico/drakspire-api/internal/jira"
)

func TestExtractOrderBy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		jql  string
		want string
	}{
		{
			name: "no order by clause",
			jql:  `project = ENG AND status != Archived`,
			want: "",
		},
		{
			name: "single field order by",
			jql:  `project = ENG ORDER BY rank ASC`,
			want: "rank ASC",
		},
		{
			name: "multiple fields lowercase mixed spacing",
			jql:  `project = ENG order   by priority DESC, created ASC`,
			want: "priority DESC, created ASC",
		},
		{
			name: "ignores ORDER BY inside double quotes",
			jql:  `project = ENG AND summary ~ "ORDER BY priority DESC"`,
			want: "",
		},
		{
			name: "ignores ORDER BY inside single quotes and captures real clause",
			jql:  `project = ENG AND summary ~ 'ORDER BY created' ORDER BY updated DESC`,
			want: "updated DESC",
		},
		{
			name: "ignores escaped quote inside literal",
			jql:  `project = ENG AND summary ~ "foo \"ORDER BY bar\"" ORDER BY key ASC`,
			want: "key ASC",
		},
		{
			name: "ignores ORDER BY inside parentheses",
			jql:  `project = ENG AND (status = "To Do" OR summary ~ "ORDER BY x") ORDER BY priority DESC`,
			want: "priority DESC",
		},
		{
			name: "does not match partial identifier words",
			jql:  `project = ENG AND reorder by x = 1`,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := jira.ExtractOrderBy(tt.jql); got != tt.want {
				t.Errorf("ExtractOrderBy(%q) = %q, want %q", tt.jql, got, tt.want)
			}
		})
	}
}

func TestHTTPClient_GetFilter_CacheAndOrderBy(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/rest/api/3/filter/10001" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "svc@example.com" || pass != "tok" {
			t.Errorf("unexpected basic auth: ok=%v user=%q", ok, user)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id":   "10001",
			"name": "Critical Incidents",
			"jql":  `project = OPS ORDER BY priority DESC, created ASC`,
		})
	}))
	defer srv.Close()

	client := jira.NewHTTPClient(srv.URL, "svc@example.com", "tok", jira.WithCacheTTL(time.Minute))

	first, err := client.GetFilter(context.Background(), 10001)
	if err != nil {
		t.Fatalf("first GetFilter error: %v", err)
	}
	second, err := client.GetFilter(context.Background(), 10001)
	if err != nil {
		t.Fatalf("second GetFilter error: %v", err)
	}

	if calls.Load() != 1 {
		t.Errorf("expected 1 HTTP call due to cache, got %d", calls.Load())
	}
	if first.OrderBy != "priority DESC, created ASC" || second.OrderBy != first.OrderBy {
		t.Errorf("unexpected OrderBy: first=%q second=%q", first.OrderBy, second.OrderBy)
	}
}

func TestHTTPClient_GetFilter_ErrorMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantKind   jira.ErrorKind
	}{
		{
			name:       "401 maps to KindAuthFailed",
			statusCode: http.StatusUnauthorized,
			body:       `{"errorMessages":["Unauthorized"]}`,
			wantKind:   jira.KindAuthFailed,
		},
		{
			name:       "403 maps to KindFilterForbidden",
			statusCode: http.StatusForbidden,
			body:       `{"errorMessages":["You do not have permission to view this filter."]}`,
			wantKind:   jira.KindFilterForbidden,
		},
		{
			name:       "404 maps to KindFilterNotFound",
			statusCode: http.StatusNotFound,
			body:       `{"errorMessages":["The filter id '99999' does not exist."]}`,
			wantKind:   jira.KindFilterNotFound,
		},
		{
			name:       "400 mentioning private maps to KindFilterForbidden",
			statusCode: http.StatusBadRequest,
			body:       `{"errorMessages":["Filter is private."]}`,
			wantKind:   jira.KindFilterForbidden,
		},
		{
			name:       "400 generic maps to KindFilterNotFound",
			statusCode: http.StatusBadRequest,
			body:       `{"errorMessages":["The filter id '99999' does not exist."]}`,
			wantKind:   jira.KindFilterNotFound,
		},
		{
			name:       "500 maps to KindUpstream",
			statusCode: http.StatusInternalServerError,
			body:       `{}`,
			wantKind:   jira.KindUpstream,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			client := jira.NewHTTPClient(srv.URL, "svc@example.com", "tok")
			_, err := client.GetFilter(context.Background(), 99999)
			var apiErr *jira.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected *jira.APIError, got %T (%v)", err, err)
			}
			if apiErr.Kind != tt.wantKind {
				t.Errorf("got kind %q, want %q", apiErr.Kind, tt.wantKind)
			}
		})
	}
}

func TestHTTPClient_SearchAllJQL_PaginationAndFields(t *testing.T) {
	t.Parallel()

	var pageCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rest/api/3/search/jql" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var req jira.SearchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		if len(req.Fields) == 0 {
			t.Error("expected explicit fields slice to be sent to /rest/api/3/search/jql")
		}

		call := pageCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch call {
		case 1:
			if req.NextPageToken != "" {
				t.Errorf("expected empty token on page 1, got %q", req.NextPageToken)
			}
			_ = json.NewEncoder(w).Encode(jira.SearchResponse{
				Issues:        []jira.Issue{{Key: "OPS-1"}},
				NextPageToken: "tok-2",
				IsLast:        false,
			})
		case 2:
			if req.NextPageToken != "tok-2" {
				t.Errorf("expected tok-2 on page 2, got %q", req.NextPageToken)
			}
			_ = json.NewEncoder(w).Encode(jira.SearchResponse{
				Issues:        []jira.Issue{{Key: "OPS-2"}},
				NextPageToken: "tok-3",
				IsLast:        false,
			})
		case 3:
			if req.NextPageToken != "tok-3" {
				t.Errorf("expected tok-3 on page 3, got %q", req.NextPageToken)
			}
			_ = json.NewEncoder(w).Encode(jira.SearchResponse{
				Issues: []jira.Issue{{Key: "OPS-3"}},
				IsLast: true,
			})
		}
	}))
	defer srv.Close()

	client := jira.NewHTTPClient(srv.URL, "svc@example.com", "tok")
	issues, err := client.SearchAllJQL(context.Background(), "filter = 1", []string{"summary", "status"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pageCalls.Load() != 3 {
		t.Errorf("expected 3 page calls, got %d", pageCalls.Load())
	}
	if len(issues) != 3 || issues[0].Key != "OPS-1" || issues[2].Key != "OPS-3" {
		t.Errorf("unexpected issues: %+v", issues)
	}
}

func TestHTTPClient_SearchJQL_InvalidQueryMapsTo400(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errorMessages":["Unbounded JQL queries are not allowed here."]}`))
	}))
	defer srv.Close()

	client := jira.NewHTTPClient(srv.URL, "svc@example.com", "tok")
	_, err := client.SearchJQL(context.Background(), jira.SearchRequest{JQL: "ORDER BY key", Fields: []string{"summary"}})
	var apiErr *jira.APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != jira.KindInvalidQuery {
		t.Fatalf("expected KindInvalidQuery, got %v", err)
	}
	if !strings.Contains(strings.Join(apiErr.JiraMessages, " "), "Unbounded JQL") {
		t.Errorf("expected JiraMessages to preserve detail, got %v", apiErr.JiraMessages)
	}
}

func TestHTTPClient_GetGroupMembers_PaginationAndFiltering(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/api/3/group/member" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		call := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			if r.URL.Query().Get("startAt") != "0" {
				t.Errorf("page 1 startAt = %q, want 0", r.URL.Query().Get("startAt"))
			}
			_, _ = w.Write([]byte(`{
				"startAt": 0,
				"maxResults": 50,
				"total": 3,
				"isLast": false,
				"values": [
					{"accountId":"acc-1","displayName":"Alex","accountType":"atlassian","active":true,"avatarUrls":{"48x48":"https://img/alex.png"}},
					{"accountId":"bot-1","displayName":"Bot","accountType":"app","active":true}
				]
			}`))
			return
		}
		if r.URL.Query().Get("startAt") != "2" {
			t.Errorf("page 2 startAt = %q, want 2", r.URL.Query().Get("startAt"))
		}
		_, _ = w.Write([]byte(`{
			"startAt": 2,
			"maxResults": 50,
			"total": 3,
			"isLast": true,
			"values": [
				{"accountId":"acc-2","displayName":"Sam","accountType":"atlassian","active":false},
				{"accountId":"acc-3","displayName":"Jordan","accountType":"atlassian","active":true,"avatarUrls":{"48x48":"https://img/jordan.png"}}
			]
		}`))
	}))
	defer srv.Close()

	client := jira.NewHTTPClient(srv.URL, "svc@example.com", "tok")
	users, err := client.GetGroupMembers(context.Background(), "grp-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("got %d users, want 2 active atlassian users: %+v", len(users), users)
	}
	if users[0].AccountID != "acc-1" || users[0].AvatarURL != "https://img/alex.png" {
		t.Errorf("unexpected user[0]: %+v", users[0])
	}
	if users[1].AccountID != "acc-3" {
		t.Errorf("unexpected user[1]: %+v", users[1])
	}
}

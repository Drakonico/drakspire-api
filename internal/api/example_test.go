package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/drakonico/drakspire-api/internal/api"
	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
)

func ExampleNewRouter() {
	raw := `
team:
  total_capacity_hours: 160
  quota_window:
    type: weekly
jira:
  todo_statuses: ["To Do"]
  in_progress_statuses: ["In Progress"]
  done_statuses: ["Done"]
  done_date_field: resolutiondate
categories:
  projects:
    priority: 1
    name: "Initiatives & Projects"
    filters:
      backlog:
        priority: 1
        name: "Prioritized Backlog"
        jira_filter_id: 10010
`

	cfg, err := config.Parse(strings.NewReader(raw))
	if err != nil {
		fmt.Println("config error:", err)
		return
	}

	svc := engine.New(cfg, "https://mock-jira.example.atlassian.net", jira.NewMockClient(), nil)
	router := api.NewRouter(cfg, svc, "http://localhost:4321", config.JiraModeMock, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	router.ServeHTTP(rec, req)

	var payload struct {
		Status string `json:"status"`
		Mode   string `json:"mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		fmt.Println("decode error:", err)
		return
	}

	fmt.Printf("http=%d status=%s mode=%s\n", rec.Code, payload.Status, payload.Mode)
	// Output:
	// http=200 status=ok mode=mock
}

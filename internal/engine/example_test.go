package engine_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/engine"
	"github.com/drakonico/drakspire-api/internal/jira"
)

func ExampleService_Recommend() {
	raw := `
team:
  total_capacity_hours: 160
  quota_window:
    type: weekly
jira:
  todo_statuses: ["To Do", "Ready for Dev"]
  in_progress_statuses: ["In Progress", "In Review"]
  done_statuses: ["Done", "Closed"]
  done_date_field: resolutiondate
  default_estimate_hours: 0
categories:
  bau:
    priority: 1
    name: "Operations / BAU"
    max_capacity_percent: 20
    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001
      level_2_support:
        priority: 2
        name: "Level 2 Support"
        jira_filter_id: 10002
  projects:
    priority: 2
    name: "Initiatives & Projects"
    max_capacity_percent: null
    filters:
      prioritized_backlog:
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
	res, err := svc.Recommend(context.Background(), "mock-eng-alex")
	if err != nil {
		fmt.Println("recommend error:", err)
		return
	}

	fmt.Printf("status=%s wip=%d next=%s bau=%s\n",
		res.Status,
		len(res.ActiveTasks),
		res.Recommendation.Key,
		res.CategoryEvaluations[0].Outcome,
	)
	// Output:
	// status=recommended wip=2 next=DEV-312 bau=quota_exhausted
}

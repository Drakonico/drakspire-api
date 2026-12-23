package config_test

import (
	"fmt"
	"strings"

	"github.com/drakonico/drakspire-api/internal/config"
)

func ExampleParse() {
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
    priority: 2
    name: "Initiatives & Projects"
    max_capacity_percent: null
    filters:
      backlog:
        priority: 1
        name: "Prioritized Backlog"
        jira_filter_id: 10010
  bau:
    priority: 1
    name: "Operations / BAU"
    max_capacity_percent: 20
    filters:
      support:
        priority: 2
        name: "Level 2 Support"
        jira_filter_id: 10002
      incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001
`

	cfg, err := config.Parse(strings.NewReader(raw))
	if err != nil {
		fmt.Println("error:", err)
		return
	}

	for _, cat := range cfg.OrderedCategories() {
		fmt.Printf("P%d %s\n", cat.Priority, cat.Name)
		for _, f := range cat.OrderedFilters() {
			fmt.Printf("  - P%d %s (%d)\n", f.Priority, f.Name, f.JiraFilterID)
		}
	}
	// Output:
	// P1 Operations / BAU
	//   - P1 Critical Incidents (10001)
	//   - P2 Level 2 Support (10002)
	// P2 Initiatives & Projects
	//   - P1 Prioritized Backlog (10010)
}

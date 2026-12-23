package engine

import (
	"fmt"
	"strings"

	"github.com/drakonico/drakspire-api/internal/config"
)

// EscapeJQLString escapes backslashes and double quotes for safe inclusion inside JQL double-quoted literals.
func EscapeJQLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// FormatStatusList formats status names into a JQL IN-list payload like `"To Do", "Ready for Dev"`.
func FormatStatusList(statuses []string) string {
	quoted := make([]string, len(statuses))
	for i, s := range statuses {
		quoted[i] = `"` + EscapeJQLString(s) + `"`
	}
	return strings.Join(quoted, ", ")
}

// QuotaWindowExpr converts a QuotaWindowConfig into the corresponding JQL relative date expression.
func QuotaWindowExpr(w config.QuotaWindowConfig) string {
	switch w.Type {
	case config.QuotaWindowWeekly:
		return "startOfWeek()"
	case config.QuotaWindowMonthly:
		return "startOfMonth()"
	case config.QuotaWindowRollingDays:
		return fmt.Sprintf("-%dd", w.RollingDays)
	default:
		return "startOfWeek()"
	}
}

// BuildWIPJQL constructs the JQL query for an engineer's in-progress issues within a saved filter.
func BuildWIPJQL(filterID int, accountID string, inProgressStatuses []string) string {
	return fmt.Sprintf(
		`filter = %d AND assignee = "%s" AND status IN (%s)`,
		filterID,
		EscapeJQLString(accountID),
		FormatStatusList(inProgressStatuses),
	)
}

// BuildQuotaJQL constructs the JQL query for issues consuming a category's quota within a saved filter.
func BuildQuotaJQL(filterID int, inProgressStatuses, doneStatuses []string, doneDateField string, window config.QuotaWindowConfig) string {
	return fmt.Sprintf(
		`filter = %d AND (status IN (%s) OR (status IN (%s) AND %s >= %s))`,
		filterID,
		FormatStatusList(inProgressStatuses),
		FormatStatusList(doneStatuses),
		doneDateField,
		QuotaWindowExpr(window),
	)
}

// BuildCandidateJQL constructs the JQL query for candidate TODO tasks in a filter,
// reapplying the saved filter's ORDER BY clause when present.
func BuildCandidateJQL(filterID int, accountID string, todoStatuses []string, orderBy string) string {
	base := fmt.Sprintf(
		`filter = %d AND status IN (%s) AND (assignee IS EMPTY OR assignee = "%s")`,
		filterID,
		FormatStatusList(todoStatuses),
		EscapeJQLString(accountID),
	)
	if trimmed := strings.TrimSpace(orderBy); trimmed != "" {
		return base + " ORDER BY " + trimmed
	}
	return base
}

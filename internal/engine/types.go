package engine

// MaxUpcomingTasks limits the number of follow-up tasks returned below the primary recommendation.
const MaxUpcomingTasks = 5

// RequiredIssueFields lists the minimal Jira fields requested for every issue search.
var RequiredIssueFields = []string{
	"summary",
	"status",
	"assignee",
	"timeoriginalestimate",
	"timespent",
	"priority",
	"issuetype",
}

// MemberSource indicates where the team member list originated.
type MemberSource string

const (
	// MemberSourceJiraGroup indicates members were fetched from Jira Cloud group API.
	MemberSourceJiraGroup MemberSource = "jira_group"
	// MemberSourceConfigFallback indicates members came from config.yaml fallback.
	MemberSourceConfigFallback MemberSource = "config_fallback"
)

// Member represents an engineer selectable in the UI.
type Member struct {
	AccountID   string `json:"account_id"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url,omitempty"`
}

// MembersResult wraps the member list along with its resolution source.
type MembersResult struct {
	Source  MemberSource `json:"source"`
	Members []Member     `json:"members"`
}

// ActiveTask represents an in-progress issue currently assigned to the queried engineer.
type ActiveTask struct {
	Key          string `json:"key"`
	Summary      string `json:"summary"`
	Status       string `json:"status"`
	URL          string `json:"url"`
	Priority     string `json:"priority"`
	IssueType    string `json:"issue_type"`
	CategoryID   string `json:"category_id,omitempty"`
	CategoryName string `json:"category_name,omitempty"`
	FilterName   string `json:"filter_name,omitempty"`
}

// AssignmentStatus describes whether a recommended task is unassigned or already assigned to the engineer.
type AssignmentStatus string

const (
	// AssignmentUnassigned indicates the recommended issue has no assignee.
	AssignmentUnassigned AssignmentStatus = "unassigned"
	// AssignmentAssignedToUser indicates the recommended issue is already assigned to the queried engineer.
	AssignmentAssignedToUser AssignmentStatus = "assigned_to_user"
)

// Recommendation represents the next task recommended for the engineer.
type Recommendation struct {
	Key               string           `json:"key"`
	Summary           string           `json:"summary"`
	URL               string           `json:"url"`
	CategoryID        string           `json:"category_id"`
	CategoryName      string           `json:"category_name"`
	FilterName        string           `json:"filter_name"`
	EstimateHours     float64          `json:"estimate_hours"`
	EstimateIsDefault bool             `json:"estimate_is_default"`
	AssignmentStatus  AssignmentStatus `json:"assignment_status"`
	Priority          string           `json:"priority"`
	IssueType         string           `json:"issue_type"`
	Status            string           `json:"status"`
}

// CategoryOutcome describes the evaluation result for a single category.
type CategoryOutcome string

const (
	// OutcomeSelected indicates the recommended task was chosen from this category.
	OutcomeSelected CategoryOutcome = "selected"
	// OutcomeQuotaExhausted indicates the category was skipped because consumed_hours >= limit_hours.
	OutcomeQuotaExhausted CategoryOutcome = "quota_exhausted"
	// OutcomeNoCandidates indicates the category was eligible but had no matching candidate tasks.
	OutcomeNoCandidates CategoryOutcome = "no_candidates"
	// OutcomeNotEvaluated indicates evaluation stopped at a higher-priority category.
	OutcomeNotEvaluated CategoryOutcome = "not_evaluated"
)

// FilterOutcome describes the evaluation result for a single saved filter within a category.
type FilterOutcome string

const (
	// FilterOutcomeSelected indicates the primary recommended task came from this filter.
	FilterOutcomeSelected FilterOutcome = "selected"
	// FilterOutcomeNoCandidates indicates the filter was checked before selection and had no candidates.
	FilterOutcomeNoCandidates FilterOutcome = "no_candidates"
	// FilterOutcomeNotEvaluated indicates evaluation did not reach this filter for primary selection.
	FilterOutcomeNotEvaluated FilterOutcome = "not_evaluated"
)

// CategoryFilterLink exposes a direct Jira Cloud link and evaluation outcome for a category filter.
type CategoryFilterLink struct {
	ID           string        `json:"id,omitempty"`
	Name         string        `json:"name"`
	JiraFilterID int           `json:"jira_filter_id"`
	Priority     int           `json:"priority"`
	URL          string        `json:"url"`
	Outcome      FilterOutcome `json:"outcome"`
}

// StatusCategory classifies an issue's workflow status against the configured
// jira.in_progress_statuses and jira.done_statuses lists.
type StatusCategory string

const (
	// StatusCategoryInProgress indicates the issue's status matches jira.in_progress_statuses.
	StatusCategoryInProgress StatusCategory = "in_progress"
	// StatusCategoryDone indicates the issue's status matches jira.done_statuses.
	StatusCategoryDone StatusCategory = "done"
)

// QuotaIssue represents a single Jira issue contributing to a category's quota consumption.
type QuotaIssue struct {
	Key               string         `json:"key"`
	Summary           string         `json:"summary"`
	Status            string         `json:"status"`
	StatusCategory    StatusCategory `json:"status_category,omitempty"`
	URL               string         `json:"url"`
	FilterName        string         `json:"filter_name,omitempty"`
	QuotaHours        float64        `json:"quota_hours"`
	EstimateIsDefault bool           `json:"estimate_is_default"`
	TimeSpentHours    *float64       `json:"time_spent_hours"`
}

// CategoryEvaluation is the API-facing summary for one configured category.
type CategoryEvaluation struct {
	CategoryID         string               `json:"category_id"`
	CategoryName       string               `json:"category_name"`
	Priority           int                  `json:"priority"`
	MaxCapacityPercent *float64             `json:"max_capacity_percent"`
	LimitHours         *float64             `json:"limit_hours"`
	ConsumedHours      *float64             `json:"consumed_hours"`
	IsExhausted        bool                 `json:"is_exhausted"`
	Outcome            CategoryOutcome      `json:"outcome"`
	Filters            []CategoryFilterLink `json:"filters"`
	QuotaIssues        []QuotaIssue         `json:"quota_issues,omitempty"`
}

// QuotaMetrics captures detailed category consumption metrics reusable by future overview endpoints.
type QuotaMetrics struct {
	CategoryID         string
	CategoryName       string
	MaxCapacityPercent *float64
	LimitHours         *float64
	ConsumedHours      float64
	InProgressCount    int
	DoneCount          int
	UniqueIssueCount   int
	IsExhausted        bool
	Issues             []QuotaIssue
}

// RecommendationStatus indicates whether a task was found or the eligible backlog is empty.
type RecommendationStatus string

const (
	// StatusRecommended indicates a task recommendation is returned.
	StatusRecommended RecommendationStatus = "recommended"
	// StatusEmptyBacklog indicates no eligible category had candidate tasks.
	StatusEmptyBacklog RecommendationStatus = "empty_backlog"
)

// RecommendationResult is the complete response payload for GET /api/recommendation.
type RecommendationResult struct {
	Status              RecommendationStatus `json:"status"`
	AccountID           string               `json:"account_id"`
	ActiveTasks         []ActiveTask         `json:"active_tasks"`
	Recommendation      *Recommendation      `json:"recommendation"`
	UpcomingTasks       []Recommendation     `json:"upcoming_tasks"`
	CategoryEvaluations []CategoryEvaluation `json:"category_evaluations"`
}

package jira

// Filter represents metadata and JQL for a saved Jira Cloud filter.
type Filter struct {
	ID      int
	Name    string
	JQL     string
	OrderBy string
}

// NamedField represents common Jira object fields with a display name (status, priority, issuetype).
type NamedField struct {
	Name string `json:"name"`
}

// User represents a Jira Cloud user returned by search or group membership endpoints.
type User struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	AccountType string `json:"accountType"`
	Active      bool   `json:"active"`
	AvatarURL   string `json:"-"`
}

// IssueFields holds the minimal requested fields for a Jira issue.
type IssueFields struct {
	Summary              string      `json:"summary"`
	Status               *NamedField `json:"status"`
	Assignee             *User       `json:"assignee"`
	TimeOriginalEstimate *int64      `json:"timeoriginalestimate"`
	TimeSpent            *int64      `json:"timespent"`
	Priority             *NamedField `json:"priority"`
	IssueType            *NamedField `json:"issuetype"`
}

// Issue represents a Jira Cloud issue returned by /rest/api/3/search/jql.
type Issue struct {
	ID     string      `json:"id"`
	Key    string      `json:"key"`
	Fields IssueFields `json:"fields"`
}

// SearchRequest defines parameters sent to POST /rest/api/3/search/jql.
type SearchRequest struct {
	JQL           string   `json:"jql"`
	Fields        []string `json:"fields"`
	MaxResults    int      `json:"maxResults,omitempty"`
	NextPageToken string   `json:"nextPageToken,omitempty"`
}

// SearchResponse represents a single cursor-paginated page from /rest/api/3/search/jql.
type SearchResponse struct {
	Issues        []Issue `json:"issues"`
	NextPageToken string  `json:"nextPageToken"`
	IsLast        bool    `json:"isLast"`
}

package jira

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	mockEngAlex   = "mock-eng-alex"
	mockEngSam    = "mock-eng-sam"
	mockEngJordan = "mock-eng-jordan"
)

var (
	mockFilterIDPattern    = regexp.MustCompile(`filter\s*=\s*(\d+)`)
	mockQuotedPattern      = regexp.MustCompile(`"((?:\\.|[^"\\])*)"`)
	mockStatusInPattern    = regexp.MustCompile(`(?i)status\s+IN\s*\(([^)]*)\)`)
	mockExactAssigneeRe    = regexp.MustCompile(`assignee\s*=\s*"((?:\\.|[^"\\])*)"`)
	mockCandidateAssignRe  = regexp.MustCompile(`(?i)assignee\s+IS\s+EMPTY\s+OR\s+assignee\s*=\s*"((?:\\.|[^"\\])*)"`)
	mockQuotaClausePattern = regexp.MustCompile(`(?i)\(\s*status\s+IN\s*\(([^)]*)\)\s+OR\s*\(\s*status\s+IN\s*\(([^)]*)\)`)
)

type mockIssueRecord struct {
	Issue            Issue
	FilterIDs        []int
	ResolvedInWindow bool
	Rank             int
	CreatedOrder     int
}

// MockClient is a deterministic, in-memory implementation of Client used when JIRA_MODE=mock.
// Unlike canned per-user stubs, it stores a single realistic dataset and evaluates JQL filters,
// status lists, assignee predicates, field projection, and ORDER BY sorting against it.
type MockClient struct {
	filters map[int]Filter
	members []User
	records []mockIssueRecord
}

// NewMockClient constructs a MockClient preloaded with a realistic shared team dataset.
func NewMockClient() *MockClient {
	return &MockClient{
		filters: map[int]Filter{
			10001: {
				ID:      10001,
				Name:    "Critical Incidents",
				JQL:     `project = OPS AND issuetype = Incident ORDER BY priority DESC, created ASC`,
				OrderBy: "priority DESC, created ASC",
			},
			10002: {
				ID:      10002,
				Name:    "Level 2 Support",
				JQL:     `project = SUP AND component = "L2" ORDER BY created ASC`,
				OrderBy: "created ASC",
			},
			10010: {
				ID:      10010,
				Name:    "Prioritized Backlog",
				JQL:     `project = DEV ORDER BY rank ASC`,
				OrderBy: "rank ASC",
			},
		},
		members: []User{
			{
				AccountID:   mockEngAlex,
				DisplayName: "Alex Rivera",
				AccountType: "atlassian",
				Active:      true,
			},
			{
				AccountID:   mockEngSam,
				DisplayName: "Sam Patel",
				AccountType: "atlassian",
				Active:      true,
			},
			{
				AccountID:   mockEngJordan,
				DisplayName: "Jordan Lee",
				AccountType: "atlassian",
				Active:      true,
			},
		},
		// Combined deduplicated BAU quota (10001 + 10002):
		//   OPS-101 (14h Done, 16.5h spent) + OPS-104 (8h In Progress, 3.5h spent, shared across 10001 & 10002) + OPS-109 (12h Done, unlogged) = 34h
		// With config.example.yaml (20% of 160h = 32h), BAU is quota_exhausted until config raises the cap.
		records: []mockIssueRecord{
			{
				Issue:            mockIssueWithSpent("OPS-101", "Mitigate TLS handshake timeout spike", "Done", "Highest", "Incident", mockEngJordan, secondsPtr(14*3600), secondsPtr(16*3600+1800)),
				FilterIDs:        []int{10001},
				ResolvedInWindow: true,
				Rank:             1,
				CreatedOrder:     1,
			},
			{
				Issue:        mockIssueWithSpent("OPS-104", "Investigate webhook retry spike in EU region", "In Progress", "Highest", "Incident", mockEngAlex, secondsPtr(8*3600), secondsPtr(3*3600+1800)),
				FilterIDs:    []int{10001, 10002},
				Rank:         2,
				CreatedOrder: 2,
			},
			{
				Issue:            mockIssue("OPS-109", "Backfill billing ledger export for tenant support", "Done", "High", "Task", mockEngSam, secondsPtr(12*3600)),
				FilterIDs:        []int{10002},
				ResolvedInWindow: true,
				Rank:             3,
				CreatedOrder:     3,
			},
			{
				Issue:        mockIssue("OPS-118", "Mitigate read-replica failover lag", "To Do", "Highest", "Incident", "", secondsPtr(3*3600)),
				FilterIDs:    []int{10001},
				Rank:         4,
				CreatedOrder: 4,
			},
			{
				Issue:        mockIssue("OPS-121", "Rotate expired webhook signing secret", "Ready for Dev", "High", "Task", "", secondsPtr(2*3600)),
				FilterIDs:    []int{10002},
				Rank:         5,
				CreatedOrder: 5,
			},
			{
				Issue:        mockIssueWithSpent("DEV-209", "Review PostgreSQL connection pool sizing", "In Review", "Medium", "Task", mockEngAlex, secondsPtr(3*3600), secondsPtr(2*3600)),
				FilterIDs:    []int{10010},
				Rank:         6,
				CreatedOrder: 6,
			},
			{
				Issue:        mockIssueWithSpent("DEV-215", "Document retry backoff defaults for workers", "In Progress", "Low", "Story", mockEngSam, secondsPtr(4*3600), secondsPtr(3600)),
				FilterIDs:    []int{10010},
				Rank:         7,
				CreatedOrder: 7,
			},
			{
				Issue:        mockIssue("DEV-312", "Add idempotency key to billing consumer", "Ready for Dev", "High", "Story", mockEngAlex, secondsPtr(4*3600)),
				FilterIDs:    []int{10010},
				Rank:         10,
				CreatedOrder: 10,
			},
			{
				Issue:        mockIssue("DEV-315", "Expose consumer lag gauge for alert routing", "To Do", "High", "Task", "", secondsPtr(2*3600)),
				FilterIDs:    []int{10010},
				Rank:         11,
				CreatedOrder: 11,
			},
			{
				Issue:        mockIssue("DEV-318", "Migrate webhook dead-letter queue metrics", "To Do", "Medium", "Task", "", nil),
				FilterIDs:    []int{10010},
				Rank:         12,
				CreatedOrder: 12,
			},
			{
				Issue:        mockIssue("DEV-321", "Harden OAuth callback state validation", "Ready for Dev", "High", "Story", "", secondsPtr(9000)),
				FilterIDs:    []int{10010},
				Rank:         13,
				CreatedOrder: 13,
			},
			{
				Issue:        mockIssue("DEV-325", "Automate audit log export checksum verification", "Ready for Dev", "Medium", "Story", mockEngAlex, secondsPtr(5*3600)),
				FilterIDs:    []int{10010},
				Rank:         14,
				CreatedOrder: 14,
			},
			{
				Issue:        mockIssue("DEV-329", "Trim redundant retries in notification worker", "To Do", "Low", "Bug", "", secondsPtr(5400)),
				FilterIDs:    []int{10010},
				Rank:         15,
				CreatedOrder: 15,
			},
			{
				Issue:        mockIssue("DEV-334", "Document runbook for queue drain recovery", "To Do", "Low", "Task", "", secondsPtr(3600)),
				FilterIDs:    []int{10010},
				Rank:         16,
				CreatedOrder: 16,
			},
		},
	}
}

// GetFilter returns a predefined mock saved filter, or a valid synthetic filter for arbitrary IDs.
func (m *MockClient) GetFilter(_ context.Context, filterID int) (Filter, error) {
	if filterID <= 0 {
		return Filter{}, &APIError{
			Kind:     KindFilterNotFound,
			FilterID: filterID,
			Message:  fmt.Sprintf("mock Jira filter %d does not exist", filterID),
		}
	}
	if f, ok := m.filters[filterID]; ok {
		return f, nil
	}
	return Filter{
		ID:      filterID,
		Name:    fmt.Sprintf("Mock Filter %d", filterID),
		JQL:     fmt.Sprintf(`project = MOCK_%d ORDER BY priority DESC, created ASC`, filterID),
		OrderBy: "priority DESC, created ASC",
	}, nil
}

// SearchJQL evaluates JQL clauses against the shared mock dataset, honors ORDER BY and MaxResults,
// and enforces Jira Cloud v3 /rest/api/3/search/jql field projection semantics.
func (m *MockClient) SearchJQL(_ context.Context, req SearchRequest) (SearchResponse, error) {
	matched := m.evaluateJQL(req.JQL)

	orderBy := ExtractOrderBy(req.JQL)
	if orderBy != "" {
		sortMockRecords(matched, orderBy)
	}

	if req.MaxResults > 0 && len(matched) > req.MaxResults {
		matched = matched[:req.MaxResults]
	}

	issues := make([]Issue, 0, len(matched))
	for _, rec := range matched {
		issues = append(issues, projectIssueFields(rec.Issue, req.Fields))
	}

	return SearchResponse{
		Issues: issues,
		IsLast: true,
	}, nil
}

// SearchAllJQL returns all matching mock issues for WIP and quota queries.
func (m *MockClient) SearchAllJQL(ctx context.Context, jql string, fields []string) ([]Issue, error) {
	resp, err := m.SearchJQL(ctx, SearchRequest{
		JQL:    jql,
		Fields: fields,
	})
	if err != nil {
		return nil, err
	}
	return resp.Issues, nil
}

// GetGroupMembers returns a copy of the mock active Atlassian engineers list.
func (m *MockClient) GetGroupMembers(_ context.Context, _ string) ([]User, error) {
	out := make([]User, len(m.members))
	copy(out, m.members)
	return out, nil
}

func (m *MockClient) evaluateJQL(jql string) []mockIssueRecord {
	filterID := parseFilterID(jql)
	if filterID <= 0 {
		return nil
	}

	var matched []mockIssueRecord
	knownFilter := false
	for _, rec := range m.records {
		if slices.Contains(rec.FilterIDs, filterID) {
			knownFilter = true
			if matchesMockPredicates(rec, jql) {
				matched = append(matched, rec)
			}
		}
	}

	// Allow arbitrary positive filter IDs in custom config.yaml files to still return realistic items.
	if !knownFilter {
		synthetic := []mockIssueRecord{
			{
				Issue:        mockIssueWithSpent(fmt.Sprintf("MOCK-%d", filterID), "Sample in-progress work item", "In Progress", "Medium", "Task", mockEngAlex, secondsPtr(8*3600), secondsPtr(3*3600)),
				FilterIDs:    []int{filterID},
				Rank:         1,
				CreatedOrder: 1,
			},
			{
				Issue:        mockIssue(fmt.Sprintf("MOCK-%d-NEXT", filterID), "Sample queued work item", "To Do", "Medium", "Task", "", secondsPtr(2*3600)),
				FilterIDs:    []int{filterID},
				Rank:         2,
				CreatedOrder: 2,
			},
		}
		for _, rec := range synthetic {
			if matchesMockPredicates(rec, jql) {
				matched = append(matched, rec)
			}
		}
	}

	return matched
}

func matchesMockPredicates(rec mockIssueRecord, jql string) bool {
	statusName := ""
	if rec.Issue.Fields.Status != nil {
		statusName = strings.ToLower(rec.Issue.Fields.Status.Name)
	}

	if quotaMatch := mockQuotaClausePattern.FindStringSubmatch(jql); len(quotaMatch) == 3 {
		inProgressStatuses := parseQuotedValues(quotaMatch[1])
		doneStatuses := parseQuotedValues(quotaMatch[2])
		_, isInProgress := inProgressStatuses[statusName]
		_, isDone := doneStatuses[statusName]
		return isInProgress || (isDone && rec.ResolvedInWindow)
	}

	if statusMatch := mockStatusInPattern.FindStringSubmatch(jql); len(statusMatch) == 2 {
		allowed := parseQuotedValues(statusMatch[1])
		if _, ok := allowed[statusName]; !ok {
			return false
		}
	}

	if candMatch := mockCandidateAssignRe.FindStringSubmatch(jql); len(candMatch) == 2 {
		target := unescapeJQL(candMatch[1])
		return rec.Issue.Fields.Assignee == nil || rec.Issue.Fields.Assignee.AccountID == target
	}

	if assignMatch := mockExactAssigneeRe.FindStringSubmatch(jql); len(assignMatch) == 2 {
		target := unescapeJQL(assignMatch[1])
		return rec.Issue.Fields.Assignee != nil && rec.Issue.Fields.Assignee.AccountID == target
	}

	return true
}

func sortMockRecords(records []mockIssueRecord, orderBy string) {
	clauses := strings.Split(orderBy, ",")
	slices.SortStableFunc(records, func(a, b mockIssueRecord) int {
		for _, raw := range clauses {
			fields := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
			if len(fields) == 0 {
				continue
			}
			desc := len(fields) > 1 && fields[1] == "desc"
			var cmpVal int
			switch fields[0] {
			case "priority":
				cmpVal = compareInt(priorityWeight(a.Issue.Fields.Priority), priorityWeight(b.Issue.Fields.Priority))
			case "created":
				cmpVal = compareInt(a.CreatedOrder, b.CreatedOrder)
			case "rank":
				cmpVal = compareInt(a.Rank, b.Rank)
			case "key":
				cmpVal = strings.Compare(a.Issue.Key, b.Issue.Key)
			default:
				continue
			}
			if cmpVal == 0 {
				continue
			}
			if desc {
				return -cmpVal
			}
			return cmpVal
		}
		return 0
	})
}

func projectIssueFields(src Issue, fields []string) Issue {
	// Real Jira Cloud /rest/api/3/search/jql returns only issue IDs when fields is omitted or empty.
	if len(fields) == 0 {
		return Issue{ID: src.ID}
	}
	if slices.Contains(fields, "*all") {
		return src
	}

	out := Issue{
		ID:  src.ID,
		Key: src.Key,
	}
	for _, f := range fields {
		switch strings.ToLower(strings.TrimSpace(f)) {
		case "summary":
			out.Fields.Summary = src.Fields.Summary
		case "status":
			out.Fields.Status = src.Fields.Status
		case "assignee":
			out.Fields.Assignee = src.Fields.Assignee
		case "timeoriginalestimate":
			out.Fields.TimeOriginalEstimate = src.Fields.TimeOriginalEstimate
		case "timespent":
			out.Fields.TimeSpent = src.Fields.TimeSpent
		case "priority":
			out.Fields.Priority = src.Fields.Priority
		case "issuetype":
			out.Fields.IssueType = src.Fields.IssueType
		}
	}
	return out
}

func priorityWeight(p *NamedField) int {
	if p == nil {
		return 0
	}
	switch strings.ToLower(p.Name) {
	case "highest":
		return 5
	case "high":
		return 4
	case "medium":
		return 3
	case "low":
		return 2
	case "lowest":
		return 1
	default:
		return 0
	}
}

func parseQuotedValues(expr string) map[string]struct{} {
	matches := mockQuotedPattern.FindAllStringSubmatch(expr, -1)
	set := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		set[strings.ToLower(unescapeJQL(m[1]))] = struct{}{}
	}
	return set
}

func unescapeJQL(s string) string {
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\\`, `\`)
	return s
}

func compareInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func mockIssue(key, summary, status, priority, issueType, assigneeID string, estSeconds *int64) Issue {
	return mockIssueWithSpent(key, summary, status, priority, issueType, assigneeID, estSeconds, nil)
}

func mockIssueWithSpent(key, summary, status, priority, issueType, assigneeID string, estSeconds, spentSeconds *int64) Issue {
	var assignee *User
	if assigneeID != "" {
		assignee = &User{AccountID: assigneeID}
	}
	return Issue{
		ID:  key,
		Key: key,
		Fields: IssueFields{
			Summary:              summary,
			Status:               &NamedField{Name: status},
			Priority:             &NamedField{Name: priority},
			IssueType:            &NamedField{Name: issueType},
			Assignee:             assignee,
			TimeOriginalEstimate: estSeconds,
			TimeSpent:            spentSeconds,
		},
	}
}

func parseFilterID(jql string) int {
	matches := mockFilterIDPattern.FindStringSubmatch(jql)
	if len(matches) < 2 {
		return 0
	}
	id, err := strconv.Atoi(matches[1])
	if err != nil {
		return 0
	}
	return id
}

func secondsPtr(v int64) *int64 {
	return &v
}

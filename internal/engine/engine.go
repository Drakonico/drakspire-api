package engine

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/drakonico/drakspire-api/internal/config"
	"github.com/drakonico/drakspire-api/internal/jira"
	"github.com/drakonico/drakspire-api/internal/logging"
)

const quotaEpsilon = 1e-9

// Service orchestrates team member resolution, WIP lookups, quota calculations,
// and next-task recommendations against a read-only Jira client.
type Service struct {
	cfg         *config.Config
	jiraBaseURL string
	client      jira.Client
	logger      *slog.Logger
}

// New creates a recommendation engine Service backed by client.
// Trailing slashes are trimmed from jiraBaseURL. If logger is nil,
// slog.Default() is used.
func New(cfg *config.Config, jiraBaseURL string, client jira.Client, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		cfg:         cfg,
		jiraBaseURL: strings.TrimRight(jiraBaseURL, "/"),
		client:      client,
		logger:      logger,
	}
}

// GetMembers returns active engineers from team.jira_group_id when configured,
// falling back to static team.members (and logging a warning) if the group ID
// is empty, the Jira request fails, or no active users are returned.
func (s *Service) GetMembers(ctx context.Context) (MembersResult, error) {
	if groupID := strings.TrimSpace(s.cfg.Team.JiraGroupID); groupID != "" {
		users, err := s.client.GetGroupMembers(ctx, groupID)
		if err != nil {
			s.logger.WarnContext(ctx, "jira group member lookup failed; falling back to config members",
				logging.EventAttr("event", []string{"web"}, []string{"info"}, "jira_group_lookup", "failure"),
				slog.Group("labels", slog.String("jira_group_id", groupID)),
				logging.ErrorAttr(err),
			)
		} else if len(users) == 0 {
			s.logger.WarnContext(ctx, "jira group returned no active members; falling back to config members",
				logging.EventAttr("event", []string{"web"}, []string{"info"}, "jira_group_lookup", ""),
				slog.Group("labels", slog.String("jira_group_id", groupID)),
			)
		} else {
			members := make([]Member, 0, len(users))
			for _, u := range users {
				members = append(members, Member{
					AccountID:   u.AccountID,
					DisplayName: u.DisplayName,
					AvatarURL:   u.AvatarURL,
				})
			}
			return MembersResult{
				Source:  MemberSourceJiraGroup,
				Members: members,
			}, nil
		}
	}

	members := make([]Member, 0, len(s.cfg.Team.Members))
	for _, m := range s.cfg.Team.Members {
		members = append(members, Member{
			AccountID:   m.AccountID,
			DisplayName: m.DisplayName,
		})
	}
	return MembersResult{
		Source:  MemberSourceConfigFallback,
		Members: members,
	}, nil
}

// FetchEngineerWIP fetches in-progress issues assigned to accountID across all
// configured categories and filters (in priority order), deduplicating by
// issue key and skipping duplicate jira_filter_id queries. Errors from the Jira
// client are wrapped with filter context via jira.WithFilterContext.
func (s *Service) FetchEngineerWIP(ctx context.Context, accountID string) ([]ActiveTask, error) {
	tasks := make([]ActiveTask, 0)
	seenIssues := make(map[string]struct{})
	seenFilters := make(map[int]struct{})

	for _, cat := range s.cfg.OrderedCategories() {
		for _, f := range cat.OrderedFilters() {
			if _, checked := seenFilters[f.JiraFilterID]; checked {
				continue
			}
			seenFilters[f.JiraFilterID] = struct{}{}

			if _, err := s.client.GetFilter(ctx, f.JiraFilterID); err != nil {
				return nil, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
			}

			jql := BuildWIPJQL(f.JiraFilterID, accountID, s.cfg.Jira.InProgressStatuses)
			issues, err := s.client.SearchAllJQL(ctx, jql, RequiredIssueFields)
			if err != nil {
				return nil, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
			}

			for _, issue := range issues {
				if _, exists := seenIssues[issue.Key]; exists {
					continue
				}
				seenIssues[issue.Key] = struct{}{}
				tasks = append(tasks, ActiveTask{
					Key:          issue.Key,
					Summary:      issue.Fields.Summary,
					Status:       namedValue(issue.Fields.Status),
					URL:          s.issueURL(issue.Key),
					Priority:     namedValue(issue.Fields.Priority),
					IssueType:    namedValue(issue.Fields.IssueType),
					CategoryID:   cat.ID,
					CategoryName: cat.Name,
					FilterName:   f.Name,
				})
			}
		}
	}

	return tasks, nil
}

// EvaluateCategoryQuota computes deduplicated quota consumption and issue
// counts for cat across its saved filters. A nil timeoriginalestimate uses
// jira.default_estimate_hours, whereas an explicit 0 is preserved.
//
// This method is exported so team-overview endpoints can reuse the exact same
// quota calculation without refactoring.
func (s *Service) EvaluateCategoryQuota(ctx context.Context, cat config.CategoryConfig) (QuotaMetrics, error) {
	inProgressSet := makeStatusSet(s.cfg.Jira.InProgressStatuses)
	doneSet := makeStatusSet(s.cfg.Jira.DoneStatuses)

	seenIssues := make(map[string]struct{})
	quotaIssues := make([]QuotaIssue, 0)
	var rawConsumed float64
	var inProgressCount int
	var doneCount int

	for _, f := range cat.OrderedFilters() {
		if _, err := s.client.GetFilter(ctx, f.JiraFilterID); err != nil {
			return QuotaMetrics{}, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
		}

		jql := BuildQuotaJQL(
			f.JiraFilterID,
			s.cfg.Jira.InProgressStatuses,
			s.cfg.Jira.DoneStatuses,
			s.cfg.Jira.DoneDateField,
			s.cfg.Team.QuotaWindow,
		)
		issues, err := s.client.SearchAllJQL(ctx, jql, RequiredIssueFields)
		if err != nil {
			return QuotaMetrics{}, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
		}

		for _, issue := range issues {
			if _, exists := seenIssues[issue.Key]; exists {
				continue
			}
			seenIssues[issue.Key] = struct{}{}

			hours, isDefault := s.estimateHours(issue.Fields.TimeOriginalEstimate)
			rawConsumed += hours

			var spentHours *float64
			if issue.Fields.TimeSpent != nil {
				v := roundTwoDecimals(float64(*issue.Fields.TimeSpent) / 3600.0)
				spentHours = &v
			}

			statusName := namedValue(issue.Fields.Status)
			statusKey := strings.ToLower(statusName)
			var statusCategory StatusCategory
			if _, ok := inProgressSet[statusKey]; ok {
				inProgressCount++
				statusCategory = StatusCategoryInProgress
			} else if _, ok := doneSet[statusKey]; ok {
				doneCount++
				statusCategory = StatusCategoryDone
			}

			quotaIssues = append(quotaIssues, QuotaIssue{
				Key:               issue.Key,
				Summary:           issue.Fields.Summary,
				Status:            statusName,
				StatusCategory:    statusCategory,
				URL:               s.issueURL(issue.Key),
				FilterName:        f.Name,
				QuotaHours:        roundTwoDecimals(hours),
				EstimateIsDefault: isDefault,
				TimeSpentHours:    spentHours,
			})
		}
	}

	slices.SortFunc(quotaIssues, func(a, b QuotaIssue) int {
		if n := cmp.Compare(b.QuotaHours, a.QuotaHours); n != 0 {
			return n
		}
		return cmp.Compare(a.Key, b.Key)
	})

	metrics := QuotaMetrics{
		CategoryID:         cat.ID,
		CategoryName:       cat.Name,
		MaxCapacityPercent: floatPtrCopy(cat.MaxCapacityPercent),
		ConsumedHours:      roundTwoDecimals(rawConsumed),
		InProgressCount:    inProgressCount,
		DoneCount:          doneCount,
		UniqueIssueCount:   len(seenIssues),
		Issues:             quotaIssues,
	}

	if cat.MaxCapacityPercent != nil {
		limit := s.limitHours(*cat.MaxCapacityPercent)
		roundedLimit := roundTwoDecimals(limit)
		metrics.LimitHours = &roundedLimit
		metrics.IsExhausted = rawConsumed+quotaEpsilon >= limit
	}

	return metrics, nil
}

// FindNextCandidate evaluates a category's filters in order and returns the first candidate task,
// preserving each saved filter's ORDER BY clause.
func (s *Service) FindNextCandidate(ctx context.Context, cat config.CategoryConfig, accountID string) (*Recommendation, error) {
	found, err := s.FindCandidates(ctx, cat, accountID, 1, nil)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &found[0], nil
}

// FindCandidates evaluates a category's filters in ascending priority order and returns up to
// limit unique candidate tasks, preserving each saved filter's ORDER BY clause and skipping keys
// present in excludeKeys.
func (s *Service) FindCandidates(ctx context.Context, cat config.CategoryConfig, accountID string, limit int, excludeKeys map[string]struct{}) ([]Recommendation, error) {
	found, _, err := s.findCandidatesWithOutcomes(ctx, cat, accountID, limit, excludeKeys)
	return found, err
}

func (s *Service) findCandidatesWithOutcomes(ctx context.Context, cat config.CategoryConfig, accountID string, limit int, excludeKeys map[string]struct{}) ([]Recommendation, map[int]FilterOutcome, error) {
	outcomes := make(map[int]FilterOutcome, len(cat.Filters))
	if limit <= 0 {
		return nil, outcomes, nil
	}
	if excludeKeys == nil {
		excludeKeys = make(map[string]struct{})
	}

	found := make([]Recommendation, 0, limit)
	primaryFound := false
	for _, f := range cat.OrderedFilters() {
		remaining := limit - len(found)
		if remaining <= 0 {
			if !primaryFound {
				outcomes[f.JiraFilterID] = FilterOutcomeNotEvaluated
			}
			continue
		}

		filter, err := s.client.GetFilter(ctx, f.JiraFilterID)
		if err != nil {
			return nil, nil, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
		}

		maxResults := remaining + len(excludeKeys)
		if maxResults > 50 {
			maxResults = 50
		}
		if maxResults < remaining {
			maxResults = remaining
		}

		jql := BuildCandidateJQL(f.JiraFilterID, accountID, s.cfg.Jira.TodoStatuses, filter.OrderBy)
		resp, err := s.client.SearchJQL(ctx, jira.SearchRequest{
			JQL:        jql,
			Fields:     RequiredIssueFields,
			MaxResults: maxResults,
		})
		if err != nil {
			return nil, nil, jira.WithFilterContext(err, f.JiraFilterID, f.Name)
		}

		addedFromFilter := 0
		for _, issue := range resp.Issues {
			if _, exists := excludeKeys[issue.Key]; exists {
				continue
			}
			excludeKeys[issue.Key] = struct{}{}
			found = append(found, s.issueToRecommendation(issue, cat, f, accountID))
			addedFromFilter++
			if len(found) >= limit {
				break
			}
		}

		if !primaryFound {
			if addedFromFilter > 0 {
				outcomes[f.JiraFilterID] = FilterOutcomeSelected
				primaryFound = true
			} else {
				outcomes[f.JiraFilterID] = FilterOutcomeNoCandidates
			}
		} else {
			outcomes[f.JiraFilterID] = FilterOutcomeNotEvaluated
		}
	}

	return found, outcomes, nil
}

func (s *Service) issueToRecommendation(issue jira.Issue, cat config.CategoryConfig, f config.FilterConfig, accountID string) Recommendation {
	hours, isDefault := s.estimateHours(issue.Fields.TimeOriginalEstimate)
	assignment := AssignmentUnassigned
	if issue.Fields.Assignee != nil && issue.Fields.Assignee.AccountID == accountID {
		assignment = AssignmentAssignedToUser
	}

	return Recommendation{
		Key:               issue.Key,
		Summary:           issue.Fields.Summary,
		URL:               s.issueURL(issue.Key),
		CategoryID:        cat.ID,
		CategoryName:      cat.Name,
		FilterName:        f.Name,
		EstimateHours:     roundTwoDecimals(hours),
		EstimateIsDefault: isDefault,
		AssignmentStatus:  assignment,
		Priority:          namedValue(issue.Fields.Priority),
		IssueType:         namedValue(issue.Fields.IssueType),
		Status:            namedValue(issue.Fields.Status),
	}
}

// Recommend computes the engineer's WIP tasks, category quota evaluations, primary recommendation,
// and up to MaxUpcomingTasks ordered follow-up candidates.
func (s *Service) Recommend(ctx context.Context, accountID string) (RecommendationResult, error) {
	activeTasks, err := s.FetchEngineerWIP(ctx, accountID)
	if err != nil {
		return RecommendationResult{}, err
	}

	const totalWanted = 1 + MaxUpcomingTasks
	orderedCategories := s.cfg.OrderedCategories()
	candidates := make([]Recommendation, 0, totalWanted)
	seenKeys := make(map[string]struct{}, totalWanted)
	evaluations := make([]CategoryEvaluation, 0, len(orderedCategories))
	selectedPrimary := false

	for _, cat := range orderedCategories {
		var limitPtr *float64
		if cat.MaxCapacityPercent != nil {
			l := roundTwoDecimals(s.limitHours(*cat.MaxCapacityPercent))
			limitPtr = &l
		}

		if selectedPrimary {
			evaluations = append(evaluations, CategoryEvaluation{
				CategoryID:         cat.ID,
				CategoryName:       cat.Name,
				Priority:           cat.Priority,
				MaxCapacityPercent: floatPtrCopy(cat.MaxCapacityPercent),
				LimitHours:         limitPtr,
				ConsumedHours:      nil,
				IsExhausted:        false,
				Outcome:            OutcomeNotEvaluated,
				Filters:            s.categoryFilterLinks(cat, nil),
			})

			if len(candidates) < totalWanted {
				if cat.MaxCapacityPercent != nil {
					metrics, err := s.EvaluateCategoryQuota(ctx, cat)
					if err != nil {
						return RecommendationResult{}, err
					}
					if metrics.IsExhausted {
						continue
					}
				}
				more, err := s.FindCandidates(ctx, cat, accountID, totalWanted-len(candidates), seenKeys)
				if err != nil {
					return RecommendationResult{}, err
				}
				candidates = append(candidates, more...)
			}
			continue
		}

		eval := CategoryEvaluation{
			CategoryID:         cat.ID,
			CategoryName:       cat.Name,
			Priority:           cat.Priority,
			MaxCapacityPercent: floatPtrCopy(cat.MaxCapacityPercent),
			LimitHours:         limitPtr,
			Filters:            s.categoryFilterLinks(cat, nil),
		}

		if cat.MaxCapacityPercent != nil {
			metrics, err := s.EvaluateCategoryQuota(ctx, cat)
			if err != nil {
				return RecommendationResult{}, err
			}
			consumed := metrics.ConsumedHours
			eval.ConsumedHours = &consumed
			eval.IsExhausted = metrics.IsExhausted
			eval.QuotaIssues = metrics.Issues
			if metrics.IsExhausted {
				eval.Outcome = OutcomeQuotaExhausted
				evaluations = append(evaluations, eval)
				continue
			}
		}

		catCandidates, filterOutcomes, err := s.findCandidatesWithOutcomes(ctx, cat, accountID, totalWanted, seenKeys)
		if err != nil {
			return RecommendationResult{}, err
		}
		eval.Filters = s.categoryFilterLinks(cat, filterOutcomes)
		if len(catCandidates) > 0 {
			selectedPrimary = true
			candidates = append(candidates, catCandidates...)
			eval.Outcome = OutcomeSelected
		} else {
			eval.Outcome = OutcomeNoCandidates
		}
		evaluations = append(evaluations, eval)
	}

	if len(candidates) == 0 {
		return RecommendationResult{
			Status:              StatusEmptyBacklog,
			AccountID:           accountID,
			ActiveTasks:         activeTasks,
			Recommendation:      nil,
			UpcomingTasks:       make([]Recommendation, 0),
			CategoryEvaluations: evaluations,
		}, nil
	}

	primary := candidates[0]
	upcoming := make([]Recommendation, 0, MaxUpcomingTasks)
	if len(candidates) > 1 {
		end := len(candidates)
		if end > totalWanted {
			end = totalWanted
		}
		upcoming = append(upcoming, candidates[1:end]...)
	}

	return RecommendationResult{
		Status:              StatusRecommended,
		AccountID:           accountID,
		ActiveTasks:         activeTasks,
		Recommendation:      &primary,
		UpcomingTasks:       upcoming,
		CategoryEvaluations: evaluations,
	}, nil
}

func (s *Service) estimateHours(seconds *int64) (float64, bool) {
	if seconds == nil {
		return s.cfg.Jira.DefaultEstimateHours, true
	}
	return float64(*seconds) / 3600.0, false
}

func (s *Service) limitHours(percent float64) float64 {
	return s.cfg.Team.TotalCapacityHours * (percent / 100.0)
}

func (s *Service) issueURL(key string) string {
	return s.jiraBaseURL + "/browse/" + key
}

func (s *Service) filterURL(filterID int) string {
	return fmt.Sprintf("%s/issues/?filter=%d", s.jiraBaseURL, filterID)
}

func (s *Service) categoryFilterLinks(cat config.CategoryConfig, outcomes map[int]FilterOutcome) []CategoryFilterLink {
	ordered := cat.OrderedFilters()
	links := make([]CategoryFilterLink, 0, len(ordered))
	for _, f := range ordered {
		outcome := FilterOutcomeNotEvaluated
		if outcomes != nil {
			if o, ok := outcomes[f.JiraFilterID]; ok && o != "" {
				outcome = o
			}
		}
		links = append(links, CategoryFilterLink{
			ID:           f.ID,
			Name:         f.Name,
			JiraFilterID: f.JiraFilterID,
			Priority:     f.Priority,
			URL:          s.filterURL(f.JiraFilterID),
			Outcome:      outcome,
		})
	}
	return links
}

func namedValue(f *jira.NamedField) string {
	if f == nil {
		return ""
	}
	return f.Name
}

func makeStatusSet(statuses []string) map[string]struct{} {
	set := make(map[string]struct{}, len(statuses))
	for _, s := range statuses {
		set[strings.ToLower(s)] = struct{}{}
	}
	return set
}

func floatPtrCopy(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func roundTwoDecimals(v float64) float64 {
	return math.Round(v*100) / 100
}

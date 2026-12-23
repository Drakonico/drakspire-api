// Package engine implements the priority- and quota-aware Jira task
// recommendation rules.
//
// All Jira Cloud reads go through the [jira.Client] interface, keeping the
// rule engine deterministic and testable without network access.
//
// # Recommendation Flow
//
// Calling [Service.Recommend] for an engineer's accountID executes four stages:
//
//  1. Cross-category WIP check — [Service.FetchEngineerWIP] queries every
//     configured category and saved filter in priority order for in-progress
//     issues assigned to accountID, deduplicating by issue key.
//  2. Quota evaluation — Categories are evaluated in ascending priority order.
//     When max_capacity_percent is set, [Service.EvaluateCategoryQuota] sums
//     deduplicated hours from in-progress issues and issues completed within
//     the configured quota window. Categories with consumed_hours >= limit_hours
//     are marked [OutcomeQuotaExhausted] and skipped.
//  3. Candidate selection — For eligible categories, saved filters are evaluated
//     in ascending priority order while preserving each filter's ORDER BY clause.
//     The first unseen candidate becomes the primary [Recommendation], and up to
//     [MaxUpcomingTasks] subsequent unique eligible candidates populate
//     upcoming_tasks.
//  4. Strict no-fallback rule — Categories skipped due to exhausted quotas are
//     never revisited. When no eligible candidate exists, [Service.Recommend]
//     returns [StatusEmptyBacklog] with a nil Recommendation.
//
// # Concurrency
//
// [Service] holds immutable configuration after construction and is safe for
// concurrent use by multiple goroutines when backed by a thread-safe
// [jira.Client].
package engine

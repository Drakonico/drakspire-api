// Package jira provides a strictly read-only Jira Cloud REST API v3 client
// and a deterministic in-memory mock implementation.
//
// # Read-Only Contract
//
// [HTTPClient] intentionally issues only read-only Jira Cloud requests:
//
//   - GET /rest/api/3/filter/{id} — fetch saved filter JQL and metadata.
//   - GET /rest/api/3/group/member — list active Atlassian group members.
//   - POST /rest/api/3/search/jql — read-only issue search with explicit fields.
//
// No endpoints that create, update, transition, or delete Jira data are exposed.
//
// # Ordering, Pagination, and Caching
//
// Saved filters often carry an ORDER BY clause that can be dropped or conflict
// when additional predicates are appended. [ExtractOrderBy] parses the trailing
// top-level ORDER BY clause (ignoring quoted strings and parenthesized groups)
// so callers can reapply it to candidate queries.
//
// Issue searches use cursor pagination (nextPageToken / isLast, page size 100,
// capped at 100 pages). Group member queries use offset pagination (page size
// 50, capped at 100 pages). Outbound requests default to a 15s timeout, and
// filter and group responses are cached in memory for 5m by default.
//
// # Error Taxonomy
//
// Failures are returned as [*APIError] values classified by [ErrorKind]
// ([KindAuthFailed], [KindFilterNotFound], [KindFilterForbidden],
// [KindInvalidQuery], [KindUpstream]), inspectable via errors.As.
//
// # Testing and Mock Mode
//
// Callers depend on the [Client] interface. [NewMockClient] returns a
// deterministic [MockClient] backed by a shared in-memory dataset that evaluates
// JQL clauses, field projection, and ORDER BY sorting for JIRA_MODE=mock and tests.
package jira

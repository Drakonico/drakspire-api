package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPTimeout  = 15 * time.Second
	defaultCacheTTL     = 5 * time.Minute
	searchPageSize      = 100
	groupMemberPageSize = 50
	maxSearchPages      = 100
	maxGroupMemberPages = 100
	maxErrorBodyBytes   = 64 * 1024
)

// Client abstracts strictly read-only Jira Cloud REST API v3 operations so the
// recommendation engine remains deterministic and testable without network I/O.
// Implementations must be safe for concurrent use, honor ctx cancellation, and
// report Jira-layer failures as *APIError values classified by ErrorKind.
type Client interface {
	// GetFilter retrieves a saved Jira filter by ID along with its extracted
	// trailing top-level ORDER BY clause.
	GetFilter(ctx context.Context, filterID int) (Filter, error)

	// SearchJQL executes a single cursor-paginated page query against
	// POST /rest/api/3/search/jql using the requested field projection.
	SearchJQL(ctx context.Context, req SearchRequest) (SearchResponse, error)

	// SearchAllJQL retrieves every issue matching jql across cursor pages up to
	// the configured safety cap (100 pages of 100 issues).
	SearchAllJQL(ctx context.Context, jql string, fields []string) ([]Issue, error)

	// GetGroupMembers lists active Atlassian users belonging to groupID.
	GetGroupMembers(ctx context.Context, groupID string) ([]User, error)
}

// HTTPClient is the strictly read-only Jira Cloud REST API v3 client.
// It only issues GET /rest/api/3/filter/{id}, GET /rest/api/3/group/member,
// and read-only POST /rest/api/3/search/jql requests.
type HTTPClient struct {
	baseURL     string
	email       string
	apiToken    string
	httpClient  *http.Client
	filterCache *ttlCache[int, Filter]
	groupCache  *ttlCache[string, []User]
}

// Option customizes HTTPClient construction.
type Option func(*HTTPClient)

// WithHTTPClient overrides the underlying *http.Client used for Jira requests.
// A nil argument is ignored, keeping the default client (15s timeout).
func WithHTTPClient(hc *http.Client) Option {
	return func(c *HTTPClient) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithCacheTTL configures the in-memory TTL for saved filter and group member
// caches. A non-positive ttl effectively disables caching.
func WithCacheTTL(ttl time.Duration) Option {
	return func(c *HTTPClient) {
		c.filterCache = newTTLCache[int, Filter](ttl, nil)
		c.groupCache = newTTLCache[string, []User](ttl, nil)
	}
}

// NewHTTPClient constructs a strictly read-only Jira Cloud v3 HTTP client
// authenticating with HTTP Basic Auth (email and classic API token).
// Trailing slashes are trimmed from baseURL. By default, outbound requests use
// a 15s timeout and filter/group responses are cached in memory for 5m.
func NewHTTPClient(baseURL, email, apiToken string, opts ...Option) *HTTPClient {
	c := &HTTPClient{
		baseURL:     strings.TrimRight(baseURL, "/"),
		email:       email,
		apiToken:    apiToken,
		httpClient:  &http.Client{Timeout: defaultHTTPTimeout},
		filterCache: newTTLCache[int, Filter](defaultCacheTTL, nil),
		groupCache:  newTTLCache[string, []User](defaultCacheTTL, nil),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

type filterWireResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	JQL  string `json:"jql"`
}

type groupMemberWireUser struct {
	AccountID   string            `json:"accountId"`
	DisplayName string            `json:"displayName"`
	AccountType string            `json:"accountType"`
	Active      bool              `json:"active"`
	AvatarURLs  map[string]string `json:"avatarUrls"`
}

type groupMemberWireResponse struct {
	StartAt    int                   `json:"startAt"`
	MaxResults int                   `json:"maxResults"`
	Total      int                   `json:"total"`
	IsLast     bool                  `json:"isLast"`
	Values     []groupMemberWireUser `json:"values"`
}

type jiraErrorWireResponse struct {
	ErrorMessages []string          `json:"errorMessages"`
	Errors        map[string]string `json:"errors"`
}

// GetFilter retrieves a saved Jira filter by ID and extracts its trailing ORDER BY clause.
// Results are cached in memory for the configured TTL.
func (c *HTTPClient) GetFilter(ctx context.Context, filterID int) (out Filter, retErr error) {
	if cached, ok := c.filterCache.get(filterID); ok {
		return cached, nil
	}

	endpoint := fmt.Sprintf("%s/rest/api/3/filter/%d", c.baseURL, filterID)
	req, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Filter{}, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Filter{}, &APIError{
			Kind:     KindUpstream,
			FilterID: filterID,
			Message:  "failed to reach Jira Cloud while fetching filter",
			Err:      err,
		}
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil && retErr == nil {
			retErr = &APIError{
				Kind:     KindUpstream,
				FilterID: filterID,
				Message:  "failed to close Jira filter response",
				Err:      closeErr,
			}
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return Filter{}, c.parseFilterError(resp, filterID)
	}

	var wire filterWireResponse
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return Filter{}, &APIError{
			Kind:     KindUpstream,
			FilterID: filterID,
			Message:  "failed to decode Jira filter response",
			Err:      err,
		}
	}

	filter := Filter{
		ID:      filterID,
		Name:    wire.Name,
		JQL:     wire.JQL,
		OrderBy: ExtractOrderBy(wire.JQL),
	}
	c.filterCache.set(filterID, filter)
	return filter, nil
}

// SearchJQL executes a single page query against POST /rest/api/3/search/jql.
func (c *HTTPClient) SearchJQL(ctx context.Context, reqBody SearchRequest) (result SearchResponse, retErr error) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return SearchResponse{}, fmt.Errorf("marshal search request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/rest/api/3/search/jql", c.baseURL)
	req, err := c.newRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return SearchResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return SearchResponse{}, &APIError{
			Kind:    KindUpstream,
			Message: "failed to reach Jira Cloud while searching issues",
			Err:     err,
		}
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil && retErr == nil {
			retErr = &APIError{
				Kind:    KindUpstream,
				Message: "failed to close Jira search response",
				Err:     closeErr,
			}
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return SearchResponse{}, c.parseSearchError(resp)
	}

	var out SearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SearchResponse{}, &APIError{
			Kind:    KindUpstream,
			Message: "failed to decode Jira search response",
			Err:     err,
		}
	}
	if out.Issues == nil {
		out.Issues = []Issue{}
	}
	return out, nil
}

// SearchAllJQL retrieves all issues matching a JQL query using nextPageToken cursor pagination.
func (c *HTTPClient) SearchAllJQL(ctx context.Context, jql string, fields []string) ([]Issue, error) {
	var all []Issue
	nextToken := ""

	for page := 0; page < maxSearchPages; page++ {
		resp, err := c.SearchJQL(ctx, SearchRequest{
			JQL:           jql,
			Fields:        fields,
			MaxResults:    searchPageSize,
			NextPageToken: nextToken,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, resp.Issues...)

		if resp.IsLast || resp.NextPageToken == "" {
			return all, nil
		}
		nextToken = resp.NextPageToken
	}

	return nil, &APIError{
		Kind:    KindUpstream,
		Message: fmt.Sprintf("exceeded maximum search pagination limit (%d pages)", maxSearchPages),
	}
}

// GetGroupMembers retrieves active Atlassian users from a Jira Cloud group using offset pagination.
func (c *HTTPClient) GetGroupMembers(ctx context.Context, groupID string) ([]User, error) {
	if cached, ok := c.groupCache.get(groupID); ok {
		out := make([]User, len(cached))
		copy(out, cached)
		return out, nil
	}

	var members []User
	startAt := 0

	for page := 0; page < maxGroupMemberPages; page++ {
		q := url.Values{}
		q.Set("groupId", groupID)
		q.Set("includeInactiveUsers", "false")
		q.Set("startAt", strconv.Itoa(startAt))
		q.Set("maxResults", strconv.Itoa(groupMemberPageSize))

		endpoint := fmt.Sprintf("%s/rest/api/3/group/member?%s", c.baseURL, q.Encode())
		req, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, &APIError{
				Kind:    KindUpstream,
				Message: "failed to reach Jira Cloud while fetching group members",
				Err:     err,
			}
		}

		if resp.StatusCode != http.StatusOK {
			apiErr := c.parseGenericError(resp, "failed to fetch Jira group members")
			if closeErr := resp.Body.Close(); closeErr != nil {
				return nil, fmt.Errorf("%w: close response body: %w", apiErr, closeErr)
			}
			return nil, apiErr
		}

		var wire groupMemberWireResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&wire)
		closeErr := resp.Body.Close()
		if decodeErr != nil {
			return nil, &APIError{
				Kind:    KindUpstream,
				Message: "failed to decode Jira group members response",
				Err:     decodeErr,
			}
		}
		if closeErr != nil {
			return nil, &APIError{
				Kind:    KindUpstream,
				Message: "failed to close Jira group members response",
				Err:     closeErr,
			}
		}

		for _, u := range wire.Values {
			if !u.Active || (u.AccountType != "" && u.AccountType != "atlassian") {
				continue
			}
			avatar := ""
			if u.AvatarURLs != nil {
				avatar = u.AvatarURLs["48x48"]
			}
			members = append(members, User{
				AccountID:   u.AccountID,
				DisplayName: u.DisplayName,
				AccountType: u.AccountType,
				Active:      u.Active,
				AvatarURL:   avatar,
			})
		}

		if wire.IsLast || len(wire.Values) == 0 {
			cachedCopy := make([]User, len(members))
			copy(cachedCopy, members)
			c.groupCache.set(groupID, cachedCopy)
			return members, nil
		}
		startAt += len(wire.Values)
	}

	return nil, &APIError{
		Kind:    KindUpstream,
		Message: fmt.Sprintf("exceeded maximum group member pagination limit (%d pages)", maxGroupMemberPages),
	}
}

func (c *HTTPClient) newRequest(ctx context.Context, method, endpoint string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("create Jira request: %w", err)
	}
	req.SetBasicAuth(c.email, c.apiToken)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (c *HTTPClient) readJiraMessages(resp *http.Response) []string {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	if err != nil || len(body) == 0 {
		return nil
	}
	var wire jiraErrorWireResponse
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil
	}
	msgs := make([]string, 0, len(wire.ErrorMessages)+len(wire.Errors))
	msgs = append(msgs, wire.ErrorMessages...)
	for k, v := range wire.Errors {
		msgs = append(msgs, fmt.Sprintf("%s: %s", k, v))
	}
	return msgs
}

func (c *HTTPClient) parseFilterError(resp *http.Response, filterID int) error {
	msgs := c.readJiraMessages(resp)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return &APIError{
			Kind:         KindAuthFailed,
			StatusCode:   resp.StatusCode,
			FilterID:     filterID,
			Message:      "Jira Cloud rejected the service account credentials",
			JiraMessages: msgs,
		}
	case http.StatusForbidden:
		return &APIError{
			Kind:         KindFilterForbidden,
			StatusCode:   resp.StatusCode,
			FilterID:     filterID,
			Message:      fmt.Sprintf("Jira filter %d is private or the service account lacks permission to access it", filterID),
			JiraMessages: msgs,
		}
	case http.StatusNotFound:
		return &APIError{
			Kind:         KindFilterNotFound,
			StatusCode:   resp.StatusCode,
			FilterID:     filterID,
			Message:      fmt.Sprintf("Jira filter %d was not found or is not visible to the service account", filterID),
			JiraMessages: msgs,
		}
	case http.StatusBadRequest:
		// Jira Cloud sometimes returns 400 when a filter ID is inaccessible or invalid.
		kind := KindFilterNotFound
		msg := fmt.Sprintf("Jira filter %d could not be accessed (invalid ID or private filter)", filterID)
		joined := strings.ToLower(strings.Join(msgs, " "))
		if strings.Contains(joined, "permission") || strings.Contains(joined, "private") || strings.Contains(joined, "share") {
			kind = KindFilterForbidden
			msg = fmt.Sprintf("Jira filter %d is private or the service account lacks permission to access it", filterID)
		}
		return &APIError{
			Kind:         kind,
			StatusCode:   resp.StatusCode,
			FilterID:     filterID,
			Message:      msg,
			JiraMessages: msgs,
		}
	default:
		return &APIError{
			Kind:         KindUpstream,
			StatusCode:   resp.StatusCode,
			FilterID:     filterID,
			Message:      fmt.Sprintf("Jira Cloud returned HTTP %d while fetching filter %d", resp.StatusCode, filterID),
			JiraMessages: msgs,
		}
	}
}

func (c *HTTPClient) parseSearchError(resp *http.Response) error {
	msgs := c.readJiraMessages(resp)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return &APIError{
			Kind:         KindAuthFailed,
			StatusCode:   resp.StatusCode,
			Message:      "Jira Cloud rejected the service account credentials",
			JiraMessages: msgs,
		}
	case http.StatusForbidden:
		return &APIError{
			Kind:         KindFilterForbidden,
			StatusCode:   resp.StatusCode,
			Message:      "service account lacks permission to execute this JQL query or access the referenced filter",
			JiraMessages: msgs,
		}
	case http.StatusBadRequest:
		return &APIError{
			Kind:         KindInvalidQuery,
			StatusCode:   resp.StatusCode,
			Message:      "Jira Cloud rejected the JQL query (ensure saved filters are bounded and status/date field names are valid)",
			JiraMessages: msgs,
		}
	default:
		return &APIError{
			Kind:         KindUpstream,
			StatusCode:   resp.StatusCode,
			Message:      fmt.Sprintf("Jira Cloud returned HTTP %d while searching issues", resp.StatusCode),
			JiraMessages: msgs,
		}
	}
}

func (c *HTTPClient) parseGenericError(resp *http.Response, fallback string) error {
	msgs := c.readJiraMessages(resp)
	kind := KindUpstream
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		kind = KindAuthFailed
	case http.StatusForbidden:
		kind = KindFilterForbidden
	}
	return &APIError{
		Kind:         kind,
		StatusCode:   resp.StatusCode,
		Message:      fmt.Sprintf("%s (HTTP %d)", fallback, resp.StatusCode),
		JiraMessages: msgs,
	}
}

package config

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// JiraModeLive connects to Jira Cloud REST API v3 using service account credentials.
	JiraModeLive = "jira"
	// JiraModeMock runs the engine against an in-memory deterministic mock Jira client.
	JiraModeMock = "mock"

	// QuotaWindowWeekly scopes completed issues using JQL startOfWeek().
	QuotaWindowWeekly = "weekly"
	// QuotaWindowMonthly scopes completed issues using JQL startOfMonth().
	QuotaWindowMonthly = "monthly"
	// QuotaWindowRollingDays scopes completed issues using JQL -<N>d.
	QuotaWindowRollingDays = "rolling_days"

	defaultConfigPath        = "config.yaml"
	defaultExampleConfigPath = "config.example.yaml"
	defaultMockJiraBaseURL   = "https://mock-jira.example.atlassian.net"
	defaultPort              = "8080"
	defaultCORSAllowedOrigin = "http://localhost:4321,http://127.0.0.1:4321"
	defaultLogLevel          = "info"
)

var doneDateFieldPattern = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_]*|cf\[\d+\])$`)

// EnvConfig holds runtime configuration and secrets loaded strictly from environment variables.
type EnvConfig struct {
	JiraMode          string
	JiraBaseURL       string
	JiraEmail         string
	JiraAPIToken      string
	ConfigPath        string
	Port              string
	CORSAllowedOrigin string
	LogLevel          string
}

// Config represents the generic YAML configuration model for the recommendation engine.
type Config struct {
	Team       TeamConfig                `yaml:"team"`
	Jira       JiraConfig                `yaml:"jira"`
	Categories map[string]CategoryConfig `yaml:"categories"`
}

// TeamConfig defines static capacity, quota window, and engineer membership sources.
type TeamConfig struct {
	TotalCapacityHours float64           `yaml:"total_capacity_hours"`
	QuotaWindow        QuotaWindowConfig `yaml:"quota_window"`
	JiraGroupID        string            `yaml:"jira_group_id"`
	Members            []MemberConfig    `yaml:"members"`
}

// QuotaWindowConfig configures the lookback window for done_statuses quota calculation.
type QuotaWindowConfig struct {
	Type        string `yaml:"type"`
	RollingDays int    `yaml:"rolling_days"`
}

// MemberConfig represents a fallback team member entry in config.yaml.
type MemberConfig struct {
	DisplayName string `yaml:"display_name"`
	AccountID   string `yaml:"account_id"`
}

// JiraConfig defines workflow status mappings, date field, and estimate defaults.
type JiraConfig struct {
	TodoStatuses         []string `yaml:"todo_statuses"`
	InProgressStatuses   []string `yaml:"in_progress_statuses"`
	DoneStatuses         []string `yaml:"done_statuses"`
	DoneDateField        string   `yaml:"done_date_field"`
	DefaultEstimateHours float64  `yaml:"default_estimate_hours"`
}

// CategoryConfig defines a work category keyed by ID in config.yaml and ordered by ascending Priority.
type CategoryConfig struct {
	ID                 string                  `yaml:"-"`
	Priority           int                     `yaml:"priority"`
	Name               string                  `yaml:"name"`
	MaxCapacityPercent *float64                `yaml:"max_capacity_percent"`
	Filters            map[string]FilterConfig `yaml:"filters"`
}

// OrderedCategories returns all configured categories sorted strictly by ascending Priority
// (lower integer = higher priority), breaking ties deterministically by ID.
func (c *Config) OrderedCategories() []CategoryConfig {
	ordered := make([]CategoryConfig, 0, len(c.Categories))
	for id, cat := range c.Categories {
		if cat.ID == "" {
			cat.ID = id
		}
		ordered = append(ordered, cat)
	}
	slices.SortFunc(ordered, func(a, b CategoryConfig) int {
		if n := cmp.Compare(a.Priority, b.Priority); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return ordered
}

// FilterConfig references a saved Jira filter keyed by ID inside a category and ordered by ascending Priority.
type FilterConfig struct {
	ID           string `yaml:"-"`
	Priority     int    `yaml:"priority"`
	Name         string `yaml:"name"`
	JiraFilterID int    `yaml:"jira_filter_id"`
}

// OrderedFilters returns the category's filters sorted strictly by ascending Priority
// (lower integer = higher priority), breaking ties deterministically by ID.
func (c CategoryConfig) OrderedFilters() []FilterConfig {
	ordered := make([]FilterConfig, 0, len(c.Filters))
	for id, f := range c.Filters {
		if f.ID == "" {
			f.ID = id
		}
		ordered = append(ordered, f)
	}
	slices.SortFunc(ordered, func(a, b FilterConfig) int {
		if n := cmp.Compare(a.Priority, b.Priority); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return ordered
}

// LoadEnv loads and validates Jira credentials and server settings strictly from
// environment variables.
//
// In JiraModeLive (the default when JIRA_MODE is empty), JIRA_BASE_URL,
// JIRA_EMAIL, and JIRA_API_TOKEN are required. In JiraModeMock, credentials are
// optional, JIRA_BASE_URL defaults to a synthetic placeholder URL, and
// CONFIG_PATH falls back to config.example.yaml if config.yaml is absent.
// PORT defaults to "8080" and CORS_ALLOWED_ORIGIN defaults to
// "http://localhost:4321,http://127.0.0.1:4321".
//
// Returns a joined error describing every missing or invalid variable.
func LoadEnv() (EnvConfig, error) {
	jiraMode := strings.ToLower(strings.TrimSpace(os.Getenv("JIRA_MODE")))
	if jiraMode == "" {
		jiraMode = JiraModeLive
	}

	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("JIRA_BASE_URL")), "/")
	email := strings.TrimSpace(os.Getenv("JIRA_EMAIL"))
	apiToken := strings.TrimSpace(os.Getenv("JIRA_API_TOKEN"))
	configPath := strings.TrimSpace(os.Getenv("CONFIG_PATH"))
	port := strings.TrimSpace(os.Getenv("PORT"))
	corsOrigin := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGIN"))
	logLevel := strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL")))

	if port == "" {
		port = defaultPort
	}
	if corsOrigin == "" {
		corsOrigin = defaultCORSAllowedOrigin
	}
	var errs []error
	switch logLevel {
	case "":
		logLevel = defaultLogLevel
	case "warning":
		logLevel = "warn"
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL %q must be one of: debug, info, warn, error", logLevel))
	}
	if jiraMode != JiraModeLive && jiraMode != JiraModeMock {
		errs = append(errs, fmt.Errorf("JIRA_MODE %q must be one of: %s, %s", jiraMode, JiraModeLive, JiraModeMock))
	}

	if jiraMode == JiraModeMock {
		if baseURL == "" {
			baseURL = defaultMockJiraBaseURL
		} else {
			parsed, err := url.Parse(baseURL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				errs = append(errs, fmt.Errorf("JIRA_BASE_URL must be a valid http or https URL: %q", baseURL))
			}
		}
		if configPath == "" {
			configPath = resolveMockConfigPath()
		}
	} else {
		if configPath == "" {
			configPath = defaultConfigPath
		}
		if baseURL == "" {
			errs = append(errs, errors.New("JIRA_BASE_URL is required"))
		} else {
			parsed, err := url.Parse(baseURL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				errs = append(errs, fmt.Errorf("JIRA_BASE_URL must be a valid http or https URL: %q", baseURL))
			}
		}
		if email == "" {
			errs = append(errs, errors.New("JIRA_EMAIL is required"))
		}
		if apiToken == "" {
			errs = append(errs, errors.New("JIRA_API_TOKEN is required"))
		}
	}

	if err := errors.Join(errs...); err != nil {
		return EnvConfig{}, err
	}

	return EnvConfig{
		JiraMode:          jiraMode,
		JiraBaseURL:       baseURL,
		JiraEmail:         email,
		JiraAPIToken:      apiToken,
		ConfigPath:        configPath,
		Port:              port,
		CORSAllowedOrigin: corsOrigin,
		LogLevel:          logLevel,
	}, nil
}

func resolveMockConfigPath() string {
	if _, err := os.Stat(defaultConfigPath); err == nil {
		return defaultConfigPath
	}
	if _, err := os.Stat(defaultExampleConfigPath); err == nil {
		return defaultExampleConfigPath
	}
	return defaultConfigPath
}

// LoadFile opens path, strictly decodes YAML (rejecting unknown keys), and
// validates all configuration invariants before returning.
func LoadFile(path string) (cfg *Config, retErr error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config file %q: %w", path, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil && retErr == nil {
			retErr = fmt.Errorf("close config file %q: %w", path, closeErr)
		}
	}()

	parsed, err := Parse(file)
	if err != nil {
		return nil, fmt.Errorf("load config file %q: %w", path, err)
	}
	return parsed, nil
}

// Parse strictly decodes YAML from r (rejecting unknown fields), populates
// map-key IDs on categories and filters, and runs Config.Validate.
func Parse(r io.Reader) (*Config, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)

	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode yaml: %w", err)
	}
	for id, cat := range cfg.Categories {
		cat.ID = id
		for fid, f := range cat.Filters {
			f.ID = fid
			cat.Filters[fid] = f
		}
		cfg.Categories[id] = cat
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate verifies every configuration invariant required by the engine,
// including positive capacity, valid quota window, non-empty workflow status
// lists, allowlisted done_date_field syntax, and unique positive priorities
// for both categories and per-category filters.
//
// Returns a joined error listing every validation failure found.
func (c *Config) Validate() error {
	var errs []error

	if c.Team.TotalCapacityHours <= 0 {
		errs = append(errs, errors.New("team.total_capacity_hours must be greater than 0"))
	}

	switch c.Team.QuotaWindow.Type {
	case QuotaWindowWeekly, QuotaWindowMonthly:
		// Valid without additional fields.
	case QuotaWindowRollingDays:
		if c.Team.QuotaWindow.RollingDays <= 0 {
			errs = append(errs, errors.New("team.quota_window.rolling_days must be greater than 0 when type is rolling_days"))
		}
	default:
		errs = append(errs, fmt.Errorf("team.quota_window.type %q must be one of: weekly, monthly, rolling_days", c.Team.QuotaWindow.Type))
	}

	for i, m := range c.Team.Members {
		if strings.TrimSpace(m.AccountID) == "" {
			errs = append(errs, fmt.Errorf("team.members[%d].account_id is required", i))
		}
		if strings.TrimSpace(m.DisplayName) == "" {
			errs = append(errs, fmt.Errorf("team.members[%d].display_name is required", i))
		}
	}

	errs = append(errs, validateStatusList("jira.todo_statuses", c.Jira.TodoStatuses)...)
	errs = append(errs, validateStatusList("jira.in_progress_statuses", c.Jira.InProgressStatuses)...)
	errs = append(errs, validateStatusList("jira.done_statuses", c.Jira.DoneStatuses)...)

	if !doneDateFieldPattern.MatchString(c.Jira.DoneDateField) {
		errs = append(errs, fmt.Errorf("jira.done_date_field %q must be a valid field identifier or cf[N]", c.Jira.DoneDateField))
	}
	if c.Jira.DefaultEstimateHours < 0 {
		errs = append(errs, errors.New("jira.default_estimate_hours must be greater than or equal to 0"))
	}

	if len(c.Categories) == 0 {
		errs = append(errs, errors.New("categories must contain at least one category"))
	}

	keys := make([]string, 0, len(c.Categories))
	for id := range c.Categories {
		keys = append(keys, id)
	}
	sort.Strings(keys)

	seenPriorities := make(map[int]string, len(c.Categories))
	for _, id := range keys {
		cat := c.Categories[id]
		prefix := fmt.Sprintf("categories.%s", id)
		if strings.TrimSpace(id) == "" {
			errs = append(errs, errors.New("categories key must not be empty"))
		}

		if cat.Priority <= 0 {
			errs = append(errs, fmt.Errorf("%s.priority must be greater than 0", prefix))
		} else if existingID, exists := seenPriorities[cat.Priority]; exists {
			errs = append(errs, fmt.Errorf("%s.priority %d is duplicated with category %q", prefix, cat.Priority, existingID))
		} else {
			seenPriorities[cat.Priority] = id
		}

		if strings.TrimSpace(cat.Name) == "" {
			errs = append(errs, fmt.Errorf("%s.name is required", prefix))
		}
		if cat.MaxCapacityPercent != nil {
			p := *cat.MaxCapacityPercent
			if p < 0 || p > 100 {
				errs = append(errs, fmt.Errorf("%s.max_capacity_percent must be between 0 and 100, got %v", prefix, p))
			}
		}
		if len(cat.Filters) == 0 {
			errs = append(errs, fmt.Errorf("%s.filters must contain at least one filter", prefix))
		}
		filterKeys := make([]string, 0, len(cat.Filters))
		for fid := range cat.Filters {
			filterKeys = append(filterKeys, fid)
		}
		sort.Strings(filterKeys)

		seenFilterPriorities := make(map[int]string, len(cat.Filters))
		for _, fid := range filterKeys {
			f := cat.Filters[fid]
			fPrefix := fmt.Sprintf("%s.filters.%s", prefix, fid)
			if strings.TrimSpace(fid) == "" {
				errs = append(errs, fmt.Errorf("%s.filters key must not be empty", prefix))
			}
			if f.Priority <= 0 {
				errs = append(errs, fmt.Errorf("%s.priority must be greater than 0", fPrefix))
			} else if existingID, exists := seenFilterPriorities[f.Priority]; exists {
				errs = append(errs, fmt.Errorf("%s.priority %d is duplicated with filter %q", fPrefix, f.Priority, existingID))
			} else {
				seenFilterPriorities[f.Priority] = fid
			}
			if strings.TrimSpace(f.Name) == "" {
				errs = append(errs, fmt.Errorf("%s.name is required", fPrefix))
			}
			if f.JiraFilterID <= 0 {
				errs = append(errs, fmt.Errorf("%s.jira_filter_id must be greater than 0", fPrefix))
			}
		}
	}

	return errors.Join(errs...)
}

func validateStatusList(field string, statuses []string) []error {
	if len(statuses) == 0 {
		return []error{fmt.Errorf("%s must contain at least one status", field)}
	}
	var errs []error
	for i, s := range statuses {
		if strings.TrimSpace(s) == "" {
			errs = append(errs, fmt.Errorf("%s[%d] must not be empty", field, i))
		}
	}
	return errs
}

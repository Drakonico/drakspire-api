package config_test

import (
	"strings"
	"testing"

	"github.com/drakonico/drakspire-api/internal/config"
)

const validYAML = `
team:
  total_capacity_hours: 160
  quota_window:
    type: "weekly"
  jira_group_id: "group-123"
  members:
    - display_name: "Alex Rivera"
      account_id: "acc-1"
jira:
  todo_statuses:
    - "To Do"
    - "Ready for Dev"
  in_progress_statuses:
    - "In Progress"
  done_statuses:
    - "Done"
  done_date_field: "resolutiondate"
  default_estimate_hours: 2
categories:
  projects:
    priority: 30
    name: "Initiatives & Projects"
    max_capacity_percent: null
    filters:
      prioritized_backlog:
        priority: 1
        name: "Prioritized Backlog"
        jira_filter_id: 10010
  bau:
    priority: 10
    name: "Operations / BAU"
    max_capacity_percent: 20
    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001
  zero-cap:
    priority: 20
    name: "Paused Category"
    max_capacity_percent: 0
    filters:
      paused_filter:
        priority: 1
        name: "Paused Filter"
        jira_filter_id: 10002
`

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		wantErr   string
		checkFunc func(t *testing.T, cfg *config.Config)
	}{
		{
			name:  "valid config preserves null vs zero vs positive max_capacity_percent and orders by priority",
			input: validYAML,
			checkFunc: func(t *testing.T, cfg *config.Config) {
				t.Helper()
				ordered := cfg.OrderedCategories()
				if len(ordered) != 3 {
					t.Fatalf("got %d categories, want 3", len(ordered))
				}
				if ordered[0].ID != "bau" || ordered[1].ID != "zero-cap" || ordered[2].ID != "projects" {
					t.Fatalf("unexpected priority order: %q, %q, %q", ordered[0].ID, ordered[1].ID, ordered[2].ID)
				}
				if ordered[0].MaxCapacityPercent == nil || *ordered[0].MaxCapacityPercent != 20 {
					t.Errorf("ordered[0].MaxCapacityPercent = %v, want 20", ordered[0].MaxCapacityPercent)
				}
				if ordered[1].MaxCapacityPercent == nil || *ordered[1].MaxCapacityPercent != 0 {
					t.Errorf("ordered[1].MaxCapacityPercent = %v, want 0", ordered[1].MaxCapacityPercent)
				}
				if ordered[2].MaxCapacityPercent != nil {
					t.Errorf("ordered[2].MaxCapacityPercent = %v, want nil", *ordered[2].MaxCapacityPercent)
				}
			},
		},
		{
			name: "valid monthly quota window",
			input: strings.ReplaceAll(
				validYAML,
				`type: "weekly"`,
				`type: "monthly"`,
			),
		},
		{
			name: "valid rolling_days quota window",
			input: strings.ReplaceAll(
				validYAML,
				`type: "weekly"`,
				"type: \"rolling_days\"\n    rolling_days: 14",
			),
		},
		{
			name: "valid custom field done_date_field",
			input: strings.ReplaceAll(
				validYAML,
				`done_date_field: "resolutiondate"`,
				`done_date_field: "cf[10010]"`,
			),
		},
		{
			name:    "rejects unknown YAML field",
			input:   validYAML + "\nunknown_top_level: true\n",
			wantErr: "field unknown_top_level not found",
		},
		{
			name: "rejects zero total capacity",
			input: strings.ReplaceAll(
				validYAML,
				`total_capacity_hours: 160`,
				`total_capacity_hours: 0`,
			),
			wantErr: "total_capacity_hours",
		},
		{
			name: "rejects unsupported quota window type",
			input: strings.ReplaceAll(
				validYAML,
				`type: "weekly"`,
				`type: "quarterly"`,
			),
			wantErr: "quota_window.type",
		},
		{
			name: "rejects rolling_days without positive rolling_days",
			input: strings.ReplaceAll(
				validYAML,
				`type: "weekly"`,
				`type: "rolling_days"`,
			),
			wantErr: "rolling_days must be greater than 0",
		},
		{
			name: "rejects invalid done_date_field injection attempt",
			input: strings.ReplaceAll(
				validYAML,
				`done_date_field: "resolutiondate"`,
				`done_date_field: "resolutiondate OR 1=1"`,
			),
			wantErr: "done_date_field",
		},
		{
			name: "rejects empty todo statuses",
			input: strings.ReplaceAll(
				validYAML,
				"todo_statuses:\n    - \"To Do\"\n    - \"Ready for Dev\"",
				"todo_statuses: []",
			),
			wantErr: "todo_statuses",
		},
		{
			name: "rejects negative default estimate hours",
			input: strings.ReplaceAll(
				validYAML,
				`default_estimate_hours: 2`,
				`default_estimate_hours: -1`,
			),
			wantErr: "default_estimate_hours",
		},
		{
			name: "rejects duplicate category priority",
			input: strings.ReplaceAll(
				validYAML,
				`priority: 30`,
				`priority: 10`,
			),
			wantErr: "duplicated",
		},
		{
			name: "rejects non-positive category priority",
			input: strings.ReplaceAll(
				validYAML,
				`priority: 10`,
				`priority: 0`,
			),
			wantErr: "priority must be greater than 0",
		},
		{
			name: "rejects legacy id field inside category map entry",
			input: strings.ReplaceAll(
				validYAML,
				"  bau:\n    priority: 10",
				"  bau:\n    id: \"bau\"\n    priority: 10",
			),
			wantErr: "field id not found",
		},
		{
			name: "sorts explicit filter priorities ascending regardless of map key order",
			input: strings.Replace(
				validYAML,
				`    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001`,
				`    filters:
      alpha_secondary:
        priority: 20
        name: "Secondary"
        jira_filter_id: 10005
      zeta_primary:
        priority: 10
        name: "Primary"
        jira_filter_id: 10001`,
				1,
			),
			checkFunc: func(t *testing.T, cfg *config.Config) {
				t.Helper()
				bauFilters := cfg.Categories["bau"].OrderedFilters()
				if len(bauFilters) != 2 || bauFilters[0].ID != "zeta_primary" || bauFilters[0].JiraFilterID != 10001 || bauFilters[0].Priority != 10 || bauFilters[1].ID != "alpha_secondary" || bauFilters[1].JiraFilterID != 10005 || bauFilters[1].Priority != 20 {
					t.Errorf("unexpected bau OrderedFilters: %+v", bauFilters)
				}
			},
		},
		{
			name: "rejects missing or zero filter priority",
			input: strings.Replace(
				validYAML,
				`      critical_incidents:
        priority: 1`,
				`      critical_incidents:
        priority: 0`,
				1,
			),
			wantErr: "priority must be greater than 0",
		},
		{
			name: "rejects negative filter priority",
			input: strings.Replace(
				validYAML,
				`      critical_incidents:
        priority: 1`,
				`      critical_incidents:
        priority: -1`,
				1,
			),
			wantErr: "priority must be greater than 0",
		},
		{
			name: "rejects duplicate filter priority within category",
			input: strings.Replace(
				validYAML,
				`    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001`,
				`    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001
      support:
        priority: 1
        name: "Support"
        jira_filter_id: 10003`,
				1,
			),
			wantErr: "is duplicated with filter",
		},
		{
			name: "rejects empty filters map",
			input: strings.Replace(
				validYAML,
				`    filters:
      critical_incidents:
        priority: 1
        name: "Critical Incidents"
        jira_filter_id: 10001`,
				`    filters: {}`,
				1,
			),
			wantErr: "at least one filter",
		},
		{
			name: "rejects empty categories map",
			input: strings.Replace(
				validYAML,
				validYAML[strings.Index(validYAML, "categories:"):],
				"categories: {}\n",
				1,
			),
			wantErr: "at least one category",
		},
		{
			name: "rejects max_capacity_percent over 100",
			input: strings.ReplaceAll(
				validYAML,
				`max_capacity_percent: 20`,
				`max_capacity_percent: 120`,
			),
			wantErr: "between 0 and 100",
		},
		{
			name: "rejects non-positive jira_filter_id",
			input: strings.ReplaceAll(
				validYAML,
				`jira_filter_id: 10001`,
				`jira_filter_id: 0`,
			),
			wantErr: "jira_filter_id",
		},
		{
			name: "rejects fallback member without account_id",
			input: strings.ReplaceAll(
				validYAML,
				`account_id: "acc-1"`,
				`account_id: ""`,
			),
			wantErr: "account_id is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := config.Parse(strings.NewReader(tt.input))
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.checkFunc != nil {
				tt.checkFunc(t, cfg)
			}
		})
	}
}

func TestLoadEnv(t *testing.T) {
	t.Run("loads valid env with defaults", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "")
		t.Setenv("JIRA_BASE_URL", "https://example.atlassian.net/")
		t.Setenv("JIRA_EMAIL", "bot@example.com")
		t.Setenv("JIRA_API_TOKEN", "secret-token")
		t.Setenv("CONFIG_PATH", "")
		t.Setenv("PORT", "")
		t.Setenv("CORS_ALLOWED_ORIGIN", "")
		t.Setenv("LOG_LEVEL", "")

		env, err := config.LoadEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if env.JiraMode != config.JiraModeLive {
			t.Errorf("JiraMode = %q, want %q", env.JiraMode, config.JiraModeLive)
		}
		if env.JiraBaseURL != "https://example.atlassian.net" {
			t.Errorf("JiraBaseURL = %q, want trailing slash trimmed", env.JiraBaseURL)
		}
		if env.ConfigPath != "config.yaml" {
			t.Errorf("ConfigPath = %q, want config.yaml", env.ConfigPath)
		}
		if env.Port != "8080" {
			t.Errorf("Port = %q, want 8080", env.Port)
		}
		if env.CORSAllowedOrigin != "http://localhost:4321,http://127.0.0.1:4321" {
			t.Errorf("CORSAllowedOrigin = %q, want http://localhost:4321,http://127.0.0.1:4321", env.CORSAllowedOrigin)
		}
		if env.LogLevel != "info" {
			t.Errorf("LogLevel = %q, want info", env.LogLevel)
		}
	})

	t.Run("accepts valid LOG_LEVEL values and normalizes warning", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "mock")
		for _, tc := range []struct {
			input string
			want  string
		}{
			{"debug", "debug"},
			{"INFO", "info"},
			{"warn", "warn"},
			{"WARNING", "warn"},
			{"error", "error"},
		} {
			t.Setenv("LOG_LEVEL", tc.input)
			env, err := config.LoadEnv()
			if err != nil {
				t.Fatalf("LOG_LEVEL=%q unexpected error: %v", tc.input, err)
			}
			if env.LogLevel != tc.want {
				t.Errorf("LOG_LEVEL=%q -> %q, want %q", tc.input, env.LogLevel, tc.want)
			}
		}
	})

	t.Run("rejects invalid LOG_LEVEL", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "mock")
		t.Setenv("LOG_LEVEL", "verbose")

		_, err := config.LoadEnv()
		if err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
			t.Fatalf("expected LOG_LEVEL error, got %v", err)
		}
	})

	t.Run("mock mode succeeds without credentials and uses default base URL", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "mock")
		t.Setenv("JIRA_BASE_URL", "")
		t.Setenv("JIRA_EMAIL", "")
		t.Setenv("JIRA_API_TOKEN", "")
		t.Setenv("CONFIG_PATH", "./config.example.yaml")

		env, err := config.LoadEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if env.JiraMode != config.JiraModeMock {
			t.Errorf("JiraMode = %q, want %q", env.JiraMode, config.JiraModeMock)
		}
		if env.JiraBaseURL == "" {
			t.Error("expected default mock JiraBaseURL to be set")
		}
		if env.ConfigPath != "./config.example.yaml" {
			t.Errorf("ConfigPath = %q, want ./config.example.yaml", env.ConfigPath)
		}
	})

	t.Run("mock mode validates custom Jira base URL", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "mock")
		t.Setenv("JIRA_BASE_URL", "https://custom-mock.atlassian.net/")
		t.Setenv("JIRA_EMAIL", "")
		t.Setenv("JIRA_API_TOKEN", "")

		env, err := config.LoadEnv()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if env.JiraBaseURL != "https://custom-mock.atlassian.net" {
			t.Errorf("JiraBaseURL = %q, want trailing slash trimmed", env.JiraBaseURL)
		}
	})

	t.Run("rejects invalid JIRA_MODE", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "staging")
		t.Setenv("JIRA_BASE_URL", "https://example.atlassian.net")
		t.Setenv("JIRA_EMAIL", "bot@example.com")
		t.Setenv("JIRA_API_TOKEN", "secret-token")

		_, err := config.LoadEnv()
		if err == nil || !strings.Contains(err.Error(), "JIRA_MODE") {
			t.Fatalf("expected JIRA_MODE error, got %v", err)
		}
	})

	t.Run("missing required env vars return combined error", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "")
		t.Setenv("JIRA_BASE_URL", "")
		t.Setenv("JIRA_EMAIL", "")
		t.Setenv("JIRA_API_TOKEN", "")

		_, err := config.LoadEnv()
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		for _, want := range []string{"JIRA_BASE_URL", "JIRA_EMAIL", "JIRA_API_TOKEN"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("rejects invalid Jira base URL scheme", func(t *testing.T) {
		t.Setenv("JIRA_MODE", "")
		t.Setenv("JIRA_BASE_URL", "ftp://example.atlassian.net")
		t.Setenv("JIRA_EMAIL", "bot@example.com")
		t.Setenv("JIRA_API_TOKEN", "secret-token")

		_, err := config.LoadEnv()
		if err == nil || !strings.Contains(err.Error(), "http or https") {
			t.Fatalf("expected invalid URL error, got %v", err)
		}
	})
}

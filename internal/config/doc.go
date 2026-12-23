// Package config loads and validates runtime environment variables and the YAML
// configuration file for the recommendation engine.
//
// # Separation of Secrets and Policy
//
// Jira credentials and server settings live strictly in [EnvConfig] and are
// loaded exclusively from environment variables via [LoadEnv]. Team capacity,
// quota window rules, Jira workflow statuses, and priority-ordered categories
// live in [Config] and are decoded from YAML via [LoadFile] or [Parse].
//
// # Priority Ordering
//
// Both [Config.Categories] and [CategoryConfig.Filters] are YAML maps keyed by
// stable identifiers. Each entry carries a unique positive integer priority
// (1 = highest). Call [Config.OrderedCategories] and [CategoryConfig.OrderedFilters]
// to iterate in deterministic evaluation order (ascending priority, tie-broken
// by map key).
//
// # Validation
//
// [Parse] decodes YAML with KnownFields enabled so unrecognized keys fail
// immediately, then invokes [Config.Validate] to enforce all invariants
// (non-empty statuses, valid quota window, unique positive priorities, and
// allowlisted done_date_field syntax) before the server accepts traffic.
package config

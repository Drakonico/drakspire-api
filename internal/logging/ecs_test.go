package logging_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/drakonico/drakspire-api/internal/logging"
)

func decodeSingleLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	line := strings.TrimSpace(buf.String())
	if line == "" {
		t.Fatal("expected JSON log line, got empty output")
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		t.Fatalf("invalid JSON %q: %v", line, err)
	}
	return out
}

func requireMap(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	raw, ok := parent[key]
	if !ok {
		t.Fatalf("missing key %q in %v", key, parent)
	}
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("key %q expected object, got %T (%v)", key, raw, raw)
	}
	return m
}

func TestECSHandler_CoreFieldsAndLevels(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		logFn     func(*slog.Logger)
		wantLevel string
	}{
		{"debug", func(l *slog.Logger) { l.Debug("d") }, "debug"},
		{"info", func(l *slog.Logger) { l.Info("i") }, "info"},
		{"warn", func(l *slog.Logger) { l.Warn("w") }, "warn"},
		{"error", func(l *slog.Logger) { l.Error("e") }, "error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			logger := logging.New(&buf, logging.Options{
				Level:          slog.LevelDebug,
				ServiceName:    "test-svc",
				ServiceVersion: "1.2.3",
			})
			tc.logFn(logger)

			rawLine := buf.String()
			if strings.Count(rawLine, `"log":`) != 1 {
				t.Fatalf("expected exactly one top-level log key, got: %s", rawLine)
			}

			rec := decodeSingleLine(t, &buf)
			ts, ok := rec["@timestamp"].(string)
			if !ok {
				t.Fatalf("missing @timestamp string: %v", rec)
			}
			parsedTS, err := time.Parse(time.RFC3339Nano, ts)
			if err != nil {
				t.Fatalf("@timestamp %q is not RFC3339Nano: %v", ts, err)
			}
			if parsedTS.Location() != time.UTC || !strings.HasSuffix(ts, "Z") {
				t.Errorf("expected UTC @timestamp ending in Z, got %q", ts)
			}

			for _, forbidden := range []string{"time", "level", "msg", "source"} {
				if _, exists := rec[forbidden]; exists {
					t.Errorf("non-ECS key %q should not be emitted: %v", forbidden, rec)
				}
			}

			ecsObj := requireMap(t, rec, "ecs")
			if ecsObj["version"] != logging.ECSVersion {
				t.Errorf("ecs.version = %v, want %q", ecsObj["version"], logging.ECSVersion)
			}

			svcObj := requireMap(t, rec, "service")
			if svcObj["name"] != "test-svc" || svcObj["version"] != "1.2.3" {
				t.Errorf("unexpected service object: %v", svcObj)
			}

			logObj := requireMap(t, rec, "log")
			if logObj["level"] != tc.wantLevel {
				t.Errorf("log.level = %v, want %q", logObj["level"], tc.wantLevel)
			}
		})
	}
}

func TestECSHandler_DefaultServiceNameAndSource(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := logging.New(&buf, logging.Options{AddSource: true})
	logger.Info("hello ecs")

	rec := decodeSingleLine(t, &buf)
	svcObj := requireMap(t, rec, "service")
	if svcObj["name"] != logging.DefaultServiceName {
		t.Errorf("service.name = %v, want %q", svcObj["name"], logging.DefaultServiceName)
	}
	if _, hasVersion := svcObj["version"]; hasVersion {
		t.Errorf("service.version should be omitted when empty: %v", svcObj)
	}
	if rec["message"] != "hello ecs" {
		t.Errorf("message = %v, want %q", rec["message"], "hello ecs")
	}

	logObj := requireMap(t, rec, "log")
	origin := requireMap(t, logObj, "origin")
	fileObj := requireMap(t, origin, "file")
	if fileObj["name"] != "ecs_test.go" {
		t.Errorf("log.origin.file.name = %v, want ecs_test.go", fileObj["name"])
	}
	if line, ok := fileObj["line"].(float64); !ok || line <= 0 {
		t.Errorf("log.origin.file.line = %v, want positive number", fileObj["line"])
	}
	if fn, ok := origin["function"].(string); !ok || fn == "" {
		t.Errorf("log.origin.function = %v, want non-empty string", origin["function"])
	}
}

func TestECSHandler_NormalizesTopLevelError(t *testing.T) {
	t.Parallel()

	t.Run("string error normalized to object", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{})
		logger.Error("boom", "error", "something broke")

		rec := decodeSingleLine(t, &buf)
		errObj := requireMap(t, rec, "error")
		if errObj["message"] != "something broke" {
			t.Errorf("error.message = %v, want %q", errObj["message"], "something broke")
		}
		if errObj["type"] != "string" {
			t.Errorf("error.type = %v, want %q", errObj["type"], "string")
		}
	})

	t.Run("error interface normalized to object", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		logger := logging.New(&buf, logging.Options{})
		logger.Error("boom", "error", errors.New("db down"))

		rec := decodeSingleLine(t, &buf)
		errObj := requireMap(t, rec, "error")
		if errObj["message"] != "db down" {
			t.Errorf("error.message = %v, want %q", errObj["message"], "db down")
		}
		if errObj["type"] != "*errors.errorString" {
			t.Errorf("error.type = %v, want *errors.errorString", errObj["type"])
		}
	})
}

func TestECSHandler_WithAttrsAndWithGroup(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := logging.New(&buf, logging.Options{}).
		With("component", "engine").
		WithGroup("labels").
		With("jira_group_id", "grp-1").
		WithGroup("").
		With()

	logger.Info("group test", "env", "test")

	rec := decodeSingleLine(t, &buf)
	if rec["component"] != "engine" {
		t.Errorf("component = %v, want engine", rec["component"])
	}
	if _, ok := rec["ecs"]; !ok {
		t.Errorf("ecs must remain top-level: %v", rec)
	}
	if _, ok := rec["service"]; !ok {
		t.Errorf("service must remain top-level: %v", rec)
	}
	if _, ok := rec["log"]; !ok {
		t.Errorf("log must remain top-level: %v", rec)
	}
	labels := requireMap(t, rec, "labels")
	if labels["jira_group_id"] != "grp-1" || labels["env"] != "test" {
		t.Errorf("unexpected labels: %v", labels)
	}
}

func TestECSHandler_Helpers(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := logging.New(&buf, logging.Options{})
	logger.Error("failed",
		logging.TimedEventAttr("event", []string{"web"}, []string{"error"}, "jira_api_error", "failure", 12*time.Millisecond),
		logging.ErrorDetails(errors.New("timeout"), "JIRA_UPSTREAM_ERROR", "stack..."),
		logging.ErrorAttr(nil),
	)

	rec := decodeSingleLine(t, &buf)
	ev := requireMap(t, rec, "event")
	if ev["kind"] != "event" || ev["action"] != "jira_api_error" || ev["outcome"] != "failure" {
		t.Errorf("unexpected event fields: %v", ev)
	}
	if ev["duration"] != float64((12 * time.Millisecond).Nanoseconds()) {
		t.Errorf("event.duration = %v, want %d", ev["duration"], (12 * time.Millisecond).Nanoseconds())
	}
	errObj := requireMap(t, rec, "error")
	if errObj["message"] != "timeout" || errObj["code"] != "JIRA_UPSTREAM_ERROR" || errObj["stack_trace"] != "stack..." {
		t.Errorf("unexpected error object: %v", errObj)
	}
	if errObj["type"] != "*errors.errorString" {
		t.Errorf("error.type = %v, want *errors.errorString", errObj["type"])
	}
}

func TestPanicAttr(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := logging.New(&buf, logging.Options{})
	logger.Error("panic recovered", logging.PanicAttr("boom", "goroutine 1"))

	rec := decodeSingleLine(t, &buf)
	errObj := requireMap(t, rec, "error")
	if errObj["message"] != "boom" || errObj["type"] != "string" || errObj["stack_trace"] != "goroutine 1" {
		t.Errorf("unexpected panic error object: %v", errObj)
	}
}

func TestEventAttr_Empty(t *testing.T) {
	t.Parallel()

	if attr := logging.EventAttr("", nil, nil, "", ""); attr.Key != "" {
		t.Errorf("expected empty attr, got %v", attr)
	}
	if attr := logging.ErrorDetails(nil, "", ""); attr.Key != "" {
		t.Errorf("expected empty attr, got %v", attr)
	}
}

func TestParseLevel(t *testing.T) {
	t.Parallel()

	cases := []struct {
		input   string
		want    slog.Level
		wantErr bool
	}{
		{"", slog.LevelInfo, false},
		{"DEBUG", slog.LevelDebug, false},
		{"info", slog.LevelInfo, false},
		{"warn", slog.LevelWarn, false},
		{"Warning", slog.LevelWarn, false},
		{"error", slog.LevelError, false},
		{"trace", 0, true},
	}

	for _, tc := range cases {
		got, err := logging.ParseLevel(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseLevel(%q) err = %v, wantErr %v", tc.input, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

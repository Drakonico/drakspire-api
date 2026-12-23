package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	// ECSVersion is the Elastic Common Schema version emitted in ecs.version.
	ECSVersion = "8.11.0"
	// DefaultServiceName is the default service.name emitted on every log record.
	DefaultServiceName = "drakspire-api"
)

// Options configures an ECS-compatible slog handler.
type Options struct {
	// Level sets the minimum log level emitted. Defaults to slog.LevelInfo when nil.
	Level slog.Leveler
	// ServiceName populates service.name. Defaults to DefaultServiceName when empty.
	ServiceName string
	// ServiceVersion optionally populates service.version when non-empty.
	ServiceVersion string
	// AddSource populates log.origin with file name, line, and function name.
	AddSource bool
}

// New returns a *slog.Logger emitting ECS 8.11.0 JSON records to w.
func New(w io.Writer, opts Options) *slog.Logger {
	return slog.New(NewHandler(w, opts))
}

// NewHandler returns a slog.Handler emitting ECS 8.11.0 JSON records to w.
func NewHandler(w io.Writer, opts Options) slog.Handler {
	level := opts.Level
	if level == nil {
		level = slog.LevelInfo
	}

	serviceName := strings.TrimSpace(opts.ServiceName)
	if serviceName == "" {
		serviceName = DefaultServiceName
	}

	serviceAttrs := []any{slog.String("name", serviceName)}
	if version := strings.TrimSpace(opts.ServiceVersion); version != "" {
		serviceAttrs = append(serviceAttrs, slog.String("version", version))
	}

	base := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		AddSource:   false,
		ReplaceAttr: replaceECSAttr,
	}).WithAttrs([]slog.Attr{
		slog.Group("ecs", slog.String("version", ECSVersion)),
		slog.Group("service", serviceAttrs...),
	})

	return &ecsHandler{
		base:      base,
		addSource: opts.AddSource,
	}
}

type groupOrAttrs struct {
	group string
	attrs []slog.Attr
}

type ecsHandler struct {
	base      slog.Handler
	addSource bool
	goas      []groupOrAttrs
}

func (h *ecsHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *ecsHandler) Handle(ctx context.Context, r slog.Record) error {
	nr := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)

	logAttrs := []any{slog.String("level", ecsLevel(r.Level))}
	if h.addSource && r.PC != 0 {
		frames := runtime.CallersFrames([]uintptr{r.PC})
		f, _ := frames.Next()
		if f.File != "" || f.Function != "" {
			originAttrs := make([]any, 0, 2)
			if f.File != "" {
				originAttrs = append(originAttrs, slog.Group("file",
					slog.String("name", filepath.Base(f.File)),
					slog.Int("line", f.Line),
				))
			}
			if f.Function != "" {
				originAttrs = append(originAttrs, slog.String("function", f.Function))
			}
			logAttrs = append(logAttrs, slog.Group("origin", originAttrs...))
		}
	}
	nr.AddAttrs(slog.Group("log", logAttrs...))

	recAttrs := make([]slog.Attr, 0, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		recAttrs = append(recAttrs, a)
		return true
	})

	folded := foldGroupOrAttrs(h.goas, recAttrs)
	nr.AddAttrs(folded...)
	return h.base.Handle(ctx, nr)
}

func foldGroupOrAttrs(goas []groupOrAttrs, recAttrs []slog.Attr) []slog.Attr {
	attrs := recAttrs
	for i := len(goas) - 1; i >= 0; i-- {
		seg := goas[i]
		if seg.group != "" {
			if len(attrs) == 0 {
				continue
			}
			attrs = []slog.Attr{{
				Key:   seg.group,
				Value: slog.GroupValue(attrs...),
			}}
			continue
		}
		if len(seg.attrs) > 0 {
			combined := make([]slog.Attr, 0, len(seg.attrs)+len(attrs))
			combined = append(combined, seg.attrs...)
			combined = append(combined, attrs...)
			attrs = combined
		}
	}
	return attrs
}

func (h *ecsHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	goas := make([]groupOrAttrs, len(h.goas), len(h.goas)+1)
	copy(goas, h.goas)
	goas = append(goas, groupOrAttrs{attrs: slices.Clone(attrs)})
	return &ecsHandler{
		base:      h.base,
		addSource: h.addSource,
		goas:      goas,
	}
}

func (h *ecsHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	goas := make([]groupOrAttrs, len(h.goas), len(h.goas)+1)
	copy(goas, h.goas)
	goas = append(goas, groupOrAttrs{group: name})
	return &ecsHandler{
		base:      h.base,
		addSource: h.addSource,
		goas:      goas,
	}
}

func replaceECSAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) != 0 {
		return a
	}

	switch a.Key {
	case slog.TimeKey:
		if t, ok := a.Value.Any().(time.Time); ok {
			return slog.String("@timestamp", t.UTC().Format(time.RFC3339Nano))
		}
		a.Key = "@timestamp"
		return a
	case slog.MessageKey:
		a.Key = "message"
		return a
	case slog.LevelKey, slog.SourceKey:
		return slog.Attr{}
	case "error":
		if a.Value.Kind() == slog.KindGroup {
			return a
		}
		return normalizeErrorAttr(a)
	default:
		return a
	}
}

func normalizeErrorAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		return a
	}

	if errVal, ok := v.Any().(error); ok && errVal != nil {
		return ErrorAttr(errVal)
	}

	return slog.Group("error",
		slog.String("message", v.String()),
		slog.String("type", fmt.Sprintf("%T", v.Any())),
	)
}

func ecsLevel(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "debug"
	case level < slog.LevelWarn:
		return "info"
	case level < slog.LevelError:
		return "warn"
	default:
		return "error"
	}
}

// ParseLevel parses a log level string (case-insensitive). An empty string
// defaults to slog.LevelInfo. Supported values are "debug", "info", "warn",
// "warning", and "error".
func ParseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL %q must be one of: debug, info, warn, error", raw)
	}
}

// ErrorAttr returns an ECS error group containing error.message and error.type.
// Returns an empty slog.Attr if err is nil.
func ErrorAttr(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	return slog.Group("error",
		slog.String("message", err.Error()),
		slog.String("type", fmt.Sprintf("%T", err)),
	)
}

// ErrorDetails returns an ECS error group containing error.message, error.type,
// and optional error.code and error.stack_trace fields. Returns an empty
// slog.Attr if err is nil and both code and stackTrace are empty.
func ErrorDetails(err error, code, stackTrace string) slog.Attr {
	attrs := make([]any, 0, 4)
	if err != nil {
		attrs = append(attrs,
			slog.String("message", err.Error()),
			slog.String("type", fmt.Sprintf("%T", err)),
		)
	}
	if code != "" {
		attrs = append(attrs, slog.String("code", code))
	}
	if stackTrace != "" {
		attrs = append(attrs, slog.String("stack_trace", stackTrace))
	}
	if len(attrs) == 0 {
		return slog.Attr{}
	}
	return slog.Group("error", attrs...)
}

// PanicAttr returns an ECS error group describing a recovered panic value and
// its optional stack trace.
func PanicAttr(recovered any, stackTrace string) slog.Attr {
	attrs := []any{
		slog.String("message", fmt.Sprint(recovered)),
		slog.String("type", fmt.Sprintf("%T", recovered)),
	}
	if stackTrace != "" {
		attrs = append(attrs, slog.String("stack_trace", stackTrace))
	}
	return slog.Group("error", attrs...)
}

// EventAttr returns an ECS event group containing the non-empty fields among
// event.kind, event.category, event.type, event.action, and event.outcome.
func EventAttr(kind string, category, eventType []string, action, outcome string) slog.Attr {
	attrs := eventFields(kind, category, eventType, action, outcome)
	if len(attrs) == 0 {
		return slog.Attr{}
	}
	return slog.Group("event", attrs...)
}

// TimedEventAttr returns an ECS event group like EventAttr, plus
// event.duration encoded as integer nanoseconds per the ECS specification.
func TimedEventAttr(kind string, category, eventType []string, action, outcome string, duration time.Duration) slog.Attr {
	attrs := eventFields(kind, category, eventType, action, outcome)
	attrs = append(attrs, slog.Int64("duration", duration.Nanoseconds()))
	return slog.Group("event", attrs...)
}

func eventFields(kind string, category, eventType []string, action, outcome string) []any {
	attrs := make([]any, 0, 6)
	if kind != "" {
		attrs = append(attrs, slog.String("kind", kind))
	}
	if len(category) > 0 {
		attrs = append(attrs, slog.Any("category", category))
	}
	if len(eventType) > 0 {
		attrs = append(attrs, slog.Any("type", eventType))
	}
	if action != "" {
		attrs = append(attrs, slog.String("action", action))
	}
	if outcome != "" {
		attrs = append(attrs, slog.String("outcome", outcome))
	}
	return attrs
}

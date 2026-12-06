// Package slogzap writes log/slog records into a Zap logger. The gatekeeper's packages log through slog; the hub
// hands them New(its Zap logger), so the hub keeps one log: the same JSON lines, levels, logger names and callers.
//
// Attributes become Zap fields of the same kind (an error becomes Zap's error field), a group becomes a nested
// object, WithGroup a Zap namespace, and slog's levels map to Zap's: debug, info, warn, error.
package slogzap

import (
	"context"
	"log/slog"
	"runtime"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// New returns a slog.Logger that writes into log's core under log's name; nil discards.
func New(log *zap.Logger) *slog.Logger {
	if log == nil {
		log = zap.NewNop()
	}
	return slog.New(&handler{core: log.Core(), name: log.Name()})
}

// handler is a slog.Handler over a zapcore.Core.
type handler struct {
	core zapcore.Core
	name string
	// groups are opened by WithGroup and applied, as namespaces, with the first field that follows them: slog drops
	// an empty group.
	groups []string
}

var _ slog.Handler = (*handler)(nil)

// Enabled implements slog.Handler.
func (h *handler) Enabled(_ context.Context, l slog.Level) bool { return h.core.Enabled(level(l)) }

// Handle implements slog.Handler.
func (h *handler) Handle(_ context.Context, r slog.Record) error {
	ent := zapcore.Entry{Level: level(r.Level), Time: r.Time, LoggerName: h.name, Message: r.Message}
	if r.PC != 0 {
		f, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
		ent.Caller = zapcore.NewEntryCaller(f.PC, f.File, f.Line, f.PC != 0)
	}
	ce := h.core.Check(ent, nil)
	if ce == nil {
		return nil
	}
	fields, pending := make([]zapcore.Field, 0, r.NumAttrs()+len(h.groups)), h.groups
	r.Attrs(func(a slog.Attr) bool {
		fields, pending = appendField(fields, pending, a)
		return true
	})
	ce.Write(fields...)
	return nil
}

// WithAttrs implements slog.Handler.
func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var fields []zapcore.Field
	pending := h.groups
	for _, a := range attrs {
		fields, pending = appendField(fields, pending, a)
	}
	next := *h
	next.core, next.groups = h.core.With(fields), pending
	return &next
}

// WithGroup implements slog.Handler.
func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	next.groups = append(append([]string(nil), h.groups...), name)
	return &next
}

// appendField appends the field of a to fields. The namespaces of the pending groups go first, with the first field
// that follows them; then none is pending.
func appendField(fields []zapcore.Field, pending []string, a slog.Attr) ([]zapcore.Field, []string) {
	f, ok := field(a)
	if !ok {
		return fields, pending
	}
	for _, g := range pending {
		fields = append(fields, zap.Namespace(g))
	}
	return append(fields, f), nil
}

// field converts one attribute; an empty one has none.
func field(a slog.Attr) (zapcore.Field, bool) {
	v := a.Value.Resolve()
	if a.Key == "" && v.Kind() != slog.KindGroup {
		return zapcore.Field{}, false
	}
	switch v.Kind() {
	case slog.KindString:
		return zap.String(a.Key, v.String()), true
	case slog.KindInt64:
		return zap.Int64(a.Key, v.Int64()), true
	case slog.KindUint64:
		return zap.Uint64(a.Key, v.Uint64()), true
	case slog.KindFloat64:
		return zap.Float64(a.Key, v.Float64()), true
	case slog.KindBool:
		return zap.Bool(a.Key, v.Bool()), true
	case slog.KindDuration:
		return zap.Duration(a.Key, v.Duration()), true
	case slog.KindTime:
		return zap.Time(a.Key, v.Time()), true
	case slog.KindGroup:
		attrs := v.Group()
		if len(attrs) == 0 {
			return zapcore.Field{}, false
		}
		if a.Key == "" {
			return zap.Inline(group(attrs)), true
		}
		return zap.Object(a.Key, group(attrs)), true
	default:
		return zap.Any(a.Key, v.Any()), true // an error becomes Zap's error field
	}
}

// group is the attributes of a slog group as a Zap object.
type group []slog.Attr

func (g group) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	for _, a := range g {
		if f, ok := field(a); ok {
			f.AddTo(enc)
		}
	}
	return nil
}

// level maps slog's levels to Zap's; the ones between slog's named levels go to the one below.
func level(l slog.Level) zapcore.Level {
	switch {
	case l >= slog.LevelError:
		return zapcore.ErrorLevel
	case l >= slog.LevelWarn:
		return zapcore.WarnLevel
	case l >= slog.LevelInfo:
		return zapcore.InfoLevel
	default:
		return zapcore.DebugLevel
	}
}

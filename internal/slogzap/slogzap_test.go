package slogzap

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func observed(level zapcore.Level) (*observer.ObservedLogs, *slog.Logger) {
	core, logs := observer.New(level)
	return logs, New(zap.New(core).Named("auth"))
}

func TestLevels(t *testing.T) {
	logs, log := observed(zapcore.InfoLevel)
	ctx := context.Background()
	assert.False(t, log.Enabled(ctx, slog.LevelDebug), "below the core's level")
	assert.True(t, log.Enabled(ctx, slog.LevelInfo))

	log.Debug("dropped")
	log.Info("info")
	log.Warn("warn")
	log.Error("error")
	log.Log(ctx, slog.LevelWarn+2, "between warn and error")
	log.Log(ctx, slog.LevelError+4, "above error")

	var got []string
	for _, e := range logs.All() {
		got = append(got, e.Level.String()+" "+e.Message)
	}
	assert.Equal(t, []string{"info info", "warn warn", "error error", "warn between warn and error",
		"error above error"}, got)
}

func TestRecord(t *testing.T) {
	logs, log := observed(zapcore.DebugLevel)
	boom := errors.New("boom")
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	log.Info("request", slog.String("method", "GET"), slog.Int("status", 200), slog.Uint64("u", 7),
		slog.Float64("f", 1.5), slog.Bool("ok", true), slog.Duration("took", time.Second), slog.Time("at", at),
		slog.Any("error", boom), slog.Any("list", []string{"a"}), slog.Attr{})

	require.Equal(t, 1, logs.Len())
	e := logs.All()[0]
	assert.Equal(t, "request", e.Message)
	assert.Equal(t, "auth", e.LoggerName, "the Zap logger's name")
	assert.True(t, e.Caller.Defined, "the caller of the slog call")
	assert.True(t, strings.HasSuffix(e.Caller.File, "slogzap_test.go"), e.Caller.File)
	assert.Equal(t, map[string]any{
		"method": "GET", "status": int64(200), "u": uint64(7), "f": 1.5, "ok": true, "took": time.Second, "at": at,
		"error": "boom", "list": []any{"a"},
	}, e.ContextMap(), "an empty attribute is dropped")
}

func TestGroups(t *testing.T) {
	logs, log := observed(zapcore.DebugLevel)
	log.Info("nested", slog.Group("peer", slog.String("ip", "192.0.2.1")), slog.Group("empty"),
		slog.Group("", slog.String("inline", "yes")))
	log.WithGroup("req").Info("grouped", slog.String("id", "r1"))
	log.WithGroup("unused").Info("no fields, no group")
	log.With("door", "mcp").WithGroup("call").With("module", "hello").Info("call", slog.Int("status", 401))

	all := logs.All()
	require.Len(t, all, 4)
	assert.Equal(t, map[string]any{"peer": map[string]any{"ip": "192.0.2.1"}, "inline": "yes"}, all[0].ContextMap())
	assert.Equal(t, map[string]any{"req": map[string]any{"id": "r1"}}, all[1].ContextMap())
	assert.Empty(t, all[2].ContextMap(), "slog drops a group without fields")
	assert.Equal(t, map[string]any{"door": "mcp", "call": map[string]any{"module": "hello", "status": int64(401)}},
		all[3].ContextMap())
}

type secret struct{}

func (secret) LogValue() slog.Value { return slog.StringValue("resolved") }

func TestLogValuer(t *testing.T) {
	logs, log := observed(zapcore.DebugLevel)
	log.Info("valuer", slog.Any("v", secret{}))
	assert.Equal(t, map[string]any{"v": "resolved"}, logs.All()[0].ContextMap())
}

func TestNilDiscards(t *testing.T) {
	log := New(nil)
	assert.False(t, log.Enabled(context.Background(), slog.LevelError))
	log.Error("nothing happens")
}

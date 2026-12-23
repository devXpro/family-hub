package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// TestClientGone: a request whose context is cancelled is a client gone (499, no body). Its error is the echo of that
// abort, a debug line, only when it is context.Canceled; any other error that came back after the client left (a
// store's or a module's failure, SR3 I2) is a failure of the hub and logged at warn. A live request and one past its
// deadline are left to the caller's error path.
func TestClientGone(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	echo := fmt.Errorf("store: people read: %w", context.Canceled)
	late := errors.New("store: people insert: E11000 duplicate key error collection: people")
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		err   error
		gone  bool
		level zapcore.Level
	}{
		{"cancelled, the abort's echo", cancelled, echo, true, zapcore.DebugLevel},
		{"cancelled, a failure that came back late", cancelled, late, true, zapcore.WarnLevel},
		{"cancelled, a message that only says canceled", cancelled, errors.New("read: context canceled"), true,
			zapcore.WarnLevel},
		{"live", t.Context(), echo, false, 0},
		{"past its deadline", expired, late, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs, logs := observer.New(zapcore.DebugLevel)
			r := gin.New()
			var gone bool
			r.GET("/x", func(c *gin.Context) {
				gone = ClientGone(c, zap.New(obs), tc.err)
				if !gone {
					Error(c, http.StatusInternalServerError, "internal", "internal error")
				}
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequestWithContext(tc.ctx, http.MethodGet, "/x", nil))
			assert.Equal(t, tc.gone, gone)
			if !tc.gone {
				assert.Equal(t, http.StatusInternalServerError, w.Code)
				assert.Zero(t, logs.Len())
				return
			}
			assert.Equal(t, StatusClientClosed, w.Code)
			assert.Empty(t, w.Body.String())
			assert.Equal(t, 1, logs.Len())
			assert.Equal(t, 1, logs.FilterLevelExact(tc.level).Len(), "logged at %s", tc.level)
		})
	}
}

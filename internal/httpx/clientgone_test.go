package httpx

import (
	"context"
	"errors"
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

// TestClientGone: only a request whose context is cancelled is a client gone (499, no body, a debug line); a live
// request and one past its deadline are left to the caller's error path.
func TestClientGone(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		gone bool
	}{
		{"cancelled", cancelled, true},
		{"live", t.Context(), false},
		{"past its deadline", expired, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs, logs := observer.New(zapcore.DebugLevel)
			r := gin.New()
			var gone bool
			r.GET("/x", func(c *gin.Context) {
				gone = ClientGone(c, zap.New(obs), errors.New("people: read: context canceled"))
				if !gone {
					Error(c, http.StatusInternalServerError, "internal", "internal error")
				}
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequestWithContext(tc.ctx, http.MethodGet, "/x", nil))
			assert.Equal(t, tc.gone, gone)
			if tc.gone {
				assert.Equal(t, StatusClientClosed, w.Code)
				assert.Empty(t, w.Body.String())
				assert.Equal(t, 1, logs.FilterLevelExact(zapcore.DebugLevel).Len())
				assert.Equal(t, logs.Len(), logs.FilterLevelExact(zapcore.DebugLevel).Len(), "nothing above debug")
			} else {
				assert.Equal(t, http.StatusInternalServerError, w.Code)
				assert.Zero(t, logs.Len())
			}
		})
	}
}

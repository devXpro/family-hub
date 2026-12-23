package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
)

// TestClientGoneIsNoFailure: a request whose client went away (its context cancelled) mid-request is answered
// 499 with no body and logged at debug only; the same store error with the client still there is the 500 and the
// error line it always was.
func TestClientGoneIsNoFailure(t *testing.T) {
	e := newEnv(t)
	acc, alice, _, _ := e.family()
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	token := e.session(alice, false)
	e.st.Fail("Modules.GetAccountModule", fmt.Errorf("modules: read: %w", context.Canceled))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := e.do(http.MethodGet, "/api/account/modules/school/status", nil, token,
		func(r *http.Request) { *r = *r.WithContext(ctx) })
	assert.Equal(t, httpx.StatusClientClosed, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Zero(t, e.logs.FilterLevelExact(zapcore.ErrorLevel).Len(), "no error line")
	assert.Equal(t, 1, e.logs.FilterMessage("the client went away").FilterLevelExact(zapcore.DebugLevel).Len())

	w = e.do(http.MethodGet, "/api/account/modules/school/status", nil, token)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, 1, e.logs.FilterMessage("admin: request failed").FilterLevelExact(zapcore.ErrorLevel).Len())
}

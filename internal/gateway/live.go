package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// liveDialTimeout bounds the WebSocket handshake with a module.
const liveDialTimeout = 10 * time.Second

// ErrLiveUnknown is the cause of DialLive's *UpstreamError when the module answered 404: it does not know the session.
var ErrLiveUnknown = errors.New("the module does not know the live session")

// DialLive opens the WebSocket of live session session to module m for viewer v (docs/CONTRACT.md, "Live sessions"):
// GET /hub/v1/live/{session} with the identity of scope live, clt hub, the viewer as sub, acc, name and role. The
// handshake has liveDialTimeout; the connection then lives on its own. A failure is an *UpstreamError (its cause
// ErrLiveUnknown for a 404). The caller closes the connection.
func (c *Caller) DialLive(ctx context.Context, m core.ModuleID, v core.Viewer, session string) (_ *websocket.Conn,
	err error) {
	if !contract.LiveSessionPattern.MatchString(session) {
		return nil, fmt.Errorf("gateway: %q is no live session id", session)
	}
	who, err := viewerSubject(v)
	if err != nil {
		return nil, err
	}
	start, status := time.Now(), 0
	defer func() {
		fields := []zap.Field{zap.String("module", string(m)), zap.String("account", string(who.account)),
			zap.String("person", string(who.person)), zap.String("scope", contract.ScopeLive),
			zap.Int("status", status), zap.Duration("duration", time.Since(start))}
		if err != nil {
			c.log.Warn("hub call failed", append(fields, zap.Error(err))...)
			return
		}
		c.log.Info("hub call", fields...)
	}()

	mod, _, err := c.modules.Get(ctx, m)
	if err != nil {
		return nil, fmt.Errorf("module %s: %w", m, err)
	}
	if mod.State != core.ModuleRunning {
		return nil, &UpstreamError{Module: m, Err: fmt.Errorf("the module is %s", mod.State)}
	}
	u, err := upstreamURL(mod, contract.LivePath(session), "")
	if err != nil {
		return nil, &UpstreamError{Module: m, Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, liveDialTimeout)
	defer cancel()
	// The request the identity is signed for: the handshake's method and target, and no body.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("module %s: %w", m, err)
	}
	token, err := c.mint.token(who, mod.ID, contract.ClientHub, contract.ScopeLive, req, nil)
	if err != nil {
		return nil, fmt.Errorf("module %s: %w", m, err)
	}
	h := http.Header{}
	h.Set(contract.IdentityHeader, token)
	h.Set(requestIDHeader, core.NewID("req"))
	h.Set("User-Agent", "")
	conn, resp, derr := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: c.client.client,
		HTTPHeader: h})
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close() // the start of a refusal's body, which nothing reads
		}
	}
	if derr != nil {
		cause := withoutURL(derr)
		if status == http.StatusNotFound {
			cause = ErrLiveUnknown
		}
		return nil, &UpstreamError{Module: m, Status: status, Err: cause}
	}
	return conn, nil
}

package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

const requestIDHeader = "X-Request-Id"

// target is an authorized call on its way to a module.
type target struct {
	module core.Module
	person core.Person
	client string       // the clt claim
	scope  string       // the scp claim
	app    string       // the app claim: the native app of an app API call
	public bool         // a call to the public sub-path of the app API: X-Hub-Public, nobody named
	grant  core.GrantID // the caller's grant, which the module's session ids are bound to (MCP only)
	path   string       // the path the module gets, without the query
	// request copies the caller's headers that pass to the module, response the module's that pass back.
	request, response func(dst, src http.Header)
	// watch is the caller's access, re-checked while the answer is open; nil on the public sub-path.
	watch *streamAccess
	// failed answers a call the module did not answer (it cannot be reached, did not answer in time, or refused the
	// hub's identity) with the HTTP status the door logs for it, before any byte went out; nil answers that status
	// with the gateway's own error body, as the module doors do.
	failed func(status int)
	// relay passes the module's answer on to w in place of the module doors' header policy (response) and
	// mcpguard.Relay, and returns as Relay does; nil is the module doors' way. The bundle frames its answers itself
	// (bundleRelay).
	relay func(ctx context.Context, w http.ResponseWriter, resp *http.Response) error
	// wait, when set, runs on forward's goroutine from the moment the call is sent until the module's answer starts
	// or the call fails, which answered's closing tells, and returns then; nil is the module doors' way. The bundle
	// opens its event stream to the client there (bundleRelay.await).
	wait func(answered <-chan struct{})
	// reached, when set, is set once the request was written to the module whole (httptrace's WroteRequest without
	// an error), so that failed and the caller tell a call that never reached the module from one that may have run;
	// nil is the module doors' way, untraced.
	reached *atomic.Bool
}

// forward sends the call to the module with a fresh identity token and streams the answer back. The request's
// context is the call's: a caller that goes away cancels the module's request. The answer to a caller with an access
// (t.watch), of whatever type, is re-checked while it is open, and cut when the access ends (watchAccess).
func (g *Gateway) forward(c *gin.Context, e *logEntry, t target, body []byte) {
	ctx, cut := context.WithCancelCause(c.Request.Context())
	defer cut(nil)
	fail := func(status int, msg string) {
		if t.failed != nil {
			t.failed(status)
			return
		}
		writeError(c, status, codeUpstream, msg)
	}
	u, err := upstreamURL(t.module, t.path, c.Request.URL.RawQuery)
	if err != nil {
		g.log.Error("module address", append(callFields(c, e), zap.Int("status", http.StatusBadGateway),
			zap.Error(err))...)
		fail(http.StatusBadGateway, "the module cannot be reached")
		return
	}
	req, err := http.NewRequestWithContext(ctx, c.Request.Method, u.String(), bytes.NewReader(body))
	if err != nil {
		g.internal(c, e, "build the module request", withoutURL(err))
		return
	}
	header, token := contract.IdentityHeader, ""
	if t.public {
		header = contract.PublicHeader
		token, err = g.mint.public(t.module.ID, req, body)
	} else {
		who := subjectOf(t.person)
		who.app = t.app
		token, err = g.mint.token(who, t.module.ID, t.client, t.scope, req, body)
	}
	if err != nil {
		g.internal(c, e, "sign the identity", err)
		return
	}
	t.request(req.Header, c.Request.Header)
	setHubHeaders(req, header, token, e.requestID)
	if t.reached != nil {
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					t.reached.Store(true)
				}
			},
		}))
	}

	resp, err := g.send(req, t.wait)
	if err != nil {
		if ctx.Err() != nil {
			e.clientGone = true
			return
		}
		status, msg := http.StatusBadGateway, "the module cannot be reached"
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			status, msg = http.StatusGatewayTimeout, "the module did not answer in time"
		}
		g.log.Warn("module call failed", append(callFields(c, e), zap.Int("status", status),
			zap.Error(withoutURL(err)))...)
		fail(status, msg)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		// The module refused the hub's own identity token. Passed on, the 401 would send the assistant into a new
		// OAuth round that cannot help.
		g.log.Error("the module refused the identity token", append(callFields(c, e),
			zap.Int("status", http.StatusBadGateway))...)
		fail(http.StatusBadGateway, "the module refused the hub's identity")
		return
	}
	relay := t.relay
	if relay == nil {
		t.response(c.Writer.Header(), resp.Header)
		g.wrapSessions(c.Writer.Header(), t)
		if was, changed := passiveAnswer(c.Writer.Header(), resp.StatusCode, resp.ContentLength); changed {
			g.log.Warn("a module's answer goes out as a download: a browser would render or run its type",
				append(callFields(c, e), zap.Int("status", resp.StatusCode), zap.String("type", was))...)
		}
		relay = func(ctx context.Context, w http.ResponseWriter, resp *http.Response) error {
			return g.guard.Relay(ctx, w, resp.StatusCode, resp.Body)
		}
	}
	if t.watch != nil {
		defer g.watchAccess(ctx, cut, t.watch, callFields(c, e))()
	}
	if err := relay(ctx, c.Writer, resp); err != nil {
		var ended accessEnded
		switch {
		case errors.As(context.Cause(ctx), &ended):
			e.streamCut = ended.what
		case ctx.Err() != nil:
			e.clientGone = true
		default:
			g.log.Warn("streaming the module's answer", append(callFields(c, e), zap.Int("status", resp.StatusCode),
				zap.Error(withoutURL(err)))...)
		}
	}
}

// send sends req to its module through the gateway's transport. With wait (target.wait), the request runs on a
// goroutine of its own while wait runs on the caller's, until the answer's headers came or the request failed; a
// panic there is that request's error, logged, as net/http's recover makes one on the caller's goroutine.
func (g *Gateway) send(req *http.Request, wait func(answered <-chan struct{})) (*http.Response, error) {
	if wait == nil {
		return g.proxied.client.Do(req)
	}
	var resp *http.Response
	var err error
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		defer func() { // net/http's own recover covers the caller's goroutine, not this one
			if p := recover(); p != nil {
				resp, err = nil, fmt.Errorf("the module request panicked: %v", p)
				g.log.Error("a module request panicked", zap.String("panic", fmt.Sprint(p)), zap.Stack("stack"))
			}
		}()
		resp, err = g.proxied.client.Do(req)
	}()
	wait(answered)
	<-answered
	return resp, err
}

// callFields are the log fields that name a module call beside its "module call" line: the route's template
// (/api/:id/*rest), never the path or the query, which may hold a capability or an id the caller sent.
func callFields(c *gin.Context, e *logEntry) []zap.Field {
	return []zap.Field{zap.String("request_id", e.requestID), zap.String("door", e.door),
		zap.String("route", c.FullPath()), zap.String("module", string(e.module))}
}

// withoutURL is err without the request URL that Go's HTTP client quotes in a *url.Error: the operation and the
// cause stay, the caller's path and query go.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// wrapSessions binds every session id the module handed out in h to the caller's grant (sessionBinder). An id that
// is too long or not visible ASCII (validSessionID) is dropped and logged with its length only.
func (g *Gateway) wrapSessions(h http.Header, t target) {
	k := http.CanonicalHeaderKey(mcpguard.SessionHeader)
	ids := h[k]
	if len(ids) == 0 {
		return
	}
	wrapped := make([]string, 0, len(ids))
	for _, id := range ids {
		if !validSessionID(id) {
			g.log.Warn("a module's session id is dropped: empty, longer than the cap or not visible ASCII",
				zap.String("module", string(t.module.ID)), zap.Int("bytes", len(id)),
				zap.Int("max_bytes", maxSessionIDBytes))
			continue
		}
		wrapped = append(wrapped, g.sessions.wrap(t.module.ID, t.grant, id))
	}
	if len(wrapped) == 0 {
		delete(h, k)
		return
	}
	h[k] = wrapped
}

// setHubHeaders adds what the hub itself tells a module, its signed token in header (X-Hub-Identity, or X-Hub-Public
// on the public sub-path), and keeps Go's default User-Agent off: only the listed headers reach a module.
func setHubHeaders(req *http.Request, header, token, requestID string) {
	req.Header.Set(header, token)
	req.Header.Set(requestIDHeader, requestID)
	req.Header.Set("User-Agent", "")
}

// upstreamURL is the module's base URL with path and the caller's raw query. The base comes from the deployer and
// must be a bare http(s) origin.
func upstreamURL(m core.Module, path, rawQuery string) (*url.URL, error) {
	base, err := url.Parse(m.Upstream)
	if err != nil {
		return nil, fmt.Errorf("module %s: upstream: %w", m.ID, err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil ||
		(base.Path != "" && base.Path != "/") || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("module %s: upstream %q is not a bare http(s) origin", m.ID, m.Upstream)
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("module %s: the path is not absolute", m.ID)
	}
	return &url.URL{Scheme: base.Scheme, Host: base.Host, Path: path, RawQuery: rawQuery}, nil
}

// maxModuleHeaderBytes caps the header of a module's answer; a module that sends more gets its call answered 502.
const maxModuleHeaderBytes = 64 << 10

// proxyClient is the HTTP client for the module networks.
type proxyClient struct {
	transport *http.Transport
	client    *http.Client
}

// newProxyClient returns a client whose answers must start within headerTimeout; 0 leaves that to the context.
func newProxyClient(headerTimeout time.Duration) *proxyClient {
	t := &http.Transport{
		// Modules live on the hub's own networks: never through an HTTP_PROXY of the environment.
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:           64,
		MaxIdleConnsPerHost:    16,
		IdleConnTimeout:        90 * time.Second,
		ResponseHeaderTimeout:  headerTimeout,
		MaxResponseHeaderBytes: maxModuleHeaderBytes,
		// No Accept-Encoding: modules answer plain, and gzip never holds an event stream back.
		DisableCompression: true,
	}
	return &proxyClient{
		transport: t,
		client: &http.Client{
			Transport: t,
			// A module's redirect goes back as it is; its Location header does not pass.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (p *proxyClient) close() { p.transport.CloseIdleConnections() }

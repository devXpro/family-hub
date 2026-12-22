package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// /mcp/all is the bundle (contract.BundleID): one MCP connector that carries the tools of every module of the
// caller's bundle (modules.BundleSelector, re-checked by modules.BundleMembers). Its access check is the module
// door's, for resource "all": mcpguard checks the token, the person and the catalog's switch, and a native app's token
// is 403. The request holds an in-flight place in "all" and a tool call one in the tool's module. The door reads the
// body itself (bundle_parse.go) and that reading decides: a tools/call goes to its module as a module door sends it
// (bundle_call.go); everything else is the Go SDK's stateless server of the caller's bundle (bundleServer), so the
// protocol of both eras (initialize and server/discover, 2024-11-05 to 2026-07-28) is the SDK's. It declares tools
// only, without listChanged: an assistant opens no subscriptions/listen stream on it, and one that does gets it
// acknowledged with nothing and closed at once (the SDK's answer when nothing can be subscribed to). No prompts, no
// resources (-32601).

// doorBundle is the bundle's door, as the log names it.
const doorBundle = "bundle"

// The answers' cache hints: the bundle's lists are the person's own, and change when the ticks or access do.
const (
	bundleCacheScope = "private"
	bundleCacheTTLMs = 60000
	bundleServerName = "family-hub"
	bundleTitle      = "Family Hub"
)

// defaultBundleWriteTimeout is how long an answer of the bundle's SDK server may take to be written.
const defaultBundleWriteTimeout = time.Minute

// serveBundle is /mcp/all.
func (g *Gateway) serveBundle(c *gin.Context) {
	e := begin(c, doorBundle)
	e.module = contract.BundleID
	defer g.logCall(c, e)
	if g.deps.Bundle == nil || c.Param("rest") != "" {
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return
	}
	g.guard.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		c.Request = r
		info, _ := mcpguard.AccessFrom(r.Context())
		person, _ := mcpguard.PersonFrom(r.Context())
		e.account, e.person, e.client = info.AccountID, info.PersonID, string(info.Assistant)
		if info.ResourceID != contract.BundleID {
			g.internal(c, e, "the access check and the route name different resources",
				fmt.Errorf("token for %q, route to the bundle", info.ResourceID))
			return
		}
		if core.IsAppClient(info.Assistant) {
			writeError(c, http.StatusForbidden, codeForbidden, "a native app's token is for /api/<module> only")
			return
		}
		if r.Method != http.MethodPost { // the SDK's answer of a stateless server, before the bundle is built
			c.Writer.Header().Set("Allow", http.MethodPost)
			http.Error(c.Writer, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		release, ok := g.guard.Admit(c.Writer, info.AccountID, contract.BundleID)
		if !ok {
			return
		}
		defer release()
		body, ok := mcpguard.ReadBody(c.Writer, c.Request)
		if !ok {
			return
		}
		if isBatch(body) {
			e.rpc = "batch"
			writeInvalidRequest(c.Writer, "the Family Hub connector takes one JSON-RPC message per request")
			return
		}
		msg, refusal := readBundleBody(body)
		e.rpc = msg.logName()
		if refusal != nil {
			e.rpc = refusedRPC(msg, refusal)
			if e.rpc == "tools/call" {
				e.tool = "unknown"
			}
			g.refuseCall(c, e, refusal)
			return
		}
		if refusal := checkRoutingHeaders(c.Request.Header, msg); refusal != nil {
			if e.rpc == "tools/call" {
				e.tool = "unknown"
			}
			g.refuseCall(c, e, refusal)
			return
		}
		if msg.method == "tools/call" {
			g.bundleCall(c, e, info, person, msg, body)
			return
		}
		w := newAnswerWriter(c.Writer)
		w.deadline(g.bundleWriteTimeout) // the SDK answers at once: an assistant that does not read it cannot hold it
		srv, err := g.bundleServer(r.Context(), person, string(info.Assistant), e.requestID)
		if err != nil {
			g.internal(c, e, "list the bundle", err)
			return
		}
		req := r.Clone(r.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
			Stateless: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: mcpguard.MaxBodyBytes,
			DisableLocalhostProtection: true, // behind the hub's own checks: the Host is the hub's, not a loopback name
		}).ServeHTTP(w, req)
		if r.Context().Err() != nil {
			e.clientGone = true
		}
	})).ServeHTTP(c.Writer, c.Request)
}

// bundleServer is the MCP server of person p's bundle as their assistant client sees it: the tools and the merged
// instructions of its modules, built once for what they are made of (bundle_views.go). A module whose definitions
// cannot be fetched now is left out of this request (logged). It serves everything of the bundle but tools/call,
// which the door sends to the modules itself (bundleCall).
func (g *Gateway) bundleServer(ctx context.Context, p core.Person, client, requestID string) (*mcp.Server, error) {
	b, err := modules.BundleOf(ctx, g.deps.Modules, g.deps.Bundle, p)
	if err != nil {
		return nil, err
	}
	g.warnLeftOut(ctx, b.LeftOut)
	listed := make([]*moduleDefs, len(b.Members))
	failed := make([]error, len(b.Members))
	var wg sync.WaitGroup
	for i, m := range b.Members {
		wg.Go(func() {
			d, err := g.memberDefs(ctx, m, p, client, requestID)
			listed[i], failed[i] = &d, err
		})
	}
	wg.Wait()
	for i, m := range b.Members {
		if failed[i] != nil {
			listed[i] = nil
			if ctx.Err() == nil {
				msg := "bundle: a module is left out: its tools cannot be listed"
				if errors.Is(failed[i], errDefsTooLarge) {
					msg = "bundle: a module is left out: its definitions are larger than the bundle takes"
					g.auditTooLarge(ctx, m)
				}
				g.log.Warn(msg,
					zap.String("request_id", requestID), zap.String("module", string(m.Module.ID)),
					zap.Error(withoutURL(failed[i])))
			}
		}
	}
	holder := viewHolder{account: p.AccountID, person: p.ID, client: client}
	return g.views.get(keyOfView(b, listed), holder, func() *mcp.Server {
		view, tooLarge := buildBundle(b, listed)
		for _, m := range tooLarge {
			g.log.Warn("bundle: a module is left out: its definitions, as the bundle lists them, are larger than "+
				"the bundle takes", zap.String("request_id", requestID), zap.String("module", string(m.Module.ID)))
			g.auditTooLarge(ctx, m)
		}
		return g.newBundleServer(view)
	}), nil
}

// newBundleServer is the MCP server of view.
func (g *Gateway) newBundleServer(view bundleView) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: bundleServerName, Title: bundleTitle, Version: g.version},
		&mcp.ServerOptions{
			Instructions: view.instructions,
			Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
			SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) {
				c.CacheScope, c.TTLMs = bundleCacheScope, bundleCacheTTLMs
			},
		})
	srv.AddReceivingMiddleware(onlyTools)
	for _, t := range view.tools {
		g.addBundleTool(srv, t)
	}
	return srv
}

// ActionBundleLeftOut audits, as a system entry the admin reads, a module or a tool the bundle leaves out: Target the
// module, Detail its reason (modules.LeftOutServiceWord, LeftOutNameTaken, LeftOutNameTooLong, LeftOutTooLarge) and,
// for a tool, its name and the bundle name it would have had, and the other modules of the clash ("with", by comma).
// Each is audited once while the hub runs: a clash when a bundle request first finds it, definitions too large once per
// version of the module.
const ActionBundleLeftOut = "bundle.left_out"

// auditLeftOut audits l once while the hub runs for key (ActionBundleLeftOut); a failure to audit is logged, and the
// next request that finds it tries again.
func (g *Gateway) auditLeftOut(ctx context.Context, key string, l modules.LeftOut) {
	if g.deps.Audit == nil {
		return
	}
	if _, done := g.leftOutAudited.LoadOrStore(key, true); done {
		return
	}
	detail := map[string]string{"reason": l.Reason}
	if l.Tool != "" {
		detail["tool"], detail["bundle_name"] = l.Tool, l.Name
	}
	if len(l.Others) > 0 {
		others := make([]string, len(l.Others))
		for i, o := range l.Others {
			others[i] = string(o)
		}
		detail["with"] = strings.Join(others, ",")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := g.deps.Audit.Append(ctx, core.AuditEntry{At: g.deps.Now().UTC(), Action: ActionBundleLeftOut,
		Target: string(l.Module), Detail: detail}); err != nil {
		g.leftOutAudited.Delete(key)
		g.log.Warn("bundle: cannot audit what the bundle leaves out", zap.String("module", string(l.Module)),
			zap.Error(err))
	}
}

// auditTooLarge audits member m, left out for definitions larger than the bundle takes, once for its version.
func (g *Gateway) auditTooLarge(ctx context.Context, m modules.BundleMember) {
	g.auditLeftOut(ctx, fmt.Sprintf("%s|%s|%s|%s", m.Module.ID, m.Module.Version, m.Module.Commit,
		modules.LeftOutTooLarge), modules.LeftOut{Module: m.Module.ID, Reason: modules.LeftOutTooLarge})
}

// warnLeftOut logs, at warn and once while the hub runs for each, what the bundle leaves out of the modules'
// manifests (modules.MakeBundle): two modules with one service word, two tools with one bundle name, a name that is
// too long; and audits it for the admin (auditLeftOut). Every bundle request finds the same ones; the admin needs to
// hear of each once.
func (g *Gateway) warnLeftOut(ctx context.Context, out []modules.LeftOut) {
	for _, l := range out {
		key := fmt.Sprintf("%s|%s|%s|%v", l.Module, l.Tool, l.Reason, l.Others)
		g.auditLeftOut(ctx, key, l)
		if _, logged := g.leftOutLogged.LoadOrStore(key, true); logged {
			continue
		}
		fields := []zap.Field{zap.String("module", string(l.Module)), zap.String("reason", l.Reason)}
		if l.Tool != "" {
			fields = append(fields, zap.String("tool", l.Tool), zap.String("bundle_name", l.Name))
		}
		if len(l.Others) > 0 {
			others := make([]string, len(l.Others))
			for i, o := range l.Others {
				others[i] = string(o)
			}
			fields = append(fields, zap.Strings("with", others))
		}
		msg := "a tool is left out of the bundle"
		if l.Tool == "" {
			msg = "a module is left out of the bundle: another module has its service word"
		}
		g.log.Warn(msg, fields...)
	}
}

// addBundleTool adds t to srv, leaving it out, logged, when the SDK refuses its definition (a schema it cannot take).
// Its handler is never called: the door sends every tools/call to the modules itself, and onlyTools refuses one that
// reaches the SDK all the same.
func (g *Gateway) addBundleTool(srv *mcp.Server, t bundleTool) {
	defer func() {
		if p := recover(); p != nil {
			g.log.Warn("a tool is left out of the bundle: the MCP SDK refuses its definition",
				zap.String("module", string(t.member.Module.ID)), zap.String("tool", t.original))
		}
	}()
	srv.AddTool(t.def, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nil, errCallThroughSDK
	})
}

// errCallThroughSDK is a tools/call that reached the bundle's SDK server: the door's reading routes every one of them
// to its module, so this is a second, independent guard.
var errCallThroughSDK = &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest,
	Message: "the Family Hub connector routes tool calls at its door"}

// refusedRPC is how the log names a request the door refused: its method, "response" for a message without one, and
// "invalid" for a body the door cannot read.
func refusedRPC(msg bundleMessage, r *rpcRefusal) string {
	switch r {
	case refuseNoMethod:
		return "response"
	case refuseUnparsable, refuseNotUTF8, refuseNotAnObject, refuseAmbiguous, refuseOddMethod:
		return "invalid"
	}
	return msg.logName()
}

// isBatch reports whether body is a JSON-RPC batch: a JSON array. The bundle refuses batches: every call of one would
// run at once on the request's one place in "all" (the SDK takes them from a client of 2025-03-26), and protocol
// 2025-06-18 and later have none.
func isBatch(body []byte) bool {
	b := bytes.TrimLeft(body, " \t\r\n")
	return len(b) > 0 && b[0] == '['
}

// writeInvalidRequest answers 400 with the JSON-RPC error -32600 (invalid request) and a null id, as the SDK answers
// a body it cannot take.
func writeInvalidRequest(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": nil,
		"error": &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: message}})
}

// onlyTools refuses what the bundle does not serve, prompts and resources, with -32601 (the SDK would answer their
// lists empty), and a tools/call (errCallThroughSDK).
func onlyTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch {
		case strings.HasPrefix(method, "prompts/") || strings.HasPrefix(method, "resources/") ||
			method == "completion/complete":
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "the bundle serves tools only"}
		case method == "tools/call":
			return nil, errCallThroughSDK
		}
		return next(ctx, method, req)
	}
}

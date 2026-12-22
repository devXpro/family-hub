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
// is 403. The request holds an in-flight place in "all" and each of its tool calls one in the tool's module. The MCP
// side is the Go SDK's stateless server, built for each request for the caller (bundleServer), so the protocol of
// both eras (initialize and server/discover, 2024-11-05 to 2026-07-28) is the SDK's. It declares tools only, without
// listChanged: an assistant opens no subscriptions/listen stream on it, and one that does gets it acknowledged with
// nothing and closed at once (the SDK's answer when nothing can be subscribed to). No prompts, no resources (-32601).

// doorBundle is the bundle's door, as the log names it.
const doorBundle = "bundle"

// The answers' cache hints: the bundle's lists are the person's own, and change when the ticks or access do.
const (
	bundleCacheScope = "private"
	bundleCacheTTLMs = 60000
	bundleServerName = "family-hub"
	bundleTitle      = "Family Hub"
)

const (
	defaultBundleCallTimeout = 3 * time.Minute
	defaultPingInterval      = 25 * time.Second // mcpguard's default
	// defaultBundleWriteTimeout is how long the rest of a bundle answer may take to be written once it is ready.
	defaultBundleWriteTimeout = time.Minute
)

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
		ctx, cut := context.WithCancelCause(r.Context())
		defer cut(nil)
		lease := g.budget.lease(info.AccountID)
		defer lease.release() // after the answer is written, or the deadline cut it
		bc := &bundleCall{e: e, info: info, person: person, watch: accessOf(r, info), ctx: ctx, cut: cut,
			ping: newPingWriter(c.Writer, g.pingInterval), lease: lease}
		srv, view, err := g.bundleServer(ctx, bc)
		if err != nil {
			g.internal(c, e, "list the bundle", err)
			return
		}
		if e.rpc == "tools/call" {
			e.tool = "unknown"
			if view.has(msg.name) {
				e.tool = msg.name
			}
		}
		if e.rpc != "tools/call" {
			bc.ping.deadline(g.bundleWriteTimeout) // the answer is ready now; a tool call's once it has the result
		}
		req := r.WithContext(ctx)
		req.Body = io.NopCloser(bytes.NewReader(body))
		mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
			Stateless: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: mcpguard.MaxBodyBytes,
			DisableLocalhostProtection: true, // behind the hub's own checks: the Host is the hub's, not a loopback name
		}).ServeHTTP(bc.ping, req)
		var ended accessEnded
		switch {
		case errors.As(context.Cause(ctx), &ended):
			e.streamCut = ended.what
		case r.Context().Err() != nil:
			e.clientGone = true
		}
	})).ServeHTTP(c.Writer, c.Request)
}

// bundleServer is the MCP server of bc's caller: the tools and the merged instructions of the modules of their bundle.
// A module whose definitions cannot be fetched now is left out of this request (logged).
func (g *Gateway) bundleServer(ctx context.Context, bc *bundleCall) (*mcp.Server, bundleView, error) {
	b, err := modules.BundleOf(ctx, g.deps.Modules, g.deps.Bundle, bc.person)
	if err != nil {
		return nil, bundleView{}, err
	}
	g.warnLeftOut(b.LeftOut)
	listed := make([]*moduleDefs, len(b.Members))
	failed := make([]error, len(b.Members))
	var wg sync.WaitGroup
	for i, m := range b.Members {
		wg.Go(func() {
			d, err := g.memberDefs(ctx, m, bc.person, string(bc.info.Assistant), bc.e.requestID)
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
				}
				g.log.Warn(msg,
					zap.String("request_id", bc.e.requestID), zap.String("module", string(m.Module.ID)),
					zap.Error(withoutURL(failed[i])))
			}
		}
	}
	view := buildBundle(b, listed)

	srv := mcp.NewServer(&mcp.Implementation{Name: bundleServerName, Title: bundleTitle, Version: g.version},
		&mcp.ServerOptions{
			Instructions: view.instructions,
			Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
			SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) {
				c.CacheScope, c.TTLMs = bundleCacheScope, bundleCacheTTLMs
			},
		})
	srv.AddReceivingMiddleware(onlyTools)
	added := view.tools[:0]
	for _, t := range view.tools {
		if g.addBundleTool(srv, bc, t) {
			added = append(added, t)
		}
	}
	view.tools = added
	return srv, view, nil
}

// warnLeftOut logs, at warn and once while the hub runs for each, what the bundle leaves out of the modules'
// manifests (modules.MakeBundle): two modules with one service word, two tools with one bundle name, a name that is
// too long. Every bundle request finds the same ones; the admin needs to hear of each once.
func (g *Gateway) warnLeftOut(out []modules.LeftOut) {
	for _, l := range out {
		key := fmt.Sprintf("%s|%s|%s|%v", l.Module, l.Tool, l.Reason, l.Others)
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

// addBundleTool adds t to srv, reporting false when the SDK refuses its definition (a schema it cannot take), which
// leaves the tool out, logged.
func (g *Gateway) addBundleTool(srv *mcp.Server, bc *bundleCall, t bundleTool) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			g.log.Warn("a tool is left out of the bundle: the MCP SDK refuses its definition",
				zap.String("module", string(t.member.Module.ID)), zap.String("tool", t.original),
				zap.Any("reason", p))
			ok = false
		}
	}()
	srv.AddTool(t.def, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args json.RawMessage
		if req.Params != nil {
			args = req.Params.Arguments
		}
		return g.callTool(ctx, bc, t, args)
	})
	return true
}

// refusedRPC is how the log names a request the door refused: its method, "response" for a message without one, and
// "invalid" for a body the door cannot read.
func refusedRPC(msg bundleMessage, r *rpcRefusal) string {
	switch r {
	case refuseNoMethod:
		return "response"
	case refuseUnparsable, refuseNotAnObject, refuseAmbiguous, refuseOddMethod:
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
// lists empty).
func onlyTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if strings.HasPrefix(method, "prompts/") || strings.HasPrefix(method, "resources/") ||
			method == "completion/complete" {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "the bundle serves tools only"}
		}
		return next(ctx, method, req)
	}
}

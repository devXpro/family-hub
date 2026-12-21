package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// A tool call of the bundle is one tools/call of the module the tool belongs to, under the tool's own name and with
// the same arguments (moduleRPC). It holds an in-flight place in that module for the caller's account, as a call of
// the module's own door does, and its access is re-checked while it runs, as an open answer of that door is: the
// bundle's token and grant, the person, and the person's access to that module (watchAccess). The outcome:
//   - a result goes back as the module sent it (every content type, structuredContent, isError, _meta);
//   - a JSON-RPC error goes back as a JSON-RPC error with its code and message;
//   - a result that asks for more input (MRTR, resultType input_required) is not relayed: a tool error says the
//     module's own connector is needed for this step;
//   - a module that cannot be reached, times out, refuses the hub's identity or fails (5xx) is a tool error.
//
// A caller that goes away cancels the module's request.

// callTool runs bundle tool t for bc with args.
func (g *Gateway) callTool(ctx context.Context, bc *bundleCall, t bundleTool, args json.RawMessage) (
	*mcp.CallToolResult, error) {
	start := time.Now()
	name := t.member.Name()
	sub := &logEntry{door: doorBundle, requestID: bc.e.requestID, start: start, module: t.member.Module.ID,
		account: bc.info.AccountID, person: bc.info.PersonID, client: string(bc.info.Assistant), rpc: "tools/call",
		tool: t.original}
	status := 0
	defer func() { g.logSubCall(sub, t.def.Name, status) }()
	defer bc.ping.deadline(g.bundleWriteTimeout) // the answer is ready: an assistant that does not read it cannot hold it

	release, ok := g.guard.TryAdmit(bc.info, t.member.Module.ID)
	if !ok {
		status = http.StatusTooManyRequests
		return toolError("Too many calls to " + name + " at once; try again shortly."), nil
	}
	defer release()

	var arguments map[string]json.RawMessage
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &arguments); err != nil {
			status = http.StatusBadRequest
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "arguments must be an object"}
		}
	}
	// The module's request ends with the bundle's: when its client goes away (the SDK cancels ctx only in the
	// current era), when the call takes too long, or when the access re-check cuts the answer.
	ctx, cancel := context.WithTimeout(ctx, g.bundleTimeout)
	defer cancel()
	stop := context.AfterFunc(bc.ctx, cancel)
	defer stop()
	watch := *bc.watch
	watch.module = t.member.Module.ID
	defer g.watchAccess(ctx, func(cause error) { bc.cut(cause); cancel() }, &watch, []zap.Field{
		zap.String("request_id", bc.e.requestID), zap.String("door", doorBundle),
		zap.String("module", string(t.member.Module.ID))})()
	stopPings := bc.ping.keepAlive()
	defer stopPings()

	params := map[string]any{"name": t.original}
	if arguments != nil {
		params["arguments"] = arguments
	}
	var res mcp.CallToolResult
	a, err := g.moduleRPC(ctx, moduleRequest{
		member: t.member, person: bc.person, client: string(bc.info.Assistant), era: t.era,
		requestID: bc.e.requestID, method: "tools/call", params: params, tool: t.def, arguments: arguments,
		into: &res, lease: bc.lease,
	})
	stopPings() // settled now: whether a ping went out decides how a JSON-RPC error goes back
	status = a.status
	switch {
	case err != nil && bc.ctx.Err() != nil:
		var ended accessEnded
		if errors.As(context.Cause(bc.ctx), &ended) {
			sub.streamCut = ended.what // the minute re-check ended the access
		} else {
			sub.clientGone = true
		}
		return nil, bc.ctx.Err()
	case errors.Is(err, errBundleBusy):
		bc.lease.release() // the answer is dropped: its bytes go back at once
		status = http.StatusServiceUnavailable
		g.log.Warn("bundle: a module's answer is dropped: the bundle's answer budget is used up",
			zap.String("request_id", bc.e.requestID), zap.String("module", string(t.member.Module.ID)),
			zap.String("tool", t.original))
		return toolError("The Family Hub is busy passing on other large answers; try " + name +
			" again in a moment."), nil
	case err != nil:
		if status == 0 {
			status = http.StatusBadGateway
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded) {
				status = http.StatusGatewayTimeout
			}
		}
		g.log.Warn("bundle: a module call failed", zap.String("request_id", bc.e.requestID),
			zap.String("module", string(t.member.Module.ID)), zap.String("tool", t.original),
			zap.Int("status", status), zap.Error(err))
		if errors.Is(err, errAnswerTooLarge) {
			bc.lease.release()
			return toolError(name + " answered with more than the bundle passes on; use " + name +
				"'s own connector for this."), nil
		}
		return unreachable(name), nil
	case a.rpcErr != nil && bc.ping.pinged():
		// The answer is an event stream that said 200 already; the SDK would write some errors as plain JSON with
		// another status after it. As a tool error, it is an event of the stream.
		return toolError(fmt.Sprintf("%s refused the call: %s (JSON-RPC error %d).", name, a.rpcErr.Message,
			a.rpcErr.Code)), nil
	case a.rpcErr != nil:
		return nil, &jsonrpc.Error{Code: a.rpcErr.Code, Message: a.rpcErr.Message}
	case a.status >= 300 || !a.hasResult:
		return unreachable(name), nil
	}
	if res.NeedsInput() {
		return toolError(name + " needs more input for this step, which the Family Hub connector cannot pass on; " +
			"use " + name + "'s own connector for it."), nil
	}
	for k := range res.Meta {
		if strings.HasPrefix(k, "io.modelcontextprotocol/") {
			delete(res.Meta, k) // the module's own protocol state (its serverInfo): the bundle is the server here
		}
	}
	return &res, nil
}

// logSubCall writes the "module call" line of one call the bundle made to a module.
func (g *Gateway) logSubCall(e *logEntry, bundleName string, status int) {
	fields := []zap.Field{
		zap.String("door", e.door),
		zap.String("request_id", e.requestID),
		zap.String("module", string(e.module)),
		zap.String("account", string(e.account)),
		zap.String("person", string(e.person)),
		zap.String("client", e.client),
		zap.String("method", http.MethodPost),
		zap.String("rpc", e.rpc),
		zap.String("tool", e.tool),
		zap.String("bundle_name", bundleName),
		zap.Int("status", status),
		zap.Duration("duration", time.Since(e.start)),
	}
	switch {
	case e.streamCut != "":
		fields = append(fields, zap.String("stream_cut", e.streamCut))
	case e.clientGone:
		fields = append(fields, zap.Bool("client_gone", true))
	}
	g.log.Info("module call", fields...)
}

func toolError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func unreachable(name string) *mcp.CallToolResult {
	return toolError(name + " cannot be reached right now; try again in a minute.")
}

// bundleCall is one request at the bundle door, as its tools see it.
type bundleCall struct {
	e      *logEntry
	info   core.AccessInfo
	person core.Person
	watch  *streamAccess           // the bundle's access; each tool call re-checks it with its own module
	ctx    context.Context         // the request's
	cut    context.CancelCauseFunc // ends the request: an access that ended cuts the whole answer
	ping   *pingWriter
	lease  *answerLease // what the request's answer holds of the budget, released once it is written
}

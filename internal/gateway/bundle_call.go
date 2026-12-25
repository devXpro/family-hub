package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// A tool call of the bundle never goes through the MCP SDK: the door sends it on to the module the tool belongs to
// as that module's own door sends a call (forward: the same transport, identity, header policy and access re-check),
// and streams the module's answer back as it comes. The bundle holds no answer in memory and decodes none, but it
// frames what reaches the assistant itself (bundleRelay, bundle_relay.go): all the modules of a bundle answer into
// one connection of the assistant, so the call a module gets carries a fresh id of the hub's, and only the response
// to that id (and the call's own progress) reaches the assistant, under the assistant's own id. In that response the
// mentions of the module's tools that the bundle renamed are rewritten to their bundle names as it streams
// (bundleRenames, nameRewrite): the module names its tools by its own names, the assistant knows the bundle's. When
// the module has not started its answer within a while (Options.BundleStreamAfter), an assistant that takes an event
// stream gets the hub's own, pinged while the module has not answered yet (bundleRelay.await).
//
// The door resolves the tool's bundle name with the same name table the bundle's tools/list and its consent use
// (modules.BundleOf), for the person now: a module they ticked that runs and that they may use. In the call it rewrites
// params.name (and Mcp-Name, when the client sent it) to the tool's own name, and the id to the hub's fresh one; the
// arguments, _meta and the protocol version are the client's, as a module door passes them. The module gets a fresh
// identity: aud the module, sub the person, clt the assistant of the bundle's token, scope mcp. The call holds an
// in-flight place in that module for the account, as a call of its own door does, besides the request's place in
// "all", for at most the call's total cap (Options.BundleCallTimeout).
//
// Until the module's response starts, the door answers for it: a name the person's bundle does not have is the
// JSON-RPC error "unknown tool"; a call that never reached the module (it could not be reached, the request was not
// written) is the tool error "<name> cannot be reached right now; try again in a minute."; one that did reach it and
// got no answer (no headers within the door's time, the call's total cap, a refused identity), and an answer that
// holds no valid response to the call (bundleRelay), is "<name> did not answer this call properly. It may still have
// done it: check before you try again." (failedText).

// bundleCall sends msg, a tools/call of the bundle request c (body), on to the module of its tool.
func (g *Gateway) bundleCall(c *gin.Context, e *logEntry, info core.AccessInfo, person core.Person, msg bundleMessage,
	body []byte) {
	ctx := c.Request.Context()
	b, err := modules.BundleOf(ctx, g.deps.Modules, g.deps.Bundle, person)
	if err != nil {
		g.internal(c, e, "list the bundle", err)
		return
	}
	g.warnLeftOut(ctx, b.LeftOut)
	tool, ok := bundleToolNamed(b, msg.name)
	if !ok {
		e.tool = "unknown"
		text := "unknown tool"
		if len(msg.name) <= maxEchoedToolBytes {
			text += " " + strconv.Quote(msg.name)
		}
		g.refuseCall(c, e, &rpcRefusal{status: http.StatusOK, id: msg.id, code: rpcInvalidParams, message: text,
			reason: "a tools/call of a tool the person's bundle does not have"})
		return
	}
	e.tool = msg.name
	m := b.Members[tool.Member]
	sub := &logEntry{door: doorBundle, requestID: e.requestID, start: time.Now(), module: m.Module.ID,
		account: info.AccountID, person: info.PersonID, client: string(info.Assistant), rpc: "tools/call",
		tool: tool.Tool.Name}
	status := 0 // what the door answered for the module, if it did
	defer func() {
		if status == 0 {
			status = c.Writer.Status()
		}
		g.logSubCall(sub, msg.name, status)
		e.clientGone, e.streamCut = sub.clientGone, sub.streamCut
	}()
	name := m.Name()
	var relay *bundleRelay  // the call's answer once it is sent
	var reached atomic.Bool // the call was written to the module (target.reached)
	answer := func(s int, text string) {
		status = s
		if relay != nil && relay.started { // the hub's event stream is open: the tool error is an event of it
			relay.end(s, text, "")
			_ = relay.flush()
			return
		}
		writeToolError(c, msg.id, text)
	}

	renames := bundleRenames(b, tool.Member)
	// with nothing renamed there is nothing to keep: the module's definitions are not needed
	textOnly := len(renames) > 0 && !g.rewritesStructured(m, person, string(info.Assistant), tool.Tool.Name)
	release, ok := g.guard.TryAdmit(info, m.Module.ID)
	if !ok {
		answer(http.StatusTooManyRequests, "Too many calls to "+name+" at once; try again shortly.")
		return
	}
	defer release()
	if inHubTree(m.Manifest.HTTP.MCP) {
		g.log.Warn("bundle: a module's MCP path is in the hub's tree; the call is not sent",
			zap.String("request_id", e.requestID), zap.String("module", string(m.Module.ID)))
		answer(http.StatusBadGateway, unreachableText(name))
		return
	}
	original, err := json.Marshal(tool.Tool.Name)
	if err != nil { // a string always encodes
		g.internal(c, e, "encode the tool's name", err)
		return
	}
	ours := newBundleCallID()
	call := splice(body, []span{{msg.idStart, msg.idEnd, []byte(strconv.Quote(ours))},
		{msg.nameStart, msg.nameEnd, original}})
	callCtx, stop := context.WithTimeoutCause(ctx, g.bundleCallTimeout, errBundleCallTooLong)
	defer stop()
	r := c.Request.Clone(callCtx)
	r.URL.RawQuery = "" // the module's MCP path, as the manifest has it
	c.Request = r
	watch := accessOf(r, info)
	watch.module = m.Module.ID
	relay = &bundleRelay{idle: g.bundleIdleTimeout, ping: g.ping, e: sub, status: &status, name: name, ours: ours,
		clientID: msg.id, progress: msg.progress, logging: msg.logging, renames: renames,
		textOnly: textOnly, takesEvents: acceptsEventStream(r.Header), streamAfter: g.bundleStreamAfter, w: c.Writer,
		rc: http.NewResponseController(c.Writer)}
	g.forward(c, sub, target{
		module: m.Module, person: person, client: string(info.Assistant), scope: contract.ScopeMCP,
		grant: info.GrantID, path: m.Manifest.HTTP.MCP, request: bundleRequestHeaders(tool.Tool.Name),
		watch: watch, wait: relay.await, relay: relay.relay, reached: &reached,
		failed: func(s int) { answer(s, failedText(name, reached.Load())) },
	}, call)
	if ctx.Err() == nil && relay.unanswered(c.Writer.Written()) { // the call's cap ended it before the module answered
		sub.clientGone, sub.answerEnd = false, answerTooLong
		answer(http.StatusGatewayTimeout, failedText(name, reached.Load()))
	}
}

// failedText is the tool error of a call the module gave no answer to: one that never reached the module (it could
// not be reached, the request was not written) can be tried again; one that did (no headers in the door's time, the
// total cap, a refused identity) may have been done, and the assistant must check before it tries again, or a write
// happens twice.
func failedText(name string, reached bool) string {
	if reached {
		return notProperlyText(name)
	}
	return unreachableText(name)
}

// acceptsEventStream reports whether a client's Accept takes an event stream, as the MCP SDK reads it:
// text/event-stream, text/* or */*, whatever their parameters.
func acceptsEventStream(h http.Header) bool {
	for _, v := range h.Values("Accept") {
		for _, part := range strings.Split(v, ",") {
			media, _, _ := strings.Cut(part, ";")
			switch strings.ToLower(strings.TrimSpace(media)) {
			case "text/event-stream", "text/*", "*/*":
				return true
			}
		}
	}
	return false
}

// rewritesStructured reports whether the answer of member m's tool (its own name) has its structuredContent
// rewritten: as the bundle listed the tool to this person and assistant, from the definitions the listing left in
// the cache (defsCache.peek), its output schema is missing or plain (structuredRewritten); a tool the module does not
// list has no schema to keep. The call never asks the module for its definitions: with none kept (a cold cache, a
// listing that failed), nothing says what the assistant was shown, and the structured result passes as it came.
func (g *Gateway) rewritesStructured(m modules.BundleMember, p core.Person, client, tool string) bool {
	defs, ok := g.defs.peek(memberDefsKey(m, p, client))
	if !ok {
		return false
	}
	for _, t := range defs.tools {
		if t.Name == tool {
			return structuredRewritten(t)
		}
	}
	return true
}

// span is the bytes [start, end) of a body and what replaces them.
type span struct {
	start, end int
	with       []byte
}

// splice is body with each of spans, which do not overlap, replaced.
func splice(body []byte, spans []span) []byte {
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	n := len(body)
	for _, s := range spans {
		n += len(s.with) - (s.end - s.start)
	}
	out, at := make([]byte, 0, n), 0
	for _, s := range spans {
		out = append(append(out, body[at:s.start]...), s.with...)
		at = s.end
	}
	return append(out, body[at:]...)
}

// bundleToolNamed is the tool of b named name.
func bundleToolNamed(b modules.Bundle, name string) (modules.BundleTool, bool) {
	for _, t := range b.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return modules.BundleTool{}, false
}

// bundleRequestHeaders is the header policy of a bundle call: the module door's (mcpguard.RequestHeaders), but no
// session id, as the bundle is stateless and a module's session would not be the bundle's; and Mcp-Method and
// Mcp-Name as the call the module gets says (tools/call, the tool's own name), when the client sent them or speaks a
// protocol that has them. The door checked the client's against its body (checkRoutingHeaders).
func bundleRequestHeaders(original string) func(dst, src http.Header) {
	return func(dst, src http.Header) {
		mcpguard.RequestHeaders(dst, src)
		dst.Del(mcpguard.SessionHeader)
		standard := src.Get("Mcp-Protocol-Version") >= eraCurrent
		for h, v := range map[string]string{methodHeader: "tools/call", nameHeader: original} {
			dst.Del(h)
			if standard || len(src.Values(h)) > 0 {
				dst.Set(h, v)
			}
		}
	}
}

// The MCP headers that say what a request is (SEP-2243).
const (
	methodHeader = "Mcp-Method"
	nameHeader   = "Mcp-Name"
)

// checkRoutingHeaders refuses a request whose Mcp-Method, or for a tools/call Mcp-Name, says another request than
// its body, or says it twice: 400 with -32020, as the MCP SDK refuses one (SEP-2243). A gateway or a module that
// routes on these headers would otherwise run what the door never saw. A request without them passes.
func checkRoutingHeaders(h http.Header, msg bundleMessage) *rpcRefusal {
	differs := func(name, want string) bool {
		vs := h.Values(name)
		return len(vs) > 0 && (len(vs) != 1 || vs[0] != want)
	}
	if msg.method == "" || (!differs(methodHeader, msg.method) &&
		(msg.method != "tools/call" || !differs(nameHeader, msg.name))) {
		return nil
	}
	return &rpcRefusal{status: http.StatusBadRequest, id: msg.id, code: mcp.CodeHeaderMismatch,
		message: "Header mismatch: Mcp-Method or Mcp-Name does not match the request's body",
		reason:  "Mcp-Method or Mcp-Name does not match the body"}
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
	if e.answerEnd != "" {
		fields = append(fields, zap.String("answer_end", e.answerEnd))
	}
	if e.renamed > 0 {
		fields = append(fields, zap.Int("renamed", e.renamed))
	}
	for _, d := range []struct {
		key string
		n   int
	}{{"dropped_responses", e.dropped.responses}, {"dropped_requests", e.dropped.requests},
		{"dropped_notifications", e.dropped.notifications}, {"dropped_invalid", e.dropped.invalid}} {
		if d.n > 0 {
			fields = append(fields, zap.Int(d.key, d.n))
		}
	}
	g.log.Info("module call", fields...)
}

func unreachableText(name string) string {
	return name + " cannot be reached right now; try again in a minute."
}

func notProperlyText(name string) string {
	return name + " did not answer this call properly. It may still have done it: check before you try again."
}

// toolErrorAnswer is the JSON-RPC response of a tool error the door answers for a module.
type toolErrorAnswer struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  toolErrorResult `json:"result"`
}

type toolErrorResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// writeToolError answers the tools/call of id with a tool error of text, as JSON, the way an MCP server answers one.
func writeToolError(c *gin.Context, id json.RawMessage, text string) {
	c.AbortWithStatusJSON(http.StatusOK, toolErrorAnswer{JSONRPC: "2.0", ID: id,
		Result: toolErrorResult{Content: []textContent{{Type: "text", Text: text}}, IsError: true}})
}

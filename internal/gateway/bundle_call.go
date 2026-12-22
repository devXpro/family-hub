package gateway

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// A tool call of the bundle never goes through the MCP SDK: the door sends it on to the module the tool belongs to
// exactly as that module's own door sends a call (forward), and streams the module's answer back as it comes, JSON or
// an event stream, with the module door's pings, header policy and access re-check. So the bundle holds no answer in
// memory and decodes none, and whatever the module does (a long call, progress notifications, a result that asks for
// more input, a JSON-RPC error) reaches the assistant as the module sent it.
//
// The door resolves the tool's bundle name with the same name table the bundle's tools/list and its consent use
// (modules.BundleOf), for the person now: a module they ticked that runs and that they may use. In the call it rewrites
// only params.name (and Mcp-Name, when the client sent it) to the tool's own name; the id, the arguments, _meta and
// the protocol version are the client's, as a module door passes them. The module gets a fresh identity: aud the
// module, sub the person, clt the assistant of the bundle's token, scope mcp. The call holds an in-flight place in
// that module for the account, as a call of its own door does, besides the request's place in "all".
//
// Until the module answers, the door answers for it: a name the person's bundle does not have is the JSON-RPC error
// "unknown tool", and a module that cannot be reached, does not answer within the door's time or refuses the hub's
// identity is a tool error ("<name> cannot be reached right now; try again in a minute."). Once the module has
// answered, nothing is rewritten.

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
	answer := func(s int, text string) {
		status = s
		writeToolError(c, msg.id, text)
	}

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
	call := make([]byte, 0, len(body)+len(original))
	call = append(append(append(call, body[:msg.nameStart]...), original...), body[msg.nameEnd:]...)
	r := c.Request.Clone(ctx)
	r.URL.RawQuery = "" // the module's MCP path, as the manifest has it
	c.Request = r
	watch := accessOf(r, info)
	watch.module = m.Module.ID
	g.forward(c, sub, target{
		module: m.Module, person: person, client: string(info.Assistant), scope: contract.ScopeMCP,
		grant: info.GrantID, path: m.Manifest.HTTP.MCP, request: bundleRequestHeaders(msg.name, tool.Tool.Name),
		response: copyHeaders([]string{"Content-Type"}), watch: watch,
		failed: func(s int) { answer(s, unreachableText(name)) },
	}, call)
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
// session id, as the bundle is stateless and a module's session would not be the bundle's, and Mcp-Name, when it
// names the bundle tool, as the tool's own name.
func bundleRequestHeaders(bundleName, original string) func(dst, src http.Header) {
	return func(dst, src http.Header) {
		mcpguard.RequestHeaders(dst, src)
		dst.Del(mcpguard.SessionHeader)
		if vs := dst.Values("Mcp-Name"); len(vs) == 1 && vs[0] == bundleName {
			dst.Set("Mcp-Name", original)
		}
	}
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

func unreachableText(name string) string {
	return name + " cannot be reached right now; try again in a minute."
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

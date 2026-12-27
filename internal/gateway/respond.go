package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Error codes of the gateway's own answers, {"error":<code>,"message":…} (§5.2); internal is a failure of the hub
// itself. The 401s (unauthorized, invalid_token), which assistants act on by the WWW-Authenticate header, are
// mcpguard's.
const (
	codeNotFound    = "not_found"
	codeForbidden   = "forbidden"
	codeInvalid     = "invalid"
	codeUpstream    = "upstream"
	codeInternal    = "internal"
	codeRateLimited = "rate_limited" // the public sub-path's limits; mcpguard writes the same for its own
)

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeError(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, errorBody{Error: code, Message: msg})
}

// internal answers 500 and logs why. The errors come from the hub's own services and never hold a credential.
func (g *Gateway) internal(c *gin.Context, e *logEntry, what string, err error) {
	if httpx.ClientGone(c, g.log, err) {
		return
	}
	g.log.Error("gateway: "+what, zap.String("request_id", e.requestID), zap.String("module", string(e.module)),
		zap.Error(err))
	writeError(c, http.StatusInternalServerError, codeInternal, "internal error")
}

// logEntry is the log line of one call. It holds ids and names of methods and tools only: never arguments,
// results, credentials or a person's name.
type logEntry struct {
	door       string
	requestID  string
	start      time.Time
	module     core.ModuleID
	account    core.AccountID
	person     core.PersonID
	client     string
	rpc        string
	tool       string
	clientGone bool
	streamCut  string // what of the caller's access ended while its answer was open (watchAccess)
	// a bundle call's (bundleRelay): what of the module's answer was dropped, and why its answer was not the module's
	// response
	dropped   relayDrops
	answerEnd string
	renamed   int // the mentions of renamed tools rewritten in its response (nameRewrite)
}

// begin starts a call at door: its log entry, and the security headers of every answer (mcpguard.SecureHeaders:
// whatever a module sends is served from the hub's own origin and is one family's alone, so no browser may sniff,
// render or frame it and no cache may keep it).
func begin(c *gin.Context, door string) *logEntry {
	mcpguard.SecureHeaders(c.Writer.Header())
	return &logEntry{door: door, requestID: core.NewID("req"), start: time.Now()}
}

func (g *Gateway) logCall(c *gin.Context, e *logEntry) {
	fields := []zap.Field{
		zap.String("door", e.door),
		zap.String("request_id", e.requestID),
		zap.String("module", string(e.module)),
		zap.String("account", string(e.account)),
		zap.String("person", string(e.person)),
		zap.String("client", e.client),
		zap.String("method", c.Request.Method),
		zap.String("rpc", e.rpc),
		zap.String("tool", e.tool),
		zap.Int("status", c.Writer.Status()),
		zap.Duration("duration", time.Since(e.start)),
	}
	if e.clientGone {
		fields = append(fields, zap.Bool("client_gone", true))
	}
	if e.streamCut != "" {
		fields = append(fields, zap.String("stream_cut", e.streamCut))
	}
	g.log.Info("module call", fields...)
}

// rpcMethodPattern is what a JSON-RPC method name of MCP looks like, e.g. "tools/call".
var rpcMethodPattern = regexp.MustCompile(`^[A-Za-z0-9_./$-]{1,64}$`)

// rpcSummary names the JSON-RPC method of an MCP request and, for tools/call, the tool, for the log. Only a method
// that looks like one and a tool the manifest declares are named, so nothing a caller typed reaches the log.
func rpcSummary(body []byte, man contract.Manifest) (method, tool string) {
	body = bytes.TrimSpace(body)
	switch {
	case len(body) == 0:
		return "", ""
	case body[0] == '[':
		return "batch", ""
	}
	var msg struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return "invalid", ""
	}
	switch {
	case msg.Method == "":
		return "response", "" // the answer to a request the module sent the client
	case !rpcMethodPattern.MatchString(msg.Method):
		return "other", ""
	case msg.Method == "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(msg.Params, &p) // a missing or odd name is logged as "unknown"
		return msg.Method, declaredTool(man, p.Name)
	}
	return msg.Method, ""
}

// declaredTool returns name when the manifest declares such a tool, else "unknown".
func declaredTool(man contract.Manifest, name string) string {
	for _, t := range man.Tools {
		if t.Name == name {
			return name
		}
	}
	return "unknown"
}

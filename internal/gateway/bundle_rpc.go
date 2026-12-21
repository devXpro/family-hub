package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle talks to a module as an MCP client would, one stateless POST per request, through the gateway's own
// transport and with a fresh identity (sub the person, clt the assistant of the bundle's token, scp mcp) for each:
// every module is stateless, so no session and no initialize come first. It speaks protocol 2026-07-28 (the
// Mcp-Method, Mcp-Name and Mcp-Param-* headers and the _meta of SEP-2575), or 2025-06-18 to a module that does not
// answer server/discover (bundle_defs.go).

const (
	eraCurrent = "2026-07-28"
	eraLegacy  = "2025-06-18"
	// maxModuleAnswerBytes caps a module's answer to the bundle; a tool result may carry an embedded file.
	maxModuleAnswerBytes = 8 << 20
	// bundleRPCID is the id of every request the bundle sends: each POST is a request of its own.
	bundleRPCID = 1
)

// moduleRequest is one request of the bundle to a module.
type moduleRequest struct {
	member    modules.BundleMember
	person    core.Person
	client    string // the clt claim: the assistant of the bundle's token
	era       string
	requestID string // the X-Request-Id: the bundle request's
	method    string
	params    map[string]any             // without _meta, which the era decides
	tool      *mcp.Tool                  // a tools/call's tool, for Mcp-Param-*; nil otherwise
	arguments map[string]json.RawMessage // a tools/call's arguments, for Mcp-Param-*
}

// moduleAnswer is the outcome of a request a module answered.
type moduleAnswer struct {
	status int
	result json.RawMessage // the JSON-RPC result, or nil
	rpcErr *jsonrpc.Error  // the JSON-RPC error, or nil
}

// errModuleRefusedIdentity is a module's 401 to the hub's own identity.
var errModuleRefusedIdentity = errors.New("the module refused the hub's identity")

// errAnswerTooLarge is an answer past maxModuleAnswerBytes.
var errAnswerTooLarge = errors.New("the module's answer is larger than the bundle passes on")

// rpcMessage is a JSON-RPC message of a module's answer.
type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *jsonrpc.Error  `json:"error"`
}

// moduleRPC sends r to its module and reads the answer to it: JSON, or an event stream in which it skips everything
// but the message with the request's id. An error is a failure to get an answer at all: the module is unreachable,
// timed out, refused the identity, or answered something that is no answer.
func (g *Gateway) moduleRPC(ctx context.Context, r moduleRequest) (moduleAnswer, error) {
	body, err := moduleRequestBody(r)
	if err != nil {
		return moduleAnswer{}, err
	}
	u, err := upstreamURL(r.member.Module, r.member.Manifest.HTTP.MCP, "")
	if err != nil {
		return moduleAnswer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return moduleAnswer{}, withoutURL(err)
	}
	token, err := g.mint.token(subjectOf(r.person), r.member.Module.ID, r.client, contract.ScopeMCP, req, body)
	if err != nil {
		return moduleAnswer{}, fmt.Errorf("sign the identity: %w", err)
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	h.Set("Mcp-Protocol-Version", r.era)
	if r.era >= eraCurrent {
		h.Set("Mcp-Method", r.method)
		if name, ok := r.params["name"].(string); ok && r.method == "tools/call" {
			h.Set("Mcp-Name", name)
		}
		for k, v := range paramHeaders(r.tool, r.arguments) {
			h.Set(k, v)
		}
	}
	setHubHeaders(req, contract.IdentityHeader, token, r.requestID)

	resp, err := g.proxied.client.Do(req)
	if err != nil {
		return moduleAnswer{}, withoutURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return moduleAnswer{status: resp.StatusCode}, errModuleRefusedIdentity
	}
	a := moduleAnswer{status: resp.StatusCode}
	msg, err := readModuleAnswer(resp)
	switch {
	case err != nil && resp.StatusCode >= 300:
		return a, nil // a refusal without a JSON-RPC body: the status says it
	case err != nil:
		return a, err
	}
	a.result, a.rpcErr = msg.Result, msg.Error
	if a.result == nil && a.rpcErr == nil && resp.StatusCode < 300 {
		return a, errors.New("the module's answer holds neither a result nor an error")
	}
	return a, nil
}

// moduleRequestBody is the JSON-RPC request of r. In the current era its params carry the protocol version, the
// hub's client info and no client capabilities in _meta, as SEP-2575 has a stateless request say what initialize
// said before.
func moduleRequestBody(r moduleRequest) ([]byte, error) {
	params := make(map[string]any, len(r.params)+1)
	for k, v := range r.params {
		params[k] = v
	}
	if r.era >= eraCurrent {
		params["_meta"] = map[string]any{
			mcp.MetaKeyProtocolVersion:    r.era,
			mcp.MetaKeyClientInfo:         bundleClientInfo,
			mcp.MetaKeyClientCapabilities: map[string]any{},
		}
	}
	return json.Marshal(map[string]any{"jsonrpc": "2.0", "id": bundleRPCID, "method": r.method, "params": params})
}

// bundleClientInfo is who the bundle says it is to a module; the identity names the assistant (clt).
var bundleClientInfo = &mcp.Implementation{Name: "family-hub-bundle", Version: "1"}

// readModuleAnswer reads the answer to the bundle's request from resp: the one JSON-RPC message of a JSON body, or
// the message with the request's id in an event stream (notifications and anything else skipped). At most
// maxModuleAnswerBytes are read.
func readModuleAnswer(resp *http.Response) (rpcMessage, error) {
	body := io.LimitReader(resp.Body, maxModuleAnswerBytes+1)
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "text/event-stream" {
		b, err := io.ReadAll(body)
		switch {
		case err != nil:
			return rpcMessage{}, err
		case len(b) > maxModuleAnswerBytes:
			return rpcMessage{}, errAnswerTooLarge
		}
		var msg rpcMessage
		if err := json.Unmarshal(b, &msg); err != nil {
			return rpcMessage{}, fmt.Errorf("the module's answer is not a JSON-RPC message: %w", err)
		}
		return msg, nil
	}
	read := 0
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), maxModuleAnswerBytes+1)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		read += len(line) + 1
		if read > maxModuleAnswerBytes {
			return rpcMessage{}, errAnswerTooLarge
		}
		switch {
		case line == "":
			if msg, ok := answerOf(data.String()); ok {
				return msg, nil
			}
			data.Reset()
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return rpcMessage{}, errAnswerTooLarge
		}
		return rpcMessage{}, err
	}
	if msg, ok := answerOf(data.String()); ok {
		return msg, nil
	}
	return rpcMessage{}, errors.New("the module's event stream ended without the answer")
}

// answerOf reads the data of one event: the answer when it is the response to the bundle's request.
func answerOf(data string) (rpcMessage, bool) {
	if data == "" {
		return rpcMessage{}, false
	}
	var msg rpcMessage
	if err := json.Unmarshal([]byte(data), &msg); err != nil || msg.Method != "" {
		return rpcMessage{}, false
	}
	var id int
	if err := json.Unmarshal(msg.ID, &id); err != nil || id != bundleRPCID {
		return rpcMessage{}, false
	}
	return msg, msg.Result != nil || msg.Error != nil
}

// paramHeaders are the Mcp-Param-<name> headers of a tools/call of tool (SEP-2243): one for every property its input
// schema marks with x-mcp-header, at any depth, whose argument is a string, a boolean or a safe integer; a value that
// is not visible ASCII, or starts or ends with a space or a tab, as =?base64?<value>?=.
func paramHeaders(tool *mcp.Tool, args map[string]json.RawMessage) map[string]string {
	if tool == nil || len(args) == 0 {
		return nil
	}
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return nil
	}
	var schema headerSchema
	if json.Unmarshal(raw, &schema) != nil {
		return nil
	}
	out := map[string]string{}
	var walk func(props map[string]headerSchema, args map[string]json.RawMessage)
	walk = func(props map[string]headerSchema, args map[string]json.RawMessage) {
		for name, p := range props {
			v, ok := args[name]
			if !ok {
				continue
			}
			if p.Header != "" {
				if s, ok := headerValue(v); ok {
					out["Mcp-Param-"+p.Header] = s
				}
			}
			if len(p.Properties) > 0 {
				var sub map[string]json.RawMessage
				if json.Unmarshal(v, &sub) == nil {
					walk(p.Properties, sub)
				}
			}
		}
	}
	walk(schema.Properties, args)
	return out
}

// headerSchema is what paramHeaders reads of a schema.
type headerSchema struct {
	Header     string                  `json:"x-mcp-header"`
	Properties map[string]headerSchema `json:"properties"`
}

// headerValue is the header form of an argument: a string, true or false, or an integer within ±(2^53-1).
func headerValue(raw json.RawMessage) (string, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case bool:
		s = strconv.FormatBool(x)
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1<<53-1 {
			return "", false
		}
		s = strconv.FormatInt(int64(x), 10)
	default:
		return "", false
	}
	if needsBase64(s) {
		return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?=", true
	}
	return s, true
}

func needsBase64(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == ' ' || s[0] == '\t' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t' {
		return true
	}
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return true
		}
	}
	return false
}

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The MCP door passes on a tools/call only for a tool the module's manifest declares: the manifest is what the owner
// switched on and what a grant's consent covers. To judge a body the way any module will read it, the gateway reads
// it strictly, and refuses what it cannot read the same way under every JSON parser: a body that is not JSON, a
// member name of JSON-RPC (jsonrpc, id, method, params; name in params) twice or in another letter case.

// Error codes of JSON-RPC 2.0 for the gateway's own refusals at the MCP door.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcInvalidParams  = -32602 // MCP answers an unknown tool with it
)

// maxEchoedToolBytes caps the tool name that the refusal of an undeclared tool repeats to its caller.
const maxEchoedToolBytes = 64

// rpcMembers are the member names of a JSON-RPC message that the gateway reads exactly.
var rpcMembers = []string{"jsonrpc", "id", "method", "params"}

// rpcRefusal is a JSON-RPC error the gateway answers in place of the module.
type rpcRefusal struct {
	status  int             // the HTTP status
	id      json.RawMessage // the request's id; nil answers null
	code    int
	message string
	reason  string // for the log: never anything the caller typed
}

type rpcErrorAnswer struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorObject  `json:"error"`
}

type rpcErrorObject struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// member is one name and value of a JSON object, in order, duplicates kept.
type member struct {
	name  string
	value json.RawMessage
}

// checkToolCalls reads an MCP request body and refuses it when it is not JSON, when it names a member of JSON-RPC
// twice or in another letter case, or when one of its messages is a tools/call of a tool the manifest does not
// declare. A body of whitespace only, and anything else, is the module's to answer. A refusal of a single request
// with an id is a JSON-RPC error with HTTP 200, as an MCP server answers an unknown tool; any other is HTTP 400 with
// a null id.
func checkToolCalls(body []byte, man contract.Manifest) *rpcRefusal {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var top json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return &rpcRefusal{status: http.StatusBadRequest, code: rpcParseError, message: "Parse error",
			reason: "the body is not JSON"}
	}
	var msgs []json.RawMessage
	switch top[0] {
	case '{':
		msgs = []json.RawMessage{top}
	case '[':
		if err := json.Unmarshal(top, &msgs); err != nil {
			return &rpcRefusal{status: http.StatusBadRequest, code: rpcParseError, message: "Parse error",
				reason: "the body is not JSON"}
		}
	default:
		return &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
			reason: "the body is neither a JSON object nor an array"}
	}
	for _, msg := range msgs {
		r := checkMessage(msg, man)
		if r == nil {
			continue
		}
		if top[0] == '[' || r.id == nil {
			r.status, r.id = http.StatusBadRequest, nil
		}
		return r
	}
	return nil
}

// checkMessage checks one message of a body; one that is not an object is the module's to refuse.
func checkMessage(msg json.RawMessage, man contract.Manifest) *rpcRefusal {
	members, ok := objectMembers(msg)
	if !ok {
		return nil
	}
	if !exactNames(members, rpcMembers) {
		return &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
			reason: "a member of JSON-RPC is there twice or in another letter case"}
	}
	var method string
	if v, ok := find(members, "method"); !ok || json.Unmarshal(v, &method) != nil || method != "tools/call" {
		return nil
	}
	id, _ := find(members, "id")
	refuse := func(name, reason string) *rpcRefusal {
		msg := "Unknown tool"
		if name != "" && len(name) <= maxEchoedToolBytes {
			msg += ": " + name
		}
		return &rpcRefusal{status: http.StatusOK, id: plainID(id), code: rpcInvalidParams, message: msg,
			reason: reason}
	}
	params, _ := find(members, "params")
	pm, ok := objectMembers(params)
	if !ok {
		return refuse("", "a tools/call without a tool name")
	}
	if !exactNames(pm, []string{"name"}) {
		return &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
			reason: "the tool's name is there twice or in another letter case"}
	}
	var name string
	if v, ok := find(pm, "name"); !ok || json.Unmarshal(v, &name) != nil {
		return refuse("", "a tools/call without a tool name")
	}
	if declaredTool(man, name) == "unknown" {
		return refuse(name, "a tools/call of a tool the manifest does not declare")
	}
	return nil
}

// objectMembers returns the members of the JSON object raw in order, duplicates kept; ok is false when raw is not a
// JSON object.
func objectMembers(raw json.RawMessage) ([]member, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var out []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		name, _ := tok.(string) // an object's keys are strings
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		out = append(out, member{name: name, value: v})
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return out, true
}

// exactNames reports whether each of names is there at most once among members, and no other member's name differs
// from one of them in letter case only (Unicode case folding, as Go's encoding/json matches a struct's fields).
func exactNames(members []member, names []string) bool {
	for _, n := range names {
		seen := 0
		for _, m := range members {
			switch {
			case m.name == n:
				seen++
			case strings.EqualFold(m.name, n):
				return false
			}
		}
		if seen > 1 {
			return false
		}
	}
	return true
}

// find returns the value of the member called name.
func find(members []member, name string) (json.RawMessage, bool) {
	for _, m := range members {
		if m.name == name {
			return m.value, true
		}
	}
	return nil, false
}

// plainID is id when it is a JSON string or number, which a refusal may repeat, else nil.
func plainID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 || (id[0] != '"' && id[0] != '-' && (id[0] < '0' || id[0] > '9')) {
		return nil
	}
	return id
}

// refuseCall answers r in place of the module and logs why, without the tool's name.
func (g *Gateway) refuseCall(c *gin.Context, e *logEntry, r *rpcRefusal) {
	id := r.id
	if id == nil {
		id = json.RawMessage("null")
	}
	g.log.Warn("MCP request refused", append(callFields(c, e), zap.String("reason", r.reason),
		zap.Int("status", r.status))...)
	c.AbortWithStatusJSON(r.status, rpcErrorAnswer{JSONRPC: "2.0", ID: id,
		Error: rpcErrorObject{Code: r.code, Message: r.message}})
}

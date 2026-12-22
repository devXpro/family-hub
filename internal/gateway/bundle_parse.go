package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// The bundle door reads a request's body itself, by the module door's strict rules (tools.go), and that reading
// alone decides where the request goes: a tools/call to its module (bundle_call.go), anything else to the MCP SDK
// (bundle.go). A body the door could read one way and the SDK another never gets that far: a body that is not one
// JSON value, that is not an object, or that names a member of JSON-RPC (jsonrpc, id, method, params; name in a
// tools/call's params) twice or in another letter case is refused with the protocol's error, before the SDK and before
// any module.

// bundleMessage is the one JSON-RPC message of a bundle request, as the door read it.
type bundleMessage struct {
	method string          // the method; "" for an empty body
	id     json.RawMessage // the id when it is a JSON string or number, else nil
	// name is a tools/call's params.name, and nameStart and nameEnd the bytes of its JSON value in the body.
	name               string
	nameStart, nameEnd int
}

// logName is the message's method for the log: one that looks like a method name, else "other".
func (m bundleMessage) logName() string {
	switch {
	case m.method == "":
		return ""
	case !rpcMethodPattern.MatchString(m.method):
		return "other"
	}
	return m.method
}

// Refusals of the bundle door's reading.
var (
	refuseUnparsable = &rpcRefusal{status: http.StatusBadRequest, code: rpcParseError, message: "Parse error",
		reason: "the body is not one JSON value"}
	refuseNotAnObject = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest,
		message: "Invalid Request", reason: "the body is not a JSON object"}
	refuseAmbiguous = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
		reason: "a member of JSON-RPC is there twice or in another letter case"}
	refuseNoMethod = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest,
		message: "Invalid Request: the Family Hub connector takes requests and notifications only; it cannot pass " +
			"a response on to a service", reason: "a message without a method (a response)"}
	refuseOddMethod = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
		reason: "the method is not a string"}
	refuseCallID = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest, message: "Invalid Request",
		reason: "a tools/call without a string or number id"}
	refuseAmbiguousName = &rpcRefusal{status: http.StatusBadRequest, code: rpcInvalidRequest,
		message: "Invalid Request", reason: "the tool's name is there twice or in another letter case"}
)

// readBundleBody reads the body of a bundle request (not a batch: the door refused those already). An empty body is
// the SDK's to refuse. A tools/call must have a string or number id and its params an object; one without a tool
// name is an unknown tool, as at the module door.
func readBundleBody(body []byte) (bundleMessage, *rpcRefusal) {
	if len(bytes.TrimSpace(body)) == 0 {
		return bundleMessage{}, nil
	}
	if !json.Valid(body) {
		return bundleMessage{}, refuseUnparsable
	}
	members, ok := spannedMembers(body)
	if !ok {
		return bundleMessage{}, refuseNotAnObject
	}
	plain := make([]member, len(members))
	for i, m := range members {
		plain[i] = m.member
	}
	if !exactNames(plain, rpcMembers) {
		return bundleMessage{}, refuseAmbiguous
	}
	var msg bundleMessage
	raw, ok := find(plain, "method")
	if !ok {
		return bundleMessage{}, refuseNoMethod
	}
	if json.Unmarshal(raw, &msg.method) != nil {
		return bundleMessage{}, refuseOddMethod
	}
	if id, ok := find(plain, "id"); ok {
		msg.id = plainID(id)
	}
	if msg.method != "tools/call" {
		return msg, nil
	}
	if msg.id == nil {
		return msg, refuseCallID
	}
	unknown := &rpcRefusal{status: http.StatusOK, id: msg.id, code: rpcInvalidParams, message: "Unknown tool",
		reason: "a tools/call without a tool name"}
	var params spannedMember
	for _, m := range members {
		if m.name == "params" {
			params = m
		}
	}
	pm, ok := spannedMembers(params.value)
	if !ok {
		return msg, unknown
	}
	names := make([]member, len(pm))
	for i, m := range pm {
		names[i] = m.member
	}
	if !exactNames(names, []string{"name"}) {
		return msg, refuseAmbiguousName
	}
	for _, m := range pm {
		if m.name == "name" && json.Unmarshal(m.value, &msg.name) == nil && m.value[0] == '"' {
			msg.nameStart, msg.nameEnd = params.start+m.start, params.start+m.end
			return msg, nil
		}
	}
	return msg, unknown
}

// spannedMember is a member of a JSON object with where its value is: raw[start:end] of the object raw.
type spannedMember struct {
	member
	start, end int
}

// spannedMembers is objectMembers with the place of each value in raw, which may have white space around the object.
func spannedMembers(raw []byte) ([]spannedMember, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var out []spannedMember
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
		end := int(dec.InputOffset())
		out = append(out, spannedMember{member: member{name: name, value: v}, start: end - len(v), end: end})
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return out, true
}

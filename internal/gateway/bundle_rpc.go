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
//
// An answer is read once, at most its limit, and decoded once: the JSON-RPC response straight from the bytes read
// (a JSON body, or the data line of its event), its result into what the caller asked for (a tool's result into an
// mcp.CallToolResult, which the SDK then writes). A tool call's bytes are counted against the bundle's answer budget
// while they are held (answerBudget).

const (
	eraCurrent = "2026-07-28"
	eraLegacy  = "2025-06-18"
	// maxModuleAnswerBytes caps a module's answer to one tool call of the bundle: a tool result may carry an embedded
	// file (a 2 MB attachment is about 2.7 MB of JSON).
	maxModuleAnswerBytes = 4 << 20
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

	limit int                 // the most bytes of the answer read; 0 is maxModuleAnswerBytes
	into  *mcp.CallToolResult // where a tools/call's result is decoded; nil keeps it as moduleAnswer.result
	lease *answerLease        // counts the bytes read against the budget; nil counts nothing
}

// moduleAnswer is the outcome of a request a module answered.
type moduleAnswer struct {
	status    int
	hasResult bool            // the response holds a result (in result, or in the request's into)
	result    json.RawMessage // the JSON-RPC result, unless the request had into
	rpcErr    *jsonrpc.Error  // the JSON-RPC error, or nil
}

// errModuleRefusedIdentity is a module's 401 to the hub's own identity.
var errModuleRefusedIdentity = errors.New("the module refused the hub's identity")

// errAnswerTooLarge is an answer past its limit (moduleRequest.limit).
var errAnswerTooLarge = errors.New("the module's answer is larger than the bundle passes on")

// errMCPPathInHubTree is a manifest whose MCP path is in the hub's own tree (/hub), which the module door refuses too.
var errMCPPathInHubTree = errors.New("the module's MCP path is in the hub's tree")

// moduleRPC sends r to its module and reads the answer to it: JSON, or an event stream in which it skips everything
// but the message with the request's id. An error is a failure to get an answer at all: the module is unreachable,
// timed out, refused the identity, or answered something that is no answer, more than r's limit, or more than the
// budget has room for (errBundleBusy).
func (g *Gateway) moduleRPC(ctx context.Context, r moduleRequest) (moduleAnswer, error) {
	body, err := moduleRequestBody(r)
	if err != nil {
		return moduleAnswer{}, err
	}
	if inHubTree(r.member.Manifest.HTTP.MCP) {
		return moduleAnswer{}, errMCPPathInHubTree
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
	env := envelope{Result: resultInto{dst: &a.result}, lease: r.lease}
	if r.into != nil {
		env.Result.dst = r.into
	}
	limit := r.limit
	if limit <= 0 {
		limit = maxModuleAnswerBytes
	}
	var in io.Reader = resp.Body
	switch {
	case r.lease == nil:
	case resp.ContentLength > int64(limit):
		return a, errAnswerTooLarge
	case resp.ContentLength >= 0: // the whole answer is counted before a byte of it is held
		if !r.lease.take(int(resp.ContentLength)) {
			return a, errBundleBusy
		}
	default:
		in = leaseReader{r: in, lease: r.lease}
	}
	err = readModuleAnswer(resp.Header.Get("Content-Type"), resp.ContentLength, in, limit, env.take)
	switch {
	case errors.Is(err, errBundleBusy) || errors.Is(err, errAnswerTooLarge):
		return a, err
	case err != nil && resp.StatusCode >= 300:
		return a, nil // a refusal without a JSON-RPC body: the status says it
	case err != nil:
		return a, err
	}
	a.hasResult, a.rpcErr = env.Result.present, env.Error
	if r.into != nil {
		a.result = nil
	}
	if !a.hasResult && a.rpcErr == nil && resp.StatusCode < 300 {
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

// envelope is the JSON-RPC response to the bundle's request, its result decoded where Result says.
type envelope struct {
	Result resultInto     `json:"result"`
	Error  *jsonrpc.Error `json:"error"`

	lease *answerLease // counts what the answer grows by when the SDK writes it again (escapeGrowth); nil: nothing
}

// resultInto decodes a result into dst, noting that there was one.
type resultInto struct {
	dst     any
	present bool
}

func (r *resultInto) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	r.present = true
	return json.Unmarshal(b, r.dst)
}

// take decodes data into e when data is the response to the bundle's request (id bundleRPCID, no method), reporting
// whether it was; anything else (a notification, a request of the module, another id, no JSON) is not, and leaves e
// as it was.
func (e *envelope) take(data []byte) (bool, error) {
	var head struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(data, &head) != nil || head.Method != "" {
		return false, nil
	}
	var id int
	if json.Unmarshal(head.ID, &id) != nil || id != bundleRPCID {
		return false, nil
	}
	if n := escapeGrowth(data); e.lease != nil && n > 0 && !e.lease.take(n) {
		return false, errBundleBusy
	}
	if err := json.Unmarshal(data, e); err != nil {
		return false, fmt.Errorf("the module's answer is not a JSON-RPC response: %w", err)
	}
	return true, nil
}

// escapeGrowth is how many bytes a module's JSON answer data grows by when the MCP SDK encodes its result again: the
// SDK writes "<", ">" and "&" (one byte each) and U+2028 and U+2029 (three bytes each) as six-byte escapes, so an
// answer of them is up to six times its size on the way out. The budget counts that too.
func escapeGrowth(data []byte) int {
	return 5*(bytes.Count(data, []byte("<"))+bytes.Count(data, []byte(">"))+bytes.Count(data, []byte("&"))) +
		3*(bytes.Count(data, []byte("\u2028"))+bytes.Count(data, []byte("\u2029")))
}

// readAtMost reads all of r into one buffer, at most limit bytes (more is errAnswerTooLarge). With length, the size
// the answer says it has, the buffer is that size from the start; without, it starts at 64 KiB and doubles, never past
// limit+1, so no answer costs more than its own size twice while it is read.
func readAtMost(r io.Reader, limit int, length int64) ([]byte, error) {
	size := 64 << 10
	if length >= 0 {
		size = int(min(length, int64(limit))) + 1 // +1: the end is seen without growing
	}
	buf := make([]byte, 0, min(size, limit+1))
	for {
		if len(buf) == cap(buf) {
			if len(buf) > limit {
				return nil, errAnswerTooLarge
			}
			grown := make([]byte, len(buf), min(2*cap(buf), limit+1))
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		switch {
		case len(buf) > limit:
			return nil, errAnswerTooLarge
		case errors.Is(err, io.EOF):
			return buf, nil
		case err != nil:
			return nil, err
		}
	}
}

// readModuleAnswer reads the answer to the bundle's request from body, a module's answer of contentType and length
// (-1: unknown), and hands its JSON-RPC message to take: the one message of a JSON body, which must be the response;
// or, in an event stream, the data of each event until take says it was the response (notifications and anything else
// skipped). The data of an event in one line is handed over where it was read, without a copy. At most limit bytes
// are read; more is errAnswerTooLarge.
func readModuleAnswer(contentType string, length int64, body io.Reader, limit int,
	take func([]byte) (bool, error)) error {
	mt, _, _ := mime.ParseMediaType(contentType)
	if mt != "text/event-stream" {
		b, err := readAtMost(body, limit, length)
		if err != nil {
			return err
		}
		ok, err := take(b)
		switch {
		case err != nil:
			return err
		case !ok:
			return errors.New("the module's answer is not the response to the bundle's request")
		}
		return nil
	}
	read := 0
	sc := bufio.NewScanner(io.LimitReader(body, int64(limit)+1))
	sc.Buffer(make([]byte, 0, 64<<10), limit+1)
	var data []byte // the data of an event in more than one line, joined
	lines := 0      // the data lines of the event so far
	for sc.Scan() {
		line := sc.Bytes()
		read += len(line) + 1
		if read > limit {
			return errAnswerTooLarge
		}
		switch {
		case len(line) == 0:
			if lines > 1 {
				if ok, err := take(data); ok || err != nil {
					return err
				}
			}
			data, lines = data[:0], 0
		case bytes.HasPrefix(line, []byte("data:")):
			d := bytes.TrimPrefix(bytes.TrimPrefix(line, []byte("data:")), []byte(" "))
			lines++
			if lines == 1 {
				if ok, err := take(d); ok || err != nil {
					return err // an event of one data line, decoded in place
				}
				data = append(data[:0], d...) // more lines may follow
				continue
			}
			data = append(append(data, '\n'), d...)
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return errAnswerTooLarge
		}
		return err
	}
	if lines > 1 {
		if ok, err := take(data); ok || err != nil {
			return err
		}
	}
	return errors.New("the module's event stream ended without the answer")
}

// paramHeaders are the Mcp-Param-<name> headers of a tools/call of tool (SEP-2243): one for every property its input
// schema marks with x-mcp-header, at any depth, whose argument is a string, a boolean or a safe integer; a value that
// is not visible ASCII, starts or ends with a space or a tab, or looks like that wrapper, as =?base64?<value>?=.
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
	// SEP-2243: a plain value that looks like the wrapper is wrapped too, or the module would decode it.
	return strings.HasPrefix(s, "=?base64?") && strings.HasSuffix(s, "?=")
}

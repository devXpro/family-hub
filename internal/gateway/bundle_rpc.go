package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle asks a module for its definitions (bundle_defs.go) as an MCP client would, one stateless POST per
// request, through the gateway's own transport and with a fresh identity (sub the person, clt the assistant of the
// bundle's token, scp mcp) for each: every module is stateless, so no session and no initialize come first. It speaks
// protocol 2026-07-28 (the Mcp-Method header and the _meta of SEP-2575), or 2025-06-18 to a module that does not
// answer server/discover. An answer is read once, at most its limit, and decoded once. Tool calls do not come this
// way: the door sends them on as a module door does (bundle_call.go).

const (
	eraCurrent = "2026-07-28"
	eraLegacy  = "2025-06-18"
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
	params    map[string]any // without _meta, which the era decides
	limit     int            // the most bytes of the answer read
}

// moduleAnswer is the outcome of a request a module answered.
type moduleAnswer struct {
	status    int
	hasResult bool            // the response holds a result
	result    json.RawMessage // the JSON-RPC result
	rpcErr    *jsonrpc.Error  // the JSON-RPC error, or nil
}

// errUnreadable is a module's answer the bundle cannot decode. Its error never carries the decoder's own, which may
// quote the answer: no byte of what a module sends reaches the hub's log (unreadable).
var errUnreadable = errors.New("the module's answer cannot be read")

// unreadable is errUnreadable for what of an answer could not be decoded, with the class of the decoder's error err
// (its Go type), never its text.
func unreadable(what string, err error) error {
	return fmt.Errorf("%s: %w (%T)", what, errUnreadable, err)
}

// errModuleRefusedIdentity is a module's 401 to the hub's own identity.
var errModuleRefusedIdentity = errors.New("the module refused the hub's identity")

// errAnswerTooLarge is an answer past its limit (moduleRequest.limit).
var errAnswerTooLarge = errors.New("the module's answer is larger than the bundle passes on")

// errMCPPathInHubTree is a manifest whose MCP path is in the hub's own tree (/hub), which the module door refuses too.
var errMCPPathInHubTree = errors.New("the module's MCP path is in the hub's tree")

// moduleRPC sends r to its module and reads the answer to it: JSON, or an event stream in which it skips everything
// but the message with the request's id. An error is a failure to get an answer at all: the module is unreachable,
// timed out, refused the identity, or answered something that is no answer or more than r's limit.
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
	env := envelope{Result: resultInto{dst: &a.result}}
	err = readModuleAnswer(resp.Header.Get("Content-Type"), resp.ContentLength, resp.Body, r.limit, env.take)
	switch {
	case errors.Is(err, errAnswerTooLarge):
		return a, err
	case err != nil && resp.StatusCode >= 300:
		return a, nil // a refusal without a JSON-RPC body: the status says it
	case err != nil:
		return a, err
	}
	a.hasResult, a.rpcErr = env.Result.present, env.Error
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
	if err := json.Unmarshal(data, e); err != nil {
		return false, unreadable("the JSON-RPC response", err)
	}
	return true, nil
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

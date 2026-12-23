package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The fuzz targets of the bundle's relay (bundle_relay.go) and of its JSON scanner (bundle_scan.go), each checked
// against encoding/json and, for what the client gets, against the MCP Go SDK's own message decoder, which fails the
// whole client connection on a message it cannot decode; the rewrite of names (bundle_rewrite.go) has its own,
// FuzzBundleRewrite, in bundle_rewrite_test.go. Run them one at a time, bounded:
//
//	go test -run '^$' -fuzz '^FuzzJSONScan$' -fuzztime 2m -parallel 4 ./internal/gateway/
//	go test -run '^$' -fuzz '^FuzzBundleRelay$' -fuzztime 2m -parallel 4 ./internal/gateway/
//	go test -run '^$' -fuzz '^FuzzBundleRewrite$' -fuzztime 2m -parallel 4 ./internal/gateway/

// depthOf is the deepest nesting of objects and arrays in a JSON text, counted as the MCP Go SDK counts it.
func depthOf(text []byte) int {
	depth, deepest, inString, esc := 0, 0, false, false
	for _, b := range text {
		switch {
		case inString && esc:
			esc = false
		case inString && b == '\\':
			esc = true
		case inString && b == '"':
			inString = false
		case inString:
		case b == '"':
			inString = true
		case b == '{' || b == '[':
			depth++
			deepest = max(deepest, depth)
		case b == '}' || b == ']':
			depth--
		}
	}
	return deepest
}

// strictJSON reports whether text is one JSON text by RFC 8259 that every client takes: valid UTF-8, and nested no
// deeper than maxJSONDepth.
func strictJSON(text []byte) bool {
	return utf8.Valid(text) && json.Valid(text) && depthOf(text) <= maxJSONDepth
}

// FuzzJSONScan: the scan takes a text exactly when encoding/json does and the text is strict JSON (strictJSON), and
// whatever byte it stops at, complete closes what it took into strict JSON that keeps every byte taken.
func FuzzJSONScan(f *testing.F) {
	for _, s := range []string{
		`{}`, `[]`, `{"a":1}`, ` { "a" : [ 1 , -2.5e+3 , 0 , 0.1 , 1E9 ] , "b" : { } } `, `"x\u00e9\n\"\\\/"`,
		`[true,false,null]`, `{"":""}`, `-0`, `12`, "\"\xe2\x82\xac\"", "\"\xff\"", "\"\xed\xa0\x80\"", "\"\xf4\x90\x80\x80\"",
		"\"\xc0\xaf\"", "\"\xe0\xa0\x80\xf0\x90\x80\x80\"",
		`"\ud83d\ude00"`, `{"a":"b`, `[1e`, `[-`, `{"a"`, `{"a":`, `{"a":1,`, `[tr`,
		strings.Repeat("[", maxJSONDepth) + strings.Repeat("]", maxJSONDepth),
		strings.Repeat("[", maxJSONDepth+1) + strings.Repeat("]", maxJSONDepth+1),
		`123456789012345678901234567890e-99999`, `{"id":1,"id":2}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, text []byte) {
		var s jsonScan
		n := 0
		var err error
		for ; n < len(text); n++ {
			if err = s.feed(text[n]); err != nil {
				break
			}
		}
		taken := err == nil && (s.rootDone || (s.scalar == scNumber && numberDone(s.num) && s.depth() == 0))
		if want := strictJSON(text); taken != want {
			t.Fatalf("the scan takes %q: %v, strict JSON: %v", text, taken, want)
		}
		closed := slices.Concat(text[:n], s.complete())
		if !strictJSON(closed) || !s.rootDone {
			t.Fatalf("%q, taken up to %d, closes as %q: no strict JSON", text, n, closed)
		}
	})
}

// The relay's fuzz inputs: mode's bits say how the module answers and what the client asked.
const (
	fuzzSSE         = 1 << iota // the module answers an event stream, else a JSON body
	fuzzFailure                 // the module answers 400
	fuzzLogging                 // the client asked for log messages
	fuzzNumberToken             // the client's progressToken is 7, else "tok"
	fuzzNoToken                 // the client sent no progressToken
	fuzzNumberID                // the client's id is 42, else "c-1"
	fuzzRenamed                 // the bundle renamed some of the module's tools (fuzzRenames)
	fuzzTakesEvents             // the module answers after the hub opened its own event stream to the client
)

// fuzzSSEOut reports whether the client gets an event stream in mode: the hub opened its own, or the module sent one.
func fuzzSSEOut(mode byte) bool {
	return mode&fuzzTakesEvents != 0 || (mode&fuzzSSE != 0 && mode&fuzzFailure == 0)
}

// fuzzTextOnly reports whether the relay's fuzz input has the tool's output schema not plain, so its result's
// structuredContent passes as it came: the top bit of the input's read sizes' seed.
func fuzzTextOnly(chunks byte) bool { return chunks&0x80 != 0 }

// fuzzOurs is the id the module got for the call in the relay's fuzz inputs.
const fuzzOurs = "f00dfeedf00dfeedf00dfeedf00dfeed"

func fuzzClient(mode byte) (id, token json.RawMessage) {
	id = json.RawMessage(`"c-1"`)
	if mode&fuzzNumberID != 0 {
		id = json.RawMessage(`42`)
	}
	switch {
	case mode&fuzzNoToken != 0:
	case mode&fuzzNumberToken != 0:
		token = json.RawMessage(`7`)
	default:
		token = json.RawMessage(`"tok"`)
	}
	return id, token
}

// chunkReader hands out data in reads of sizes drawn from seed (all at once for 0), so the fuzzer moves the read
// boundaries through escapes, multi-byte characters and line ends.
type chunkReader struct {
	data []byte
	seed uint32
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}
	n := len(c.data)
	if c.seed != 0 {
		c.seed = c.seed*1664525 + 1013904223
		n = 1 + int(c.seed>>24)%61
	}
	n = copy(p, c.data[:min(n, len(c.data))])
	c.data = c.data[n:]
	return n, nil
}

// relayOnce runs the relay of one bundle call over body, as the module answers it in mode, and returns what the
// client got and the call's log entry.
func relayOnce(t *testing.T, mode, chunks byte, body []byte) (*httptest.ResponseRecorder, *logEntry) {
	t.Helper()
	id, token := fuzzClient(mode)
	e, status := &logEntry{}, 0
	w := httptest.NewRecorder()
	r := &bundleRelay{idle: time.Minute, ping: time.Hour, e: e, status: &status, name: "Photos", ours: fuzzOurs,
		clientID: id, progress: token, logging: mode&fuzzLogging != 0, textOnly: fuzzTextOnly(chunks), w: w,
		rc: http.NewResponseController(w)}
	if mode&fuzzRenamed != 0 {
		r.renames = fuzzRenames
	}
	code, ct := http.StatusOK, "application/json"
	if mode&fuzzSSE != 0 {
		ct = "text/event-stream"
	}
	if mode&fuzzFailure != 0 {
		code = http.StatusBadRequest
	}
	resp := &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {ct}},
		Body: io.NopCloser(&chunkReader{data: body, seed: uint32(chunks)})}
	if mode&fuzzTakesEvents != 0 {
		r.openStream() // the module has not answered within streamAfter: the hub's own event stream is open
	}
	if err := r.relay(context.Background(), w, resp); err != nil {
		t.Fatalf("relay: %v", err)
	}
	return w, e
}

// clientMessages splits what the client got into its messages, checking the hub's framing: one JSON body, or an
// event stream of "data: <one line>" events and the hub's pings, nothing else.
func clientMessages(t *testing.T, w *httptest.ResponseRecorder) (msgs [][]byte, sse bool) {
	t.Helper()
	out := w.Body.Bytes()
	switch ct := w.Header().Get("Content-Type"); ct {
	case "application/json":
		return [][]byte{out}, false
	case "text/event-stream":
	default:
		t.Fatalf("content type %q", ct)
	}
	for len(out) > 0 {
		if rest, ok := bytes.CutPrefix(out, []byte(pingFrame)); ok {
			out = rest
			continue
		}
		rest, ok := bytes.CutPrefix(out, []byte("data: "))
		end := bytes.Index(rest, []byte("\n\n"))
		if !ok || end < 0 {
			t.Fatalf("not the hub's framing: %q", out)
		}
		if bytes.ContainsAny(rest[:end], "\r\n") {
			t.Fatalf("an event with a line break: %q", rest[:end])
		}
		msgs = append(msgs, rest[:end])
		out = rest[end+2:]
	}
	return msgs, true
}

// refEvents is the data of each event of an event stream (the WHATWG rules), and of an event the stream ends in
// without its blank line, as the relay (and the MCP Go SDK's client) take that one too.
func refEvents(stream []byte) [][]byte {
	var events [][]byte
	var data []byte
	has := false
	line := func(l []byte) {
		switch {
		case len(l) == 0:
			if has {
				events = append(events, data)
			}
			data, has = nil, false
			return
		case l[0] == ':':
			return
		}
		field, value := l, []byte(nil)
		if i := bytes.IndexByte(l, ':'); i >= 0 {
			field, value = l[:i], l[i+1:]
			value = bytes.TrimPrefix(value, []byte(" "))
		}
		if string(field) == "data" {
			if has {
				data = append(data, '\n')
			}
			data, has = append(data, value...), true
		}
	}
	start := 0
	for i := 0; i < len(stream); i++ {
		if b := stream[i]; b == '\r' || b == '\n' {
			line(stream[start:i])
			if b == '\r' && i+1 < len(stream) && stream[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(stream) {
		line(stream[start:])
	}
	if has {
		events = append(events, data)
	}
	return events
}

// oneLine is text with its line breaks as spaces, as the relay writes a message on an event's one data line.
func oneLine(text []byte, sse bool) []byte {
	if !sse {
		return text
	}
	return bytes.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, text)
}

// refOutcome is what the reference reading of a module's answer expects the client to get.
type refOutcome struct {
	known bool     // every message up to the outcome was read by the reference: the expectation is exact
	msgs  [][]byte // the messages the client gets, in order, the call's response last
}

// memberIndex is the place of the first member called name, or -1.
func memberIndex(members []member, name string) int {
	for i, m := range members {
		if m.name == name {
			return i
		}
	}
	return -1
}

// refRelay reads a module's answer with encoding/json, independently of the relay, and says what the client must
// get: the notifications that pass, and the call's response under the client's id, or the hub's tool error. Messages
// it cannot read strictly, or that are long enough for the relay's holding rules, make the outcome unknown.
func refRelay(mode byte, body []byte) refOutcome {
	events, sse := mode&fuzzSSE != 0 && mode&fuzzFailure == 0, fuzzSSEOut(mode)
	id, token := fuzzClient(mode)
	var data [][]byte
	switch {
	case events:
		data = refEvents(body)
	case mode&fuzzFailure != 0:
		data = [][]byte{body[:min(len(body), relayMessageBytes)]}
	default:
		data = [][]byte{body}
	}
	toolError := toolErrorMessage(id, notProperly)
	var o refOutcome
	for _, d := range data {
		if len(bytes.Trim(d, " \t\r\n")) == 0 {
			continue
		}
		if len(d) > relayMessageBytes-1024 {
			return o
		}
		members, isObject := objectMembers(d)
		switch strict := strictJSON(d); {
		case strict && !isObject: // a value that is no object: dropped
			continue
		case !strict && !bytes.ContainsAny(d, `"`): // no string, so no member: nothing the relay could take
			continue
		case !strict:
			return o
		}
		iID, iMethod := memberIndex(members, "id"), memberIndex(members, "method")
		iPay := -1
		for i, m := range members {
			if m.name == "result" || m.name == "error" {
				iPay = i
				break
			}
		}
		if iMethod >= 0 && (iID < 0 || iPay < 0 || iMethod < max(iID, iPay)) {
			if iID < 0 && events {
				if n := refNotification(members, token, mode&fuzzLogging != 0); n != nil {
					o.msgs = append(o.msgs, oneLine(n, sse))
				}
			}
			continue
		}
		if iID < 0 || iPay < 0 {
			continue
		}
		var got string
		pay := members[iPay]
		ours := members[iID].value[0] == '"' && json.Unmarshal(members[iID].value, &got) == nil && got == fuzzOurs
		if !ours || (mode&fuzzFailure != 0 && pay.name != "error") || (pay.name == "error" && !jsonRPCError(pay.value)) ||
			(pay.name == "result" && pay.value[0] != '{') {
			continue
		}
		res := append([]byte(`{"jsonrpc":"2.0","id":`), id...)
		res = append(append(res, `,"`+pay.name+`":`...), oneLine(pay.value, sse)...)
		o.msgs, o.known = append(o.msgs, append(res, '}')), true
		return o
	}
	o.msgs, o.known = append(o.msgs, toolError), true
	return o
}

// refNotification is the notification of members as the client gets it, or nil when it does not pass.
func refNotification(members []member, token json.RawMessage, logging bool) []byte {
	var method string
	if !exactNames(members, rpcMembers) || json.Unmarshal(members[memberIndex(members, "method")].value, &method) != nil {
		return nil
	}
	i := memberIndex(members, "params")
	if i < 0 {
		return nil
	}
	pm, ok := objectMembers(members[i].value)
	switch {
	case !ok:
		return nil
	case method == "notifications/progress":
		j := memberIndex(pm, "progressToken")
		if j < 0 || !exactNames(pm, []string{"progressToken"}) || !sameToken(pm[j].value, token) {
			return nil
		}
	case method != "notifications/message" || !logging:
		return nil
	}
	return append(append([]byte(`{"jsonrpc":"2.0","method":`+strconv.Quote(method)+`,"params":`),
		members[i].value...), '}')
}

// jsonRPCError reports whether raw is a JSON-RPC error object every client decodes: an object with an integer code
// (in 64 bits), a string message and any data, none of them twice or in another letter case.
func jsonRPCError(raw json.RawMessage) bool {
	members, ok := objectMembers(raw)
	if !ok || !exactNames(members, []string{"code", "message", "data"}) {
		return false
	}
	c, m := memberIndex(members, "code"), memberIndex(members, "message")
	if c < 0 || m < 0 || members[m].value[0] != '"' {
		return false
	}
	code := string(members[c].value)
	_, err := strconv.ParseInt(code, 10, 64)
	return err == nil && !strings.HasPrefix(code, "+")
}

// checkRelayed checks what the client got from a module's answer, body in mode: the hub's framing; each message
// strict JSON that the MCP Go SDK decodes; notifications only of the kinds that pass; one response, the last
// message, in the hub's envelope under the client's id, holding the module's own result or error (a run of the
// module's bytes, or such a run closed by complete when the module broke it off; with renamed tools, the reference
// below tells) or the hub's tool error; and, when the reference reading knows the outcome, exactly what it expects,
// the payload's names rewritten as refRewrite rewrites them, as many as the log line counts.
func checkRelayed(t *testing.T, mode, chunks byte, body []byte, w *httptest.ResponseRecorder, e *logEntry) {
	t.Helper()
	msgs, sse := clientMessages(t, w)
	if want := fuzzSSEOut(mode); sse != want {
		t.Fatalf("an event stream to the client: %v, want %v", sse, want)
	}
	renamed := mode&fuzzRenamed != 0
	if len(msgs) == 0 {
		t.Fatalf("no response")
	}
	id, token := fuzzClient(mode)
	for i, msg := range msgs {
		if !strictJSON(msg) {
			t.Fatalf("message %d is no strict JSON: %q", i, msg)
		}
		if _, err := jsonrpc.DecodeMessage(msg); err != nil {
			t.Fatalf("the MCP Go SDK cannot decode message %d, %q: %v", i, msg, err)
		}
		members, _ := objectMembers(msg)
		if i < len(msgs)-1 {
			var method string
			if len(members) != 3 || members[0].name != "jsonrpc" || members[1].name != "method" ||
				members[2].name != "params" || json.Unmarshal(members[1].value, &method) != nil {
				t.Fatalf("a message before the response that is no notification of the hub's: %q", msg)
			}
			switch pm, _ := objectMembers(members[2].value); method {
			case "notifications/progress":
				j := memberIndex(pm, "progressToken")
				if j < 0 || !sameToken(pm[j].value, token) {
					t.Fatalf("progress of another token: %q", msg)
				}
			case "notifications/message":
				if mode&fuzzLogging == 0 {
					t.Fatalf("a log message the client did not ask for: %q", msg)
				}
			default:
				t.Fatalf("a notification that does not pass: %q", msg)
			}
			continue
		}
		if len(members) != 3 || string(members[0].value) != `"2.0"` || members[1].name != "id" ||
			string(members[1].value) != string(id) || (members[2].name != "result" && members[2].name != "error") {
			t.Fatalf("the response is not in the hub's envelope under the client's id %s: %q", id, msg)
		}
		toolError := string(msg) == string(toolErrorMessage(id, notProperly))
		switch {
		case toolError && e.answerEnd != answerNotAResponse:
			t.Fatalf("a tool error logged as %q", e.answerEnd)
		case toolError:
		case mode&fuzzFailure != 0 && members[2].name != "error":
			t.Fatalf("a result relayed from a module's failure status: %q", msg)
		case members[2].name == "result" && members[2].value[0] != '{':
			t.Fatalf("a result that is no object: %q", msg)
		case renamed: // the payload is the module's bytes but for the names: the reference below tells
		default:
			payload := members[2].value
			stream := body
			if mode&fuzzSSE != 0 && mode&fuzzFailure == 0 {
				stream = bytes.Join(refEvents(body), []byte("\n"))
			}
			stream = oneLine(stream, sse)
			taken := len(payload)
			for taken > 0 && !bytes.Contains(stream, payload[:taken]) {
				taken--
			}
			switch cut := e.answerEnd == answerCutShort; {
			case !cut && taken < len(payload):
				t.Fatalf("a response whose payload is not the module's bytes: %q", msg)
			case cut && len(payload)-taken > 4*maxJSONDepth+16:
				t.Fatalf("a response cut short with more than its closing added: %q", msg)
			}
		}
	}
	ref := refRelay(mode, body)
	if !ref.known {
		return
	}
	if len(ref.msgs) != len(msgs) {
		t.Fatalf("the client got %d messages, the reference %d:\n%q\n%q", len(msgs), len(ref.msgs), msgs, ref.msgs)
	}
	for i := range msgs {
		if renamed && i == len(msgs)-1 && !bytes.Equal(ref.msgs[i], toolErrorMessage(id, notProperly)) {
			// the call's response: the hub's envelope as it is, its payload as the reference rewrite leaves the
			// module's, with as many mentions replaced
			got, _ := objectMembers(msgs[i])
			want, _ := objectMembers(ref.msgs[i])
			if len(got) != 3 || len(want) != 3 || got[2].name != want[2].name ||
				!bytes.Equal(msgs[i][:len(msgs[i])-len(got[2].value)-1], ref.msgs[i][:len(ref.msgs[i])-len(want[2].value)-1]) {
				t.Fatalf("the response:\n got %q\nwant %q", msgs[i], ref.msgs[i])
			}
			kind := resultPayload
			switch {
			case want[2].name == "error":
				kind = errorPayload
			case fuzzTextOnly(chunks):
				kind = textOnlyResult
			}
			toks, n := refRewrite(t, want[2].value, fuzzRenames, kind)
			if !reflect.DeepEqual(toks, tokensOf(t, got[2].value)) || n != e.renamed {
				t.Fatalf("the response's payload, %d renamed (want %d):\n got %q\nwant %q rewritten", e.renamed, n,
					msgs[i], ref.msgs[i])
			}
			continue
		}
		if !bytes.Equal(msgs[i], ref.msgs[i]) {
			t.Fatalf("message %d:\n got %q\nwant %q", i, msgs[i], ref.msgs[i])
		}
		got, err1 := decodeNumbers(msgs[i])
		want, err2 := decodeNumbers(ref.msgs[i])
		if err1 != nil || err2 != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("message %d does not decode to the module's: %v, %v", i, err1, err2)
		}
	}
	if e.answerEnd == answerCutShort {
		t.Fatalf("a whole response logged as cut short")
	}
}

// decodeNumbers decodes text with encoding/json, its numbers kept as they are written (a number past float64 is
// still JSON).
func decodeNumbers(text []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v)
}

// relaySeeds are module answers of the shapes real SDKs write, with the hub's id (fuzzOurs) where a response is
// the call's, and the shapes the relay must refuse.
func relaySeeds() []struct {
	mode byte
	body string
} {
	ours := strconv.Quote(fuzzOurs)
	result := `{"content":[{"type":"text","text":"caf\u00e9 \"q\" \\ é ☃ 😀"}],"structuredContent":{"n":[-1.5e+10,0,true,null]},"isError":false}`
	goSDK := `{"jsonrpc":"2.0","id":` + ours + `,"result":` + result + `}`
	tsSDK := `{"result":` + result + `,"jsonrpc":"2.0","id":` + ours + `}`
	progress := `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":"tok","progress":1,"total":2}}`
	logMsg := `{"jsonrpc":"2.0","method":"notifications/message","params":{"level":"info","data":"x"}}`
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	big := strings.Repeat("a", relayMessageBytes+10)
	named := `{"content":[{"type":"text","text":"call a_b, then x_ ` + u("0061") + `_b list_items."},{"type":"image",` +
		`"data":"a_b","mimeType":"x_"}],"structuredContent":{"next":"a_b","_meta":"x_"},"_meta":{"a":"a_b"}}`
	return []struct {
		mode byte
		body string
	}{
		{0, goSDK + "\n"},
		{0, tsSDK},
		{fuzzSSE, "event: message\nid: 1_0\ndata: " + goSDK + "\n\n"},
		{fuzzSSE, "event: message\r\ndata: " + goSDK + "\r\n\r\n"}, // a Python (sse-starlette) stream
		{fuzzSSE, "event: message\nid: 7\ndata: " + tsSDK + "\n\n"},
		{fuzzSSE, ": keep-alive\n\nretry: 1000\ndata: " + progress + "\n\ndata: " + logMsg + "\n\ndata: " + goSDK + "\n\n"},
		{fuzzSSE | fuzzLogging, "data: " + logMsg + "\n\ndata: " + progress + "\n\ndata: " + goSDK + "\n"},
		{fuzzSSE | fuzzNumberToken, "data: " + strings.Replace(progress, `"tok"`, "7", 1) + "\n\ndata: " + goSDK + "\n\n"},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\ndata:  \"id\":" + ours + ",\ndata: \"result\":{\"content\":[]}}\n\n"},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":\"srv-1\",\"method\":\"ping\"}\n\ndata: " + goSDK + "\n\n"},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[]}}\n\ndata: " + goSDK + "\n\n"},
		{fuzzSSE, "data: not json\n\ndata:\n\ndata\n\n\n\ndata: " + goSDK},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\"result\":{\"content\":[{\"text\":\"cut"},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"id":"other","result":{"content":[]}}`},
		{0, `{"jsonrpc":"2.0","id":"other","id":` + ours + `,"result":{"content":[]}}`},
		{0, `{"jsonrpc":"2.0","result":{"content":[]},"id":"other","id":` + ours + `}`},
		{0, `{"jsonrpc":"2.0","ID":"x","\u0069d":` + ours + `,"result":{},"result":{"second":1}}`},
		{0, `{"jsonrpc":"2.0","method":"x","id":` + ours + `,"result":{}}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":{},"method":"x"}`},
		{fuzzFailure, `{"jsonrpc":"2.0","id":` + ours + `,"error":{"code":-32602,"message":"bad","data":{"k":[1]}}}`},
		{fuzzFailure, `{"jsonrpc":"2.0","id":` + ours + `,"result":{"content":[]}}`},
		{fuzzFailure, "404 page not found"},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":5}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":[{"content":[]}]}`},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\"result\":\"text\"}\n\ndata: " + goSDK + "\n\n"},
		{0, `{"result":null,"jsonrpc":"2.0","id":` + ours + `}`},
		{0, `{"result":["` + big + `"],"jsonrpc":"2.0","id":` + ours + `}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":{"t":"` + "\xff\xfe" + `"}}`},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\"result\":{\"t\":\"\xe2\x82\"}}\n\n"},
		{0, `{"result":{"t":"` + "\xed\xa0\x80" + `"},"jsonrpc":"2.0","id":` + ours + `}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"error":5}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"error":{"code":"x","message":"m"}}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"error":{"code":1.5,"message":"m"}}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"error":{"code":-0,"message":"é\ud800","data":null}}`},
		{0, `{"error":{"code":1,"message":"m","Code":2},"jsonrpc":"2.0","id":` + ours + `}`},
		{fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\"error\":{\"code\":-32603,\"message\":\"m\"}}\n\n"},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":{"x":` + deep(maxJSONDepth-2) + `}}`},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":{"x":` + deep(maxJSONDepth) + `}}`},
		{0, `{"result":{"x":` + deep(maxJSONDepth) + `},"jsonrpc":"2.0","id":` + ours + `}`},
		{fuzzSSE, "data: " + strings.Replace(progress, `"progress":1`, `"x":`+deep(maxJSONDepth-2), 1) + "\n\ndata: " + goSDK + "\n\n"},
		{fuzzSSE, "data: " + strings.Replace(progress, `"progress":1`, `"x":`+deep(maxJSONDepth), 1) + "\n\ndata: " + goSDK + "\n\n"},
		{0, `{"jsonrpc":"2.0","id":` + ours + `,"result":{"n":123456789012345678901234567890e99999,"s":"\ud800"}}`},
		{0, `{"result":{"t":"` + big + `"},"jsonrpc":"2.0","id":"other"}`},
		{fuzzSSE, "\xef\xbb\xbfdata: " + goSDK + "\n\n"},
		{fuzzSSE, "data: " + goSDK + "\r\rdata: " + goSDK + "\r"},
		{fuzzRenamed, `{"jsonrpc":"2.0","id":` + ours + `,"result":` + named + `}`},
		{fuzzRenamed | fuzzTakesEvents, `{"result":` + named + `,"jsonrpc":"2.0","id":` + ours + `}`},
		{fuzzRenamed | fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\n" + "data: \"result\":" + named + "}\n\n"},
		{fuzzRenamed | fuzzSSE, "data: {\"jsonrpc\":\"2.0\",\"id\":" + ours + ",\"result\":{\"content\":[{\"text\":\"a_"},
		{fuzzRenamed | fuzzFailure | fuzzTakesEvents, `{"jsonrpc":"2.0","id":` + ours + `,"error":{"code":-1,` +
			`"message":"call a_b","data":{"t":"x_","uri":"a_b"}}}`},
		{fuzzRenamed, `{"result":{"t":"` + big + ` a_b"},"jsonrpc":"2.0","id":` + ours + `}`},
	}
}

// FuzzBundleRelay: whatever a module answers, the client gets what checkRelayed allows, and exactly what the
// reference reading expects when it can tell; with renamed tools (fuzzRenamed), the response's payload as the reference
// rewrite of names leaves the module's (refRewrite), its structuredContent as it came for a tool whose output schema
// is not plain (fuzzTextOnly); once the hub opened its own event stream (fuzzTakesEvents), that stream whatever the
// module answers.
func FuzzBundleRelay(f *testing.F) {
	for _, s := range relaySeeds() {
		f.Add(s.mode, byte(0), []byte(s.body))
		f.Add(s.mode, byte(1), []byte(s.body))
		f.Add(s.mode|fuzzRenamed|fuzzTakesEvents, byte(2), []byte(s.body))
		f.Add(s.mode|fuzzRenamed, byte(0x83), []byte(s.body))
	}
	f.Fuzz(func(t *testing.T, mode, chunks byte, body []byte) {
		w, e := relayOnce(t, mode, chunks, body)
		checkRelayed(t, mode, chunks, body, w, e)
	})
}

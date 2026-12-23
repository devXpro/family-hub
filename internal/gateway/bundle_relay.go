package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"
)

// Every module of a bundle answers into one connection of the assistant, and an assistant's client matches an answer
// to its request by the id alone, whatever HTTP response carried it. So the hub decides, while the answer streams,
// which bytes of a module's answer reach the client (bundleRelay):
//   - the call a module gets carries a fresh id of the hub's (newBundleCallID, 128 random bits), never the client's:
//     the module never sees the client's ids;
//   - the module's answer, a JSON body or an event stream, is read message by message (the body, or an event's data);
//   - the JSON-RPC response with the hub's id is the call's answer. It goes to the client under the client's id, in
//     the hub's own envelope ({"jsonrpc":"2.0","id":<the client's>,"result":...} or "error"), its result streamed
//     through as it comes, never decoded or held; a result that is not an object (a tools/call's result is one) is
//     dropped before any byte of it goes out. An error is small: it is held whole (at most relayMessageBytes) and
//     passes only when every client reads it (rpcError), as the MCP Go SDK's client fails its whole connection on an
//     error it cannot decode. Either payload passes byte for byte but for the mentions of the module's tools that the
//     bundle renamed, rewritten as it streams (nameRewrite, bundle_rewrite.go). After the response the call is over:
//     the hub reads no more and ends the answer;
//   - a notifications/progress with the client's own progressToken passes, and a notifications/message when the
//     client asked for log messages (the call's _meta has a log level), each at most relayMessageBytes and in the
//     hub's envelope;
//   - everything else is dropped and counted in the call's log line, never relayed: another response, a request of
//     the module (ping, roots/list, elicitation, sampling), another notification, anything that is not JSON-RPC;
//   - the answer to the client is framed by the hub: JSON for a JSON body, an event stream of data-only events for an
//     event stream (no event ids, no retry, so the client never has a reason to resume); and when the module has not
//     started its answer within streamAfter, to a client that takes one, the hub's own event stream (await), in
//     which the module's answer, JSON or an event stream, goes out as an event. In an event stream the hub pings the
//     client whenever it wrote nothing to it for the ping interval, between messages;
//   - until the response's first byte, a module answer that is no valid response to the call (a 4xx or 5xx without
//     a JSON-RPC error for the call, a stream that ends before the response, a module silent for the idle cap, a call
//     past its total cap) becomes a tool error of the hub's for the call. Once the response streams, a module that
//     breaks it off has what it sent closed into valid JSON (jsonScan.complete), and the answer ends there: the
//     client never gets half a message.
//
// A response is known as the call's by its id. When a module writes its result before its id (as the MCP TypeScript
// SDK does), the hub holds the message up to relayMessageBytes to see the id; a longer one is taken as the call's
// response, whatever id follows: it can still only answer the module's own call.

const (
	// relayMessageBytes caps a module message the hub holds: a notification it passes on, the head of a response,
	// a response whose id comes after its result, the body of a module's 4xx or 5xx.
	relayMessageBytes = 64 << 10
	// relayChunkBytes is how much of an answer the hub writes at once.
	relayChunkBytes = 32 << 10
	// maxMemberNameBytes caps the member names of a message the hub reads; a longer one is none of JSON-RPC's.
	maxMemberNameBytes = 64
)

// The caps of a bundle call: the whole call, and a module that sends nothing at all.
const (
	defaultBundleCallTimeout = 5 * time.Minute
	defaultBundleIdleTimeout = 2 * time.Minute
)

// defaultBundleStreamAfter is how long a bundle call waits for the module's answer to start before the hub opens its
// own event stream to a client that takes one (bundleRelay.await).
const defaultBundleStreamAfter = 10 * time.Second

// errBundleCallTooLong is the cause of a bundle call cut at its total cap.
var errBundleCallTooLong = errors.New("the bundle call took longer than its cap")

// Why a bundle call's answer was not the module's response, for the log (logEntry.answerEnd).
const (
	answerNotAResponse = "not_a_response" // the module's answer held no valid response to the call
	answerIdle         = "idle"           // the module sent nothing for the idle cap
	answerTooLong      = "too_long"       // the call ran past its total cap
	answerCutShort     = "cut_short"      // the module broke off its response, closed by the hub
)

// relayDrops counts what the hub dropped of a module's answer.
type relayDrops struct {
	responses, requests, notifications, invalid int
}

// newBundleCallID is a fresh id for a call of the bundle to a module: 128 random bits, as a JSON string.
func newBundleCallID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand never fails
	return hex.EncodeToString(b[:])
}

// bundleRelay is the answer of one bundle call on its way from the module to the client.
type bundleRelay struct {
	idle, ping time.Duration
	e          *logEntry       // the sub-call's line
	status     *int            // the status the sub-call's line logs
	name       string          // the module's name, for the hub's texts
	ours       string          // the id the module got
	clientID   json.RawMessage // the client's id
	progress   json.RawMessage // the client's progressToken, or nil
	logging    bool            // the client asked for log messages
	// renames are the module's tools the bundle renamed, own name -> bundle name (bundleRenames): rewritten in the
	// response's payload
	renames map[string]string
	// textOnly keeps a result's structuredContent as the module sent it: the tool's output schema is not plain
	// (rewritesStructured)
	textOnly bool
	// takesEvents: the client takes an event stream, which the hub opens when the module has not started its answer
	// within streamAfter (await)
	takesEvents bool
	streamAfter time.Duration

	w          http.ResponseWriter
	rc         *http.ResponseController
	werr       error
	sse        bool      // the answer to the client is an event stream: the hub's own, or the module sent one
	events     bool      // the module's answer is an event stream
	started    bool      // the client's status and headers went out
	wrote      time.Time // when the hub last wrote to the client
	out        []byte
	names      *nameRewrite // the payload's rewrite of renamed names, once the response starts; nil: none
	one        [1]byte
	responding bool // the response's bytes are going out
	done       bool // the call's answer is complete
	errorsOnly bool // the module answered 4xx or 5xx: only a JSON-RPC error for the call passes
	msg        relayMessage

	// the event stream being read
	line      uint8
	field     [8]byte
	fieldLen  int
	isData    bool
	skipSpace bool
	cr        bool
	hasData   bool
}

// relayMessage is one message of a module's answer as the hub reads it.
type relayMessage struct {
	js        jsonScan
	buf       []byte // its bytes while it is held, at most relayMessageBytes
	skip      bool   // its rest is dropped
	started   bool   // a byte other than white space came
	nameStart int    // where the name of the member being read starts in buf
	member    string // the member whose value is being read
	valStart  int
	idSeen    bool
	idOurs    bool
	method    bool
	payload   string // "result" or "error": the first of them
	payStart  int
	payEnd    int // 0 until the payload ended
}

// The lines of an event stream.
const (
	lineStart uint8 = iota
	lineField
	lineValue
	lineIgnored
)

// await is forward's wait for a bundle call's answer (target.wait), from the moment the call is sent until the
// module's answer starts or the call fails (answered closes). A module that starts its answer within streamAfter has
// it framed as the module framed it, JSON or an event stream. When it has not by then, a client that takes an event
// stream gets the hub's own (openStream), pinged each interval from the last write, so a long call keeps its
// connection however late the module starts (a module of the MCP Go SDK sends its headers only with its first
// message); the module's response, or the hub's tool error, then goes out as an event of it. A client that takes
// only JSON waits as before.
func (r *bundleRelay) await(answered <-chan struct{}) {
	if !r.takesEvents {
		<-answered
		return
	}
	after := time.NewTimer(r.streamAfter)
	defer after.Stop()
	select {
	case <-answered:
		return
	case <-after.C:
	}
	r.openStream()
	ping := time.NewTimer(r.untilPing())
	defer ping.Stop()
	for {
		select {
		case <-answered:
			return
		case <-ping.C:
			_ = r.keepAlive()
			ping.Reset(r.untilPing())
		}
	}
}

// openStream opens the hub's event stream to the client before the module answered: status 200, the headers and a
// ping, at once.
func (r *bundleRelay) openStream() {
	r.sse = true
	r.start()
	r.out = append(r.out, pingFrame...)
	_ = r.flush()
}

// relay is forward's relay of a bundle call (target.relay): the module's answer, resp, as the hub passes it on to
// w. It returns nil once it answered the client, or ctx's error when the client went away or the access re-check cut
// the call.
func (r *bundleRelay) relay(ctx context.Context, w http.ResponseWriter, resp *http.Response) error {
	r.w, r.rc = w, http.NewResponseController(w)
	*r.status = resp.StatusCode
	body := io.Reader(resp.Body)
	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		r.errorsOnly = true
		body = io.LimitReader(resp.Body, relayMessageBytes)
	case isEventStream(resp.Header.Get("Content-Type")):
		r.events, r.sse = true, true
		r.start()
		if err := r.flush(); err != nil {
			return err
		}
	}
	return r.pump(ctx, body)
}

// unanswered reports whether forward left the call without its answer: nothing went out to the client (written:
// whether anything did), or only the hub's own event stream, its status, headers and pings.
func (r *bundleRelay) unanswered(written bool) bool {
	if r.started {
		return !r.done && r.werr == nil
	}
	return !written
}

// pump reads body as it comes and passes on what the call's answer may hold, until the answer is complete, body
// ends, or ctx ends.
func (r *bundleRelay) pump(ctx context.Context, body io.Reader) error {
	chunks := make(chan chunk)
	next := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go readModuleChunks(body, chunks, next, done)
	idle := time.NewTimer(r.idle)
	defer idle.Stop()
	var ping *time.Timer
	var pings <-chan time.Time
	if r.sse {
		ping = time.NewTimer(r.untilPing())
		defer ping.Stop()
		pings = ping.C
	}
	for {
		select {
		case ch := <-chunks:
			if len(ch.data) > 0 {
				idle.Reset(r.idle)
				r.feed(ch.data)
				if err := r.flush(); err != nil || r.done {
					return err
				}
			}
			if ch.err != nil {
				if ctx.Err() != nil {
					return r.stopped(ctx)
				}
				r.endOfAnswer()
				return r.flush()
			}
			next <- struct{}{}
		case <-pings:
			if err := r.keepAlive(); err != nil {
				return err
			}
			ping.Reset(r.untilPing())
		case <-idle.C:
			r.giveUp(http.StatusGatewayTimeout, answerIdle)
			return r.flush()
		case <-ctx.Done():
			return r.stopped(ctx)
		}
	}
}

// pingFrame is the hub's keep-alive in an event stream: a comment, which every SSE parser skips.
const pingFrame = ": ping\n\n"

// keepAlive pings the client when the hub wrote nothing to it for the ping interval, between two messages: while a
// response streams, no comment may go between its bytes. What the module sends and the hub drops (its comments, other
// notifications) never holds a ping back.
func (r *bundleRelay) keepAlive() error {
	if r.responding || time.Since(r.wrote) < r.ping {
		return nil
	}
	r.out = append(r.out, pingFrame...)
	return r.flush()
}

// untilPing is how long until a ping is due: the ping interval after the hub last wrote to the client, or a whole
// interval when one is due already (a response streams).
func (r *bundleRelay) untilPing() time.Duration {
	if d := r.ping - time.Since(r.wrote); d > 0 {
		return d
	}
	return r.ping
}

// stopped ends the answer of a call whose context ended: the call's total cap answers the client; a cut of the
// access re-check answers it too and returns the context's error (forward logs the cut); a client that went away
// gets nothing more.
func (r *bundleRelay) stopped(ctx context.Context) error {
	var ended accessEnded
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errBundleCallTooLong):
		r.giveUp(http.StatusGatewayTimeout, answerTooLong)
		return r.flush()
	case errors.As(cause, &ended):
		r.end(*r.status, "The call to "+r.name+" was ended: the access to it changed.", "")
		_ = r.flush()
	}
	return ctx.Err()
}

// endOfAnswer is the end of the module's answer (or a failure to read on).
func (r *bundleRelay) endOfAnswer() {
	if r.events {
		if r.line != lineStart {
			r.lineEnd()
		}
		if r.hasData {
			r.hasData = false
			r.msgEnd()
		}
	} else {
		r.msgEnd()
	}
	status := http.StatusBadGateway
	if r.errorsOnly {
		status = *r.status
	}
	r.giveUp(status, answerNotAResponse)
}

// giveUp ends a call the module gave no complete response to (why: answerNotAResponse, answerIdle, answerTooLong),
// logged with status: a tool error of the hub's when nothing of the response went out yet, else what went out closed
// into valid JSON.
func (r *bundleRelay) giveUp(status int, why string) {
	r.end(status, r.name+" did not answer this call properly. It may still have done it: check before you try "+
		"again.", why)
}

// end completes the client's answer: the response closed where it stands, or a tool error of text; nothing when it
// is complete already.
func (r *bundleRelay) end(status int, text, why string) {
	switch {
	case r.done:
		return
	case r.responding:
		r.cutShort()
		return
	}
	*r.status = status
	if why != "" {
		r.e.answerEnd = why
	}
	r.start()
	if r.sse {
		r.out = append(r.out, "data: "...)
	}
	r.out = append(r.out, toolErrorMessage(r.clientID, text)...)
	if r.sse {
		r.out = append(r.out, "\n\n"...)
	}
	r.done = true
}

// start sends the client's status and headers, once.
func (r *bundleRelay) start() {
	if r.started {
		return
	}
	r.started, r.wrote = true, time.Now()
	h := r.w.Header()
	if r.sse {
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache, no-store")
		h.Set("X-Accel-Buffering", "no")
	} else {
		h.Set("Content-Type", "application/json")
	}
	r.w.WriteHeader(http.StatusOK)
}

// flush writes what the answer has so far.
func (r *bundleRelay) flush() error {
	if r.werr != nil || len(r.out) == 0 {
		return r.werr
	}
	_, err := r.w.Write(r.out)
	if err == nil {
		err = r.rc.Flush()
	}
	r.out, r.werr, r.wrote = r.out[:0], err, time.Now()
	return err
}

// feed reads the next bytes of the module's answer.
func (r *bundleRelay) feed(p []byte) {
	for len(p) > 0 && !r.done && r.werr == nil {
		if n := r.plainRun(p); n > 0 {
			r.emit(p[:n])
			p = p[n:]
		} else {
			if r.events {
				r.sseByte(p[0])
			} else {
				r.msgByte(p[0])
			}
			p = p[1:]
		}
		if len(r.out) >= relayChunkBytes {
			_ = r.flush()
		}
	}
}

// plainRun is how many of p's first bytes are plain characters inside a string of the response as it streams:
// they change nothing the hub follows, and go out as they are.
func (r *bundleRelay) plainRun(p []byte) int {
	s := &r.msg.js
	if !r.responding || s.scalar != scString || s.esc || s.hex > 0 || s.cont > 0 ||
		(r.events && (r.line != lineValue || !r.isData || r.skipSpace)) {
		return 0
	}
	for i := 0; i < len(p); {
		switch b := p[i]; {
		case b == '"' || b == '\\' || b < 0x20:
			return i
		case b < utf8.RuneSelf:
			i++
		default: // a whole, valid character; a byte that is not one, or a character the read cuts, goes byte by byte
			c, size := utf8.DecodeRune(p[i:])
			if c == utf8.RuneError && size <= 1 {
				return i
			}
			i += size
		}
	}
	return len(p)
}

// sseByte reads the next byte of an event stream (the WHATWG rules: lines end with CRLF, LF or CR; a line that
// starts with a colon is a comment; a blank line ends an event; the data lines of an event are its message, joined
// by line feeds).
func (r *bundleRelay) sseByte(b byte) {
	if r.cr {
		r.cr = false
		if b == '\n' {
			return
		}
	}
	if b == '\r' || b == '\n' {
		r.cr = b == '\r'
		r.lineEnd()
		return
	}
	switch r.line {
	case lineStart:
		if b == ':' {
			r.line = lineIgnored
			return
		}
		r.line, r.fieldLen = lineField, 0
		r.fieldByte(b)
	case lineField:
		if b == ':' {
			r.line, r.skipSpace, r.isData = lineValue, true, r.fieldIs("data")
			if r.isData {
				r.dataLine()
			}
			return
		}
		r.fieldByte(b)
	case lineValue:
		if r.skipSpace {
			r.skipSpace = false
			if b == ' ' {
				return
			}
		}
		if r.isData {
			r.msgByte(b)
		}
	}
}

func (r *bundleRelay) fieldByte(b byte) {
	if r.fieldLen < len(r.field) {
		r.field[r.fieldLen] = b
	}
	r.fieldLen++
}

func (r *bundleRelay) fieldIs(name string) bool {
	return r.fieldLen == len(name) && string(r.field[:r.fieldLen]) == name
}

func (r *bundleRelay) lineEnd() {
	switch r.line {
	case lineStart: // a blank line: the event ends
		if r.hasData {
			r.hasData = false
			r.msgEnd()
		}
	case lineField: // a field without a colon has an empty value
		if r.fieldIs("data") {
			r.dataLine()
		}
	}
	r.line, r.isData = lineStart, false
}

// dataLine starts a data line of the event: a line feed joins it to the one before.
func (r *bundleRelay) dataLine() {
	if r.hasData {
		r.msgByte('\n')
	}
	r.hasData = true
}

// msgByte reads the next byte of the message.
func (r *bundleRelay) msgByte(b byte) {
	m := &r.msg
	switch {
	case m.skip:
		return
	case r.responding:
		r.streamByte(b)
		return
	case !m.started:
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			return
		}
		m.started = true
		if b != '{' {
			r.dropMessage(&r.e.dropped.invalid)
			return
		}
	}
	pos := len(m.buf)
	m.buf = append(m.buf, b)
	inName, inValue, inNumber := m.js.inMemberName(), m.js.inMemberValue(), m.js.inMemberNumber()
	if m.js.feed(b) != nil {
		r.dropMessage(&r.e.dropped.invalid)
		return
	}
	nowName, nowValue := m.js.inMemberName(), m.js.inMemberValue()
	switch {
	case !inName && nowName:
		m.nameStart = pos
	case inName && !nowName:
		m.member = memberName(m.buf[m.nameStart : pos+1])
	case !inValue && nowValue:
		m.valStart = pos
		if r.valueStarts(pos) {
			return
		}
	case inValue && !nowValue:
		end := pos + 1
		if inNumber { // b ended the number without being part of it
			end = pos
		}
		r.valueEnds(end)
	}
	if len(m.buf) > relayMessageBytes {
		r.overflow()
	}
}

// valueStarts is the start of the value of a member of the message at pos; it reports whether the response began.
func (r *bundleRelay) valueStarts(pos int) bool {
	m := &r.msg
	switch m.member {
	case "method":
		m.method = true
	case "result", "error":
		if m.payload != "" {
			return false
		}
		m.payload, m.payStart = m.member, pos
		switch {
		case !r.answers():
			// a request, a notification, or a module's failure status with a result: dropped at its end
		case m.idSeen && !m.idOurs:
			r.dropMessage(&r.e.dropped.responses)
		case m.idSeen && m.payload == "result" && m.buf[pos] != '{':
			r.dropMessage(&r.e.dropped.invalid) // a tools/call's result is an object: none of its bytes go out
		case m.idSeen && m.payload == "result":
			r.respond(m.buf[pos:])
			return true
		}
		// the call's error is held to its end, and checked whole (respondHeld)
	}
	return false
}

// answers reports whether the message, as read so far, may be the call's response: no method came, and its payload
// is an error when the module answered a failure status.
func (r *bundleRelay) answers() bool {
	return !r.msg.method && (!r.errorsOnly || r.msg.payload == "error")
}

// valueEnds is the end of the value of a member of the message, at end.
func (r *bundleRelay) valueEnds(end int) {
	m := &r.msg
	switch {
	case m.member == "id" && !m.idSeen:
		m.idSeen, m.idOurs = true, r.isOurs(m.buf[m.valStart:end])
		switch {
		case m.payload == "" || !r.answers():
		case !m.idOurs: // a response of another id, after its payload
			r.dropMessage(&r.e.dropped.responses)
		default: // the call's response, its payload before its id: complete, and held
			r.respondHeld()
		}
	case m.member == m.payload && m.payEnd == 0 && m.valStart == m.payStart:
		m.payEnd = end
		if m.idOurs && r.answers() { // the call's error, its id first: held to its end
			r.respondHeld()
		}
	}
}

// overflow is a message past relayMessageBytes that is not streaming: a response that has its result but no id yet
// is taken as the call's response; anything else is dropped, an error too.
func (r *bundleRelay) overflow() {
	m := &r.msg
	if m.payload != "result" || !r.answers() || m.idSeen || m.buf[m.payStart] != '{' {
		r.dropMessage(&r.e.dropped.invalid)
		return
	}
	if m.payEnd > 0 {
		r.respondHeld()
		return
	}
	r.respond(m.buf[m.payStart:])
}

// respondHeld answers the call with the payload the message holds, whole: a result only when it is an object, an
// error only when every client reads it (rpcError); else the message is dropped.
func (r *bundleRelay) respondHeld() {
	m := &r.msg
	payload := m.buf[m.payStart:m.payEnd]
	if (m.payload == "result" && payload[0] != '{') || (m.payload == "error" && !rpcError(payload)) {
		r.dropMessage(&r.e.dropped.invalid)
		return
	}
	r.respond(payload)
	r.closeResponse()
}

// rpcError reports whether raw is a JSON-RPC error object that every client decodes: an object with an integer code
// that fits in 64 bits and a string message, and data of any kind, none of them twice or in another letter case.
func rpcError(raw []byte) bool {
	members, ok := objectMembers(raw)
	if !ok || !exactNames(members, []string{"code", "message", "data"}) {
		return false
	}
	code, hasCode := find(members, "code")
	msg, hasMsg := find(members, "message")
	if !hasCode || !hasMsg || msg[0] != '"' {
		return false
	}
	_, err := strconv.ParseInt(string(code), 10, 64) // JSON has no "+": the digits of an integer, or no code
	return err == nil
}

// msgEnd is the end of a message.
func (r *bundleRelay) msgEnd() {
	m := &r.msg
	switch {
	case r.responding:
		r.cutShort()
	case m.skip || !m.started:
	case !m.js.rootDone:
		r.e.dropped.invalid++
	case m.method && !m.idSeen:
		r.notification(m.buf)
	case m.method:
		r.e.dropped.requests++
	case m.payload != "" && m.payEnd > 0 && m.idOurs && r.answers():
		r.respondHeld()
	default:
		r.e.dropped.responses++
	}
	r.msg = relayMessage{buf: m.buf[:0]}
}

// dropMessage drops the rest of the message, counted in n.
func (r *bundleRelay) dropMessage(n *int) {
	*n++
	r.msg.skip = true
}

// respond starts the call's response with the hub's envelope and prefix, the first bytes of its payload.
func (r *bundleRelay) respond(prefix []byte) {
	r.start()
	if r.sse {
		r.out = append(r.out, "data: "...)
	}
	r.out = append(r.out, `{"jsonrpc":"2.0","id":`...)
	r.out = append(r.out, r.clientID...)
	r.out = append(r.out, `,"`+r.msg.payload+`":`...)
	kind := resultPayload
	switch {
	case r.msg.payload == "error":
		kind = errorPayload
	case r.textOnly:
		kind = textOnlyResult
	}
	r.names = newNameRewrite(r.renames, kind)
	for i, b := range prefix { // the message's own bytes, held, which the hub drops now
		prefix[i] = r.oneLine(b)
	}
	r.emit(prefix)
	r.responding = true
	r.msg.buf = nil
}

// streamByte reads the next byte of the response's payload as it streams.
func (r *bundleRelay) streamByte(b byte) {
	s := &r.msg.js
	number := s.inMemberNumber()
	if s.feed(b) != nil {
		r.cutShort()
		return
	}
	r.one[0] = r.oneLine(b)
	if s.inMemberValue() {
		r.emit(r.one[:])
		return
	}
	if !number { // the payload's last byte; a byte that ends a number payload is not part of it
		r.emit(r.one[:])
	}
	r.closeResponse()
}

// rewriteSliceBytes is how much of a payload the hub rewrites at once: a rewrite adds at most about 20 times the bytes
// it takes (a two-character name between two boundaries, renamed to 64), so what it writes stays a few chunks long.
const rewriteSliceBytes = 1 << 10

// emit writes p, bytes of the response's payload, with the mentions of renamed tools rewritten (names), a slice at a
// time, so that what the rewrite adds goes out as it grows; nothing more once the client cannot be written to.
func (r *bundleRelay) emit(p []byte) {
	if r.names == nil {
		r.out = append(r.out, p...)
		return
	}
	for len(p) > 0 && r.werr == nil {
		n := min(len(p), rewriteSliceBytes)
		r.out = r.names.write(r.out, p[:n])
		p = p[n:]
		if len(r.out) >= relayChunkBytes {
			_ = r.flush()
		}
	}
}

// oneLine is b of a message the hub passes on: in an event stream a line break between its tokens (the module's own
// data lines) becomes a space, as it must stay on the event's one data line.
func (r *bundleRelay) oneLine(b byte) byte {
	if r.sse && (b == '\n' || b == '\r') {
		return ' '
	}
	return b
}

// closeResponse ends the response after its payload: the call's answer is complete.
func (r *bundleRelay) closeResponse() {
	r.out = append(r.names.flush(r.out), '}')
	if r.sse {
		r.out = append(r.out, "\n\n"...)
	}
	r.e.renamed = r.names.replaced()
	r.responding, r.done = false, true
}

// cutShort closes a response the module broke off into valid JSON where it stands, and ends the answer: what the
// rewrite of names held back goes out as it came, then what closes the payload and the envelope.
func (r *bundleRelay) cutShort() {
	r.out = append(r.names.flush(r.out), r.msg.js.complete()...)
	if r.sse {
		r.out = append(r.out, "\n\n"...)
	}
	r.e.answerEnd, r.e.renamed = answerCutShort, r.names.replaced()
	r.responding, r.done = false, true
}

// notification passes on raw, a whole notification of the module, when it may reach the client: a
// notifications/progress with the client's own progressToken, or a notifications/message when the client asked for
// log messages, read strictly (no member of JSON-RPC, nor the progressToken, twice or in another letter case). It goes
// in the hub's envelope; anything else is dropped.
func (r *bundleRelay) notification(raw []byte) {
	members, ok := objectMembers(raw)
	var method string
	if ok && exactNames(members, rpcMembers) {
		if v, found := find(members, "method"); !found || json.Unmarshal(v, &method) != nil {
			ok = false
		}
	}
	params, _ := find(members, "params")
	pm, isObject := objectMembers(params)
	pass := false
	switch {
	case !ok || !isObject || !r.events:
	case method == "notifications/progress":
		if tok, found := find(pm, "progressToken"); found && exactNames(pm, []string{"progressToken"}) {
			pass = sameToken(tok, r.progress)
		}
	case method == "notifications/message":
		pass = r.logging
	}
	if !pass {
		r.e.dropped.notifications++
		return
	}
	r.out = append(r.out, `data: {"jsonrpc":"2.0","method":`...)
	r.out = strconv.AppendQuote(r.out, method)
	r.out = append(r.out, `,"params":`...)
	for _, b := range params {
		r.out = append(r.out, r.oneLine(b))
	}
	r.out = append(r.out, "}\n\n"...)
}

// isOurs reports whether raw, the id of a module's response, is the id the hub gave the call.
func (r *bundleRelay) isOurs(raw []byte) bool {
	var id string
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &id) == nil && id == r.ours
}

// sameToken reports whether a module's progressToken is the client's, token.
func sameToken(raw, token json.RawMessage) bool {
	if len(raw) == 0 || len(token) == 0 {
		return false
	}
	if raw[0] == '"' || token[0] == '"' {
		var a, b string
		return json.Unmarshal(raw, &a) == nil && json.Unmarshal(token, &b) == nil && a == b
	}
	return string(raw) == string(token)
}

// memberName is the member name raw (a JSON string), or "" for a name longer than any of JSON-RPC's.
func memberName(raw []byte) string {
	var name string
	if len(raw) > maxMemberNameBytes || json.Unmarshal(raw, &name) != nil {
		return ""
	}
	return name
}

// toolErrorMessage is the JSON-RPC response of a tool error of text the hub answers for a module, under the client's
// id.
func toolErrorMessage(id json.RawMessage, text string) []byte {
	b, _ := json.Marshal(toolErrorAnswer{JSONRPC: "2.0", ID: id, // a struct of strings always encodes
		Result: toolErrorResult{Content: []textContent{{Type: "text", Text: text}}, IsError: true}})
	return b
}

// readModuleChunks reads r into out one chunk at a time, and waits on next before it reuses its buffer, until r ends
// or done closes. Closing r is what ends a pending read.
func readModuleChunks(r io.Reader, out chan<- chunk, next, done <-chan struct{}) {
	buf := make([]byte, relayChunkBytes)
	for {
		n, err := r.Read(buf)
		select {
		case out <- chunk{data: buf[:n], err: err}:
		case <-done:
			return
		}
		if err != nil {
			return
		}
		select {
		case <-next:
		case <-done:
			return
		}
	}
}

// chunk is one read of a module's answer.
type chunk struct {
	data []byte
	err  error
}

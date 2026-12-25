package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ending is why a relay ends: the close code and reason each side gets. A code of 0 is a side that is gone already:
// its connection is closed without a handshake.
type ending struct {
	what         string // for the log
	viewer       websocket.StatusCode
	viewerReason string
	module       websocket.StatusCode
	moduleReason string
}

// The endings of a relay (docs/CONTRACT.md, "Live sessions", close codes).
var (
	endedByModule = ending{what: "ended by the module", viewer: contract.LiveCloseEnded, viewerReason: "ended",
		module: websocket.StatusNormalClosure, moduleReason: "ended"}
	moduleClosed = ending{what: "closed by the module", viewer: contract.LiveCloseEnded, viewerReason: "ended"}
	expired      = ending{what: "expired", viewer: contract.LiveCloseExpired, viewerReason: "expired",
		module: websocket.StatusNormalClosure, moduleReason: "expired"}
	replaced = ending{what: "replaced", viewer: contract.LiveCloseReplaced, viewerReason: "replaced",
		module: websocket.StatusNormalClosure, moduleReason: "replaced"}
	accessEnded = ending{what: "access ended", viewer: contract.LiveCloseAccess, viewerReason: "access ended",
		module: websocket.StatusNormalClosure, moduleReason: "access ended"}
	unknownAtModule = ending{what: "unknown at the module", viewer: contract.LiveCloseUnknown,
		viewerReason: "unknown session"}
	idle = ending{what: "idle", viewer: contract.LiveCloseLimits, viewerReason: "idle",
		module: websocket.StatusNormalClosure, moduleReason: "idle"}
	moduleTooBig = ending{what: "a message of the module too big", viewer: contract.LiveCloseLimits,
		viewerReason: "limits", module: contract.LiveCloseLimits, moduleReason: "too big"}
	moduleFlood = ending{what: "the module flooded", viewer: contract.LiveCloseLimits, viewerReason: "limits",
		module: contract.LiveCloseLimits, moduleReason: "flood"}
	viewerTooBig = ending{what: "a message of the viewer too big", viewer: contract.LiveCloseLimits,
		viewerReason: "too big", module: websocket.StatusNormalClosure, moduleReason: "viewer left"}
	viewerBinary = ending{what: "binary input", viewer: contract.LiveCloseLimits, viewerReason: "binary input",
		module: websocket.StatusNormalClosure, moduleReason: "viewer left"}
	viewerFlood = ending{what: "the viewer flooded", viewer: contract.LiveCloseLimits, viewerReason: "flood",
		module: websocket.StatusNormalClosure, moduleReason: "viewer left"}
	viewerLeft  = ending{what: "the viewer left", module: websocket.StatusNormalClosure, moduleReason: "viewer left"}
	viewerGone  = ending{what: "the viewer is gone", module: websocket.StatusGoingAway, moduleReason: "viewer gone"}
	unavailable = ending{what: "the module is unavailable", viewer: contract.LiveCloseUnavailable,
		viewerReason: "module unavailable"}
	goingAway = ending{what: "the hub stops", viewer: websocket.StatusGoingAway, viewerReason: "going away",
		module: websocket.StatusGoingAway, moduleReason: "going away"}
)

// relay is one viewer of a session and its connection to the module.
type relay struct {
	s      *Service
	sess   Session
	viewer core.Viewer
	req    *http.Request // the viewer's request, its headers only: the re-checks of the sign-in read them
	vc     *websocket.Conn
	log    *zap.Logger

	mu     sync.Mutex
	mc     *websocket.Conn // the module's, once dialed
	why    *ending
	ended  chan struct{} // closed by end
	closed chan struct{} // closed once both connections are

	active                 atomic.Int64 // UnixNano of the last frame or input
	forged                 atomic.Int64 // the module's messages of the hub's own type, dropped
	malformed              atomic.Int64 // the module's text messages that are not one JSON object, dropped
	oversized              atomic.Int64 // the module's frames over the size cap (or no JPEG), dropped
	frames, dropped, input atomic.Int64

	// The meters of each direction, each used by its pump alone.
	fps, texts, bytes *meter
	inputs            *meter
}

func (s *Service) newRelay(sess Session, v core.Viewer, req *http.Request, vc *websocket.Conn) *relay {
	r := &relay{s: s, sess: sess, viewer: v, req: req, vc: vc, ended: make(chan struct{}),
		closed: make(chan struct{}),
		log: s.log.With(zap.String("module", string(sess.Module)), zap.String("session", sess.ID),
			zap.String("person", string(sess.Person))),
		fps: newMeter(contract.LiveMaxFPS, contract.LiveMaxFPS),
		texts: newMeter(contract.LiveMaxTextPerSecond,
			contract.LiveMaxTextPerSecond*contract.LiveBytesWindowSeconds),
		bytes:  newMeter(contract.LiveMaxBytesPerSecond, contract.LiveMaxBytesPerSecond*contract.LiveBytesWindowSeconds),
		inputs: newMeter(contract.LiveMaxInputPerSecond, contract.LiveMaxInputPerSecond),
	}
	r.touch(s.now())
	return r
}

func (r *relay) touch(now time.Time) { r.active.Store(now.UnixNano()) }

// end ends the relay with why, once: both connections are closed with their codes, in the background.
func (r *relay) end(why ending) {
	r.mu.Lock()
	if r.why != nil {
		r.mu.Unlock()
		return
	}
	r.why = &why
	mc := r.mc
	close(r.ended)
	r.mu.Unlock()
	go func() {
		var wg sync.WaitGroup
		wg.Go(func() { closeConn(r.vc, why.viewer, why.viewerReason) })
		if mc != nil {
			wg.Go(func() { closeConn(mc, why.module, why.moduleReason) })
		}
		wg.Wait()
		close(r.closed)
	}()
}

// ending is why the relay ended; the zero ending while it runs.
func (r *relay) ending() ending {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.why == nil {
		return ending{}
	}
	return *r.why
}

// attach gives the relay its module connection; false (and the connection closed) when the relay ended meanwhile.
func (r *relay) attach(mc *websocket.Conn) bool {
	r.mu.Lock()
	why := r.why
	if why == nil {
		r.mc = mc
	}
	r.mu.Unlock()
	if why != nil {
		closeConn(mc, why.module, why.moduleReason)
		return false
	}
	return true
}

// waitClosed waits until both connections are closed, or d.
func (r *relay) waitClosed(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-r.closed:
	case <-t.C:
	}
}

// closeConn closes c with code and reason; code 0 closes it without a handshake.
func closeConn(c *websocket.Conn, code websocket.StatusCode, reason string) {
	if code == 0 {
		_ = c.CloseNow()
		return
	}
	_ = c.Close(code, reason)
}

// run serves the viewer of r until the relay ends: it sends the hub's own first message (sendSession), takes the
// session's place from an older viewer (which is closed with contract.LiveCloseReplaced), opens the module's
// WebSocket and relays both ways.
func (s *Service) run(r *relay) {
	// The hub's own message comes first, before the viewer takes the session's place: one that cannot take it is gone,
	// and the viewer it would replace stays.
	if !r.sendSession() {
		closeConn(r.vc, 0, "")
		r.log.Info("live: a viewer was gone before it got the session")
		return
	}
	s.mu.Lock()
	old := s.relays[r.sess.ID]
	s.relays[r.sess.ID] = r
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.relays[r.sess.ID] == r {
			delete(s.relays, r.sess.ID)
		}
		s.mu.Unlock()
	}()
	if old != nil {
		old.end(replaced)
		old.waitClosed(s.opts.ReplaceWait)
	}
	start := time.Now()
	mc, err := s.deps.Dialer.DialLive(s.ctx, r.sess.Module, r.viewer, r.sess.ID)
	switch {
	case err != nil && s.ctx.Err() != nil:
		r.end(goingAway)
	case err != nil && errors.Is(err, gateway.ErrLiveUnknown):
		r.end(unknownAtModule)
	case err != nil:
		r.end(unavailable)
	}
	if err != nil {
		r.waitClosed(s.opts.ReplaceWait)
		r.log.Info("live: a viewer could not be relayed", zap.String("ended", r.ending().what))
		return
	}
	mc.SetReadLimit(-1) // the pumps cap each message themselves, to close with the contract's code
	if !r.attach(mc) {
		r.waitClosed(s.opts.ReplaceWait)
		return
	}
	r.log.Info("live: a viewer connected")
	var pumps sync.WaitGroup
	pumps.Go(r.moduleToViewer)
	pumps.Go(r.viewerToModule)
	r.supervise()
	r.waitClosed(s.opts.ReplaceWait + 10*time.Second)
	pumps.Wait()
	r.log.Info("live: a viewer left", zap.String("ended", r.ending().what), zap.Duration("took", time.Since(start)),
		zap.Int64("frames", r.frames.Load()), zap.Int64("dropped", r.dropped.Load()),
		zap.Int64("input", r.input.Load()))
}

// sendSession sends the viewer the hub's own first message, contract.LiveSessionInfo with the session's stored title,
// before anything of the module; false when the viewer cannot take it.
func (r *relay) sendSession() bool {
	msg, err := json.Marshal(contract.LiveSessionInfo{T: contract.LiveMsgSession, Title: r.sess.Title})
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(r.s.ctx, r.s.opts.WriteTimeout)
	defer cancel()
	return r.vc.Write(ctx, websocket.MessageText, msg) == nil
}

// admitContent reports whether a message of the module may reach the viewer by what it holds: a text message must be
// one JSON object of a type of the module's own (moduleTextOK), a frame (contract.LiveFrame) a JPEG of at most
// contract.LiveMaxFrameSide pixels a side (frameOK). Each kind of refusal is logged once per viewer, without the
// message.
func (r *relay) admitContent(typ websocket.MessageType, msg []byte) bool {
	switch {
	case typ == websocket.MessageText && json.Valid(msg) && hubOnly(msg):
		// The hub's own type: a module never speaks as the hub.
		if r.forged.Add(1) == 1 {
			r.log.Warn("live: the module sent a message of a type only the hub sends; it is dropped")
		}
		return false
	case typ == websocket.MessageText && !moduleTextOK(msg):
		if r.malformed.Add(1) == 1 {
			r.log.Warn("live: the module sent a text message that is not exactly one JSON object; it is dropped")
		}
		return false
	case typ == websocket.MessageBinary && !frameOK(msg):
		if r.oversized.Add(1) == 1 {
			r.log.Warn("live: the module sent a frame that is no JPEG within the size cap; it is dropped",
				zap.Int("max_side", contract.LiveMaxFrameSide))
		}
		return false
	}
	return true
}

// moduleTextOK reports whether a text message of the module may reach the viewer: valid UTF-8 that is exactly one
// JSON object, JSON's own white space around it allowed and nothing else (no byte-order mark, comment or trailing
// data, which one viewer's parser may skip and another refuse), and not of the hub's own type (hubOnly). So every
// viewer reads the message the hub checked, or none.
func moduleTextOK(msg []byte) bool {
	if !utf8.Valid(msg) || !json.Valid(msg) {
		return false
	}
	if body := bytes.TrimLeft(msg, " \t\r\n"); len(body) == 0 || body[0] != '{' {
		return false
	}
	return !hubOnly(msg)
}

// frameOK reports whether a binary message of the module may reach the viewer: a frame (contract.LiveFrame) must be a
// JPEG whose frame header says at most contract.LiveMaxFrameSide pixels a side, so no viewer decodes a small file into
// hundreds of MiB. A binary message of another type passes as before: no viewer decodes it.
func frameOK(msg []byte) bool {
	if len(msg) == 0 || msg[0] != contract.LiveFrame {
		return true
	}
	w, h, ok := jpegSize(msg[1:])
	return ok && w <= contract.LiveMaxFrameSide && h <= contract.LiveMaxFrameSide
}

// jpegSize reads a JPEG's width and height from its first frame header (SOF0-3, 5-7, 9-11, 13-15), walking the
// segments from SOI; ok is false for data that is no JPEG, has no frame header before the scan, or says 0 pixels a
// side.
func jpegSize(data []byte) (w, h int, ok bool) {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return 0, 0, false
	}
	for i := 2; i < len(data); {
		if data[i] != 0xff {
			return 0, 0, false
		}
		for i < len(data) && data[i] == 0xff { // fill bytes
			i++
		}
		if i >= len(data) {
			return 0, 0, false
		}
		marker := data[i]
		i++
		switch {
		case marker == 0x01 || marker >= 0xd0 && marker <= 0xd7: // TEM, RSTn: no length
			continue
		case marker == 0xd9 || marker == 0xda: // EOI or SOS before a frame header
			return 0, 0, false
		}
		if i+2 > len(data) {
			return 0, 0, false
		}
		n := int(data[i])<<8 | int(data[i+1])
		if n < 2 || i+n > len(data) {
			return 0, 0, false
		}
		if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
			if n < 7 {
				return 0, 0, false
			}
			h, w = int(data[i+3])<<8|int(data[i+4]), int(data[i+5])<<8|int(data[i+6])
			return w, h, w > 0 && h > 0
		}
		i += n
	}
	return 0, 0, false
}

// hubOnly reports whether a text message of the module claims a type only the hub sends (contract.LiveMsgSession):
// a top-level "t" of that value, or more than one "t" (a viewer's parser could take either). The keys and values are
// compared as JSON reads them, escapes resolved. Text that is no JSON object passes, as the hub reads nothing else of
// it.
func hubOnly(msg []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(msg))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	ts := 0
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return false
		}
		if k != "t" {
			continue
		}
		ts++
		var s string
		if json.Unmarshal(v, &s) == nil && s == contract.LiveMsgSession {
			return true
		}
	}
	return ts > 1
}

// supervise ends the relay at the session's end, when it has been idle for Options.Idle, when the viewer's access
// ends, when a ping of the viewer fails and when the hub stops; it returns once the relay has ended.
func (r *relay) supervise() {
	o := r.s.opts
	expiry := time.NewTimer(r.sess.ExpiresAt.Sub(r.s.now()))
	defer expiry.Stop()
	tick := time.NewTicker(o.Tick)
	defer tick.Stop()
	recheck := time.NewTicker(o.AccessRecheck)
	defer recheck.Stop()
	ping := time.NewTicker(o.Ping)
	defer ping.Stop()
	for {
		select {
		case <-r.ended:
			return
		case <-r.s.ctx.Done():
			r.end(goingAway)
		case <-expiry.C:
			r.end(expired)
		case <-tick.C:
			if r.s.now().Sub(time.Unix(0, r.active.Load())) >= o.Idle {
				r.end(idle)
			}
		case <-recheck.C:
			ok, err := r.s.stillAllowed(r)
			switch {
			case err != nil:
				r.log.Warn("live: a viewer's access could not be checked; it stays open", zap.Error(err))
			case !ok:
				r.log.Info("live: a viewer's access ended")
				r.end(accessEnded)
			}
		case <-ping.C:
			go r.ping()
		}
	}
}

// ping pings the viewer; one that does not answer is gone.
func (r *relay) ping() {
	ctx, cancel := context.WithTimeout(r.s.ctx, r.s.opts.WriteTimeout)
	defer cancel()
	if err := r.vc.Ping(ctx); err != nil && r.s.ctx.Err() == nil {
		r.end(viewerGone)
	}
}

// moduleToViewer relays the module's messages to the viewer: binary messages (frames) of at most
// contract.LiveMaxBinary bytes and text of at most contract.LiveMaxText, within the frame, text and byte rates. A
// message past a rate is dropped; a module that keeps far past them, or sends a message too big, is closed with
// contract.LiveCloseLimits.
func (r *relay) moduleToViewer() {
	for {
		typ, rd, err := r.mc.Reader(context.Background())
		if err != nil {
			r.moduleGone(err)
			return
		}
		limit := contract.LiveMaxText
		if typ == websocket.MessageBinary {
			limit = contract.LiveMaxBinary
		}
		msg, err := io.ReadAll(io.LimitReader(rd, int64(limit)+1))
		if err != nil {
			r.moduleGone(err)
			return
		}
		if len(msg) > limit {
			r.end(moduleTooBig)
			return
		}
		now := r.s.now()
		if typ == websocket.MessageBinary {
			r.touch(now)
		}
		if ok, flood := r.admitOut(now, typ, len(msg)); !ok {
			if flood {
				r.log.Warn("live: the module sends far past the limits", zap.Int64("dropped", r.dropped.Load()))
				r.end(moduleFlood)
				return
			}
			r.dropped.Add(1)
			continue
		}
		if !r.admitContent(typ, msg) {
			r.dropped.Add(1)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.s.opts.WriteTimeout)
		err = r.vc.Write(ctx, typ, msg)
		cancel()
		if err != nil {
			r.end(viewerGone)
			return
		}
		if typ == websocket.MessageBinary {
			r.frames.Add(1)
		}
	}
}

// admitOut takes room in the meters for a message of the module of n bytes: a frame needs a frame and its bytes, a
// text message a text and its bytes (contract.LiveMaxTextPerSecond: short texts would pass the byte rate by the
// hundred thousand). ok is false when there is no room (the message is dropped); flood when the module keeps sending
// far past the rates.
func (r *relay) admitOut(now time.Time, typ websocket.MessageType, n int) (ok, flood bool) {
	count := r.texts
	if typ == websocket.MessageBinary {
		count = r.fps
	}
	switch {
	case !count.room(now, 1):
		return false, count.refuse(now, 1) || r.bytes.refuse(now, float64(n))
	case !r.bytes.room(now, float64(n)):
		return false, r.bytes.refuse(now, float64(n))
	}
	count.take(1)
	r.bytes.take(float64(n))
	return true, false
}

// moduleGone ends the relay after the module's connection ended with err: a normal close (or contract.LiveCloseEnded)
// is contract.LiveCloseEnded for the viewer, anything else contract.LiveCloseUnavailable.
func (r *relay) moduleGone(err error) {
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, contract.LiveCloseEnded:
		r.end(moduleClosed)
	default:
		r.end(unavailable)
	}
}

// viewerToModule relays the viewer's input to the module: text messages of at most contract.LiveMaxText bytes, within
// contract.LiveMaxInputPerSecond. Input past the rate is dropped; a viewer that keeps far past it, sends a message too
// big or a binary one is closed with contract.LiveCloseLimits.
func (r *relay) viewerToModule() {
	for {
		typ, rd, err := r.vc.Reader(context.Background())
		if err != nil {
			r.end(viewerLeft)
			return
		}
		if typ != websocket.MessageText {
			r.end(viewerBinary)
			return
		}
		msg, err := io.ReadAll(io.LimitReader(rd, contract.LiveMaxText+1))
		if err != nil {
			r.end(viewerLeft)
			return
		}
		if len(msg) > contract.LiveMaxText {
			r.end(viewerTooBig)
			return
		}
		now := r.s.now()
		r.touch(now)
		if !r.inputs.room(now, 1) {
			if r.inputs.refuse(now, 1) {
				r.log.Warn("live: the viewer sends far past the input rate")
				r.end(viewerFlood)
				return
			}
			continue
		}
		r.inputs.take(1)
		ctx, cancel := context.WithTimeout(context.Background(), r.s.opts.WriteTimeout)
		err = r.mc.Write(ctx, websocket.MessageText, msg)
		cancel()
		if err != nil {
			r.end(unavailable)
			return
		}
		r.input.Add(1)
	}
}

// meter is a token bucket (rate a second, burst tokens) with the amount it refused in the current window: a peer that
// keeps sending at least three times the rate floods (refused > 2 * rate * window).
type meter struct {
	rate, burst, tokens float64
	last                time.Time
	winStart            time.Time
	refused             float64
}

// meterWindow is the window a flood is counted in.
const meterWindow = contract.LiveBytesWindowSeconds * time.Second

func newMeter(rate, burst float64) *meter { return &meter{rate: rate, burst: burst, tokens: burst} }

// room reports whether n fits now.
func (m *meter) room(now time.Time, n float64) bool {
	if !m.last.IsZero() && now.After(m.last) {
		m.tokens = min(m.burst, m.tokens+now.Sub(m.last).Seconds()*m.rate)
	}
	m.last = now
	return m.tokens >= n
}

// take takes n; room said it fits.
func (m *meter) take(n float64) { m.tokens -= n }

// refuse counts n refused at now and reports a flood.
func (m *meter) refuse(now time.Time, n float64) bool {
	if now.Sub(m.winStart) >= meterWindow {
		m.winStart, m.refused = now, 0
	}
	m.refused += n
	return m.refused > 2*m.rate*meterWindow.Seconds()
}

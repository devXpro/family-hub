// Package livetest is a test client of the hub's live sessions (docs/CONTRACT.md, "Live sessions") for the e2e tests
// and for checks by hand (cmd/livetest). It signs a test person in with a passkey of its own, as the iPhone app does
// (the session in the Authorization header), connects to a session as that person, reads what the module sends
// (frames, meta and state messages, the close) and sends pointer, wheel, key and text events.
//
// It is test tooling, never a viewer of the hub's apps. It prints no secret: the session token and the passkey stay
// in the files the caller names.
package livetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/devXpro/family-hub/pkg/contract"
)

// UserAgent is the client's User-Agent: a native client's form, so its session is labelled as one.
const UserAgent = "FamilyHub/1.0.0 (livetest; Go)"

// Config is where and as whom a Client connects.
type Config struct {
	Hub     string // the hub's public URL, e.g. https://hub.example.net
	Module  string // the module id
	Session string // the session id, l-…
	// Token is an app session's token (Authorization: Session). Cookie, instead, is a browser session's cookie
	// ("name=value"), sent with the hub's own Origin, as the web app's page does.
	Token  string
	Cookie string
	// HTTPClient makes the handshake; nil is http.DefaultClient.
	HTTPClient *http.Client
}

// Kinds of an Event.
const (
	KindFrame = "frame" // a binary message: Frame holds the JPEG after the type byte
	KindMeta  = "meta"
	KindState = "state"
	// KindSession is the hub's own first message: Session holds it.
	KindSession = "session"
	KindText    = "text"  // any other text message
	KindClose   = "close" // the connection ended: Code and Reason
)

// Event is one thing the viewer got.
type Event struct {
	Kind  string
	At    time.Time
	Frame []byte // KindFrame: the JPEG
	Type  byte   // KindFrame: the type byte (contract.LiveFrame)
	Raw   []byte // a text message as it came
	Meta  contract.LiveMeta
	State contract.LiveState
	// Session is the hub's own first message (KindSession): the session's title.
	Session contract.LiveSessionInfo
	Code    websocket.StatusCode // KindClose: the close code (-1 when the connection dropped without one)
	Reason  string               // KindClose
}

// Client is one viewer's connection.
type Client struct {
	conn    *websocket.Conn
	events  chan Event
	done    chan struct{}
	dropped atomic.Int64
}

// ErrClosed is Next's error once the close event has been read.
var ErrClosed = errors.New("livetest: the connection is closed")

// Dial connects to the session: GET <hub>/api/account/modules/<module>/live/<session> with the WebSocket upgrade. A
// refusal before the upgrade is an error naming the HTTP status; one after it is the first event, a close.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	u, err := viewerURL(cfg.Hub, cfg.Module, cfg.Session)
	if err != nil {
		return nil, err
	}
	h := http.Header{"User-Agent": {UserAgent}}
	switch {
	case cfg.Token != "":
		h.Set("Authorization", "Session "+cfg.Token)
	case cfg.Cookie != "":
		h.Set("Cookie", cfg.Cookie)
		h.Set("Origin", strings.TrimSuffix(cfg.Hub, "/"))
	}
	conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h, HTTPClient: cfg.HTTPClient})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("livetest: the hub answered %d: %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("livetest: %w", err)
	}
	conn.SetReadLimit(contract.LiveMaxBinary + 1)
	c := &Client{conn: conn, events: make(chan Event, 64), done: make(chan struct{})}
	// The connection outlives the handshake's context: Close or the session's end ends it.
	go c.read(context.WithoutCancel(ctx))
	return c, nil
}

func viewerURL(hub, module, session string) (string, error) {
	base, err := url.Parse(strings.TrimSuffix(hub, "/"))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return "", fmt.Errorf("livetest: %q is no hub URL", hub)
	}
	if !contract.LiveSessionPattern.MatchString(session) {
		return "", fmt.Errorf("livetest: %q is no session id", session)
	}
	return base.String() + "/api/account/modules/" + url.PathEscape(module) + "/live/" + session, nil
}

// read turns every message into an event, until the connection ends with a close event.
func (c *Client) read(ctx context.Context) {
	defer close(c.events)
	for {
		typ, data, err := c.conn.Read(ctx)
		now := time.Now()
		if err != nil {
			ev := Event{Kind: KindClose, At: now, Code: websocket.CloseStatus(err)}
			var ce websocket.CloseError
			if errors.As(err, &ce) {
				ev.Reason = ce.Reason
			} else {
				ev.Reason = err.Error()
			}
			select {
			case c.events <- ev:
			case <-c.done:
			}
			return
		}
		ev := Event{At: now, Raw: data}
		switch {
		case typ == websocket.MessageBinary && len(data) > 0:
			ev.Kind, ev.Type, ev.Frame, ev.Raw = KindFrame, data[0], data[1:], nil
		default:
			var m contract.LiveMessage
			_ = json.Unmarshal(data, &m)
			switch m.T {
			case contract.LiveMsgMeta:
				ev.Kind = KindMeta
				_ = json.Unmarshal(data, &ev.Meta)
			case contract.LiveMsgSession:
				ev.Kind = KindSession
				_ = json.Unmarshal(data, &ev.Session)
			case contract.LiveMsgState:
				ev.Kind = KindState
				_ = json.Unmarshal(data, &ev.State)
			default:
				ev.Kind = KindText
			}
		}
		if ev.Kind == KindFrame {
			// A reader that falls behind loses frames, never the connection: the hub would close a viewer that
			// stops reading.
			select {
			case c.events <- ev:
			case <-c.done:
				return
			default:
				c.dropped.Add(1)
			}
			continue
		}
		select {
		case c.events <- ev:
		case <-c.done:
			return
		}
	}
}

// Dropped is the number of frames dropped because the reader fell behind.
func (c *Client) Dropped() int64 { return c.dropped.Load() }

// Next is the next event, waiting until ctx ends; after the close event it is ErrClosed.
func (c *Client) Next(ctx context.Context) (Event, error) {
	select {
	case ev, ok := <-c.events:
		if !ok {
			return Event{}, ErrClosed
		}
		return ev, nil
	case <-ctx.Done():
		return Event{}, ctx.Err()
	}
}

// Wait reads events until one of kind comes and returns it; a close that comes first is returned with ErrClosed.
func (c *Client) Wait(ctx context.Context, kind string) (Event, error) {
	for {
		ev, err := c.Next(ctx)
		if err != nil {
			return ev, err
		}
		if ev.Kind == kind {
			return ev, nil
		}
		if ev.Kind == KindClose {
			return ev, ErrClosed
		}
	}
}

// Send sends v as a text message.
func (c *Client) Send(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.conn.Write(ctx, websocket.MessageText, b)
}

// Hello tells the module the viewer's size and scale.
func (c *Client) Hello(ctx context.Context, w, h int, scale float64) error {
	return c.Send(ctx, contract.LiveHello{T: contract.LiveMsgHello, W: w, H: h, Scale: scale})
}

// Pointer sends a pointer event: phase "down", "move" or "up" at x and y (0..1 over the frame), button "left" or
// "right".
func (c *Client) Pointer(ctx context.Context, phase string, x, y float64, button string) error {
	return c.Send(ctx, contract.LivePointer{T: contract.LiveMsgPointer, Phase: phase, X: x, Y: y, Button: button})
}

// Click is a left button's down and up at x and y.
func (c *Client) Click(ctx context.Context, x, y float64) error {
	if err := c.Pointer(ctx, "down", x, y, "left"); err != nil {
		return err
	}
	return c.Pointer(ctx, "up", x, y, "left")
}

// Wheel scrolls by dx and dy at x and y.
func (c *Client) Wheel(ctx context.Context, x, y, dx, dy float64) error {
	return c.Send(ctx, contract.LiveWheel{T: contract.LiveMsgWheel, X: x, Y: y, DX: dx, DY: dy})
}

// Key sends a key going "down" or "up", with the modifiers held.
func (c *Client) Key(ctx context.Context, phase, key, code string, mods ...string) error {
	return c.Send(ctx, contract.LiveKey{T: contract.LiveMsgKey, Phase: phase, Key: key, Code: code, Mods: mods})
}

// Press is a key's down and up.
func (c *Client) Press(ctx context.Context, key, code string, mods ...string) error {
	if err := c.Key(ctx, "down", key, code, mods...); err != nil {
		return err
	}
	return c.Key(ctx, "up", key, code, mods...)
}

// Text types s as it is.
func (c *Client) Text(ctx context.Context, s string) error {
	return c.Send(ctx, contract.LiveText{T: contract.LiveMsgText, Text: s})
}

// Done tells the module the person is finished.
func (c *Client) Done(ctx context.Context) error {
	return c.Send(ctx, contract.LiveDone{T: contract.LiveMsgDone})
}

// Close leaves the session with a normal close.
func (c *Client) Close() error {
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	return c.conn.Close(websocket.StatusNormalClosure, "")
}

// SaveFrame writes a frame's JPEG into dir as frame-<n>.jpg, or, with asPNG, decoded and written as frame-<n>.png. It
// returns the file's path.
func SaveFrame(dir string, n int, frame []byte, asPNG bool) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	if !asPNG {
		p := filepath.Join(dir, fmt.Sprintf("frame-%05d.jpg", n))
		return p, os.WriteFile(p, frame, 0o600)
	}
	img, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil {
		return "", fmt.Errorf("livetest: the frame is no JPEG: %w", err)
	}
	p := filepath.Join(dir, fmt.Sprintf("frame-%05d.png", n))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: the caller's own directory
	if err != nil {
		return "", err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return "", err
	}
	return p, f.Close()
}

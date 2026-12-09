package pushrelay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// clientTimeout bounds one request of a Client with no HTTP client of its own: the relay may try Apple up to three
// times, each within apns.Timeout.
const clientTimeout = 40 * time.Second

// maxAnswer bounds what a Client reads of the relay's answer.
const maxAnswer = 64 << 10

// Client is a hub's client of a relay. It is safe for concurrent use.
type Client struct {
	base string
	key  ed25519.PrivateKey
	pub  ed25519.PublicKey
	hc   *http.Client
	now  func() time.Time
}

// NewClient is a client of the relay at baseURL ("https://push.example.com") that signs with the hub's key; hc nil
// is a client with a timeout of its own.
func NewClient(baseURL string, key ed25519.PrivateKey, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: clientTimeout}
	}
	pub, _ := key.Public().(ed25519.PublicKey)
	return &Client{base: strings.TrimRight(baseURL, "/"), key: key, pub: pub, hc: hc, now: time.Now}
}

// RefusalError is the relay's own refusal of a request: it never reached Apple.
type RefusalError struct {
	Status int // the relay's HTTP status
	Refusal
	RetryAfter time.Duration // from Retry-After, on 429; 0: none given
}

func (e *RefusalError) Error() string {
	code := e.Refusal.Error
	if code == "" {
		code = http.StatusText(e.Status)
	}
	if e.Words == "" {
		return fmt.Sprintf("push relay: %d %s", e.Status, code)
	}
	return fmt.Sprintf("push relay: %d %s: %s", e.Status, code, e.Words)
}

// Send sends one push through the relay. A 200 is Apple's answer, whatever it was; any other status is a
// *RefusalError; a transport error comes back as it is.
func (c *Client) Send(ctx context.Context, req SendRequest) (Answer, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Answer{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+SendPath, bytes.NewReader(body))
	if err != nil {
		return Answer{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", Authorization(c.pub, c.sign, http.MethodPost, SendPath, body, c.now()))
	var a Answer
	return a, c.do(hreq, &a)
}

// Info asks the relay for its version and topics.
func (c *Client) Info(ctx context.Context) (Info, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+InfoPath, http.NoBody)
	if err != nil {
		return Info{}, err
	}
	var info Info
	return info, c.do(hreq, &info)
}

func (c *Client) sign(m []byte) []byte { return ed25519.Sign(c.key, m) }

// do makes the request and reads a 200 into out, or anything else into a *RefusalError.
func (c *Client) do(hreq *http.Request, out any) error {
	resp, err := c.hc.Do(hreq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("push relay: the answer is not JSON: %w", err)
		}
		return nil
	}
	refusal := &RefusalError{Status: resp.StatusCode}
	_ = json.Unmarshal(raw, &refusal.Refusal) // a proxy's page in its place leaves the status alone
	if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
		refusal.RetryAfter = time.Duration(s) * time.Second
	}
	return refusal
}

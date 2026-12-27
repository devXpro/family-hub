// Package fcm sends data messages to Firebase Cloud Messaging's HTTP v1 API: a POST to
// /v1/projects/<project>/messages:send on fcm.googleapis.com, authorized with an OAuth 2.0 access token that the relay
// gets for the Firebase project's service account (a JWT signed with the account's RSA key, exchanged at Google's
// token endpoint). It is the push relay's only way to Android phones (docs/PUSH.md, "The relay").
//
// A device's registration token is in the request's body: no error this package returns holds it, and no caller may
// log it.
package fcm

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/pushrelay/secretfile"
)

// Google's endpoints and the one scope the relay asks for.
const (
	BaseURL  = "https://fcm.googleapis.com"
	TokenURL = "https://oauth2.googleapis.com/token" //nolint:gosec // G101: Google's token endpoint, no credential
	Scope    = "https://www.googleapis.com/auth/firebase.messaging"
)

const (
	// Timeout bounds one request to Google, the token exchange's and the message's each.
	Timeout = 10 * time.Second

	// RetryWithin is how soon a request that failed in the connection itself is tried once more, on a new connection.
	RetryWithin = 2 * time.Second

	// SendWithin bounds one Send, every token exchange and attempt in it, the wait for another send's token exchange
	// too: below the hub's 15 s for one FCM push, so a push the hub gave up on is not still on its way.
	SendWithin = 12 * time.Second

	// MaxTTL is FCM's longest time to live: four weeks.
	MaxTTL = 28 * 24 * time.Hour

	// assertionLife is the life of the signed assertion; Google takes at most an hour.
	assertionLife = time.Hour

	// assertionBackdate is how far before now an assertion says it was issued, so that a relay whose clock runs a
	// little ahead of Google's is not read as a refused key; it expires assertionLife after that.
	assertionBackdate = time.Minute

	// refusedFirst and refusedMax bound how long a refusal of the token endpoint is remembered: each refusal after
	// the first in a row holds token requests back twice as long as the one before, from refusedFirst up to
	// refusedMax. Meanwhile every message gets that refusal at once, so a refused key costs Google a request per
	// refusedMax at most, not one per push.
	refusedFirst = 30 * time.Second
	refusedMax   = 5 * time.Minute

	// tokenMargin: an access token is used until this long before it expires, and then a new one is fetched.
	tokenMargin = 5 * time.Minute

	// maxCredentials bounds a service account file: Google's JSON is about 2.4 KiB.
	maxCredentials = 16 << 10

	// minRSABits is the smallest service account key taken; Google makes 2048-bit keys.
	minRSABits = 2048

	// maxAnswer bounds what the relay reads of Google's answers.
	maxAnswer = 16 << 10
)

// projectID is the shape of a Google Cloud project id.
var projectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// Credentials are a Firebase project's service account: what the relay signs its token requests with.
type Credentials struct {
	ProjectID   string
	ClientEmail string
	KeyID       string // the key's id, the assertion's kid; "" leaves it out
	Key         *rsa.PrivateKey
}

// serviceAccount is the JSON key file Google hands out for a service account.
type serviceAccount struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
}

// LoadCredentials reads a service account's JSON key file (Firebase console → Project settings → Service accounts →
// Generate new private key). The file has the checks of an APNs key (secretfile.Read): a regular file of the process's
// own user, mode 0400 or 0600. It must be a service account of a project, with an RSA key of 2048 bits or more. What
// an error says is about the file, never what is in it.
func LoadCredentials(path string) (Credentials, error) {
	raw, err := secretfile.Read(path, maxCredentials)
	if err != nil {
		return Credentials{}, fmt.Errorf("fcm: %w", err)
	}
	if len(raw) > maxCredentials {
		return Credentials{}, fmt.Errorf("fcm: the key file %s is over %d KiB: not a service account key", path,
			maxCredentials>>10)
	}
	var sa serviceAccount
	if json.Unmarshal(raw, &sa) != nil {
		return Credentials{}, fmt.Errorf("fcm: the key file %s is not JSON", path)
	}
	switch {
	case sa.Type != "service_account":
		return Credentials{}, fmt.Errorf("fcm: the key file %s is not a service account key", path)
	case !projectID.MatchString(sa.ProjectID):
		return Credentials{}, fmt.Errorf("fcm: the key file %s names no project id", path)
	case !strings.Contains(sa.ClientEmail, "@") || len(sa.ClientEmail) > 254:
		return Credentials{}, fmt.Errorf("fcm: the key file %s names no service account e-mail", path)
	case len(sa.PrivateKeyID) > 128 || strings.ContainsFunc(sa.PrivateKeyID, func(r rune) bool { return r < 0x21 || r > 0x7e }):
		return Credentials{}, fmt.Errorf("fcm: the key file %s has a key id that is not one", path)
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return Credentials{}, fmt.Errorf("fcm: the private key in %s is not PEM", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return Credentials{}, fmt.Errorf("fcm: the private key in %s is not a PKCS#8 private key", path)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok || key.N.BitLen() < minRSABits {
		return Credentials{}, fmt.Errorf("fcm: the private key in %s is not an RSA key of %d bits or more", path,
			minRSABits)
	}
	return Credentials{ProjectID: sa.ProjectID, ClientEmail: sa.ClientEmail, KeyID: sa.PrivateKeyID, Key: key}, nil
}

// assertion is the signed JWT the relay exchanges for an access token: header {alg RS256, typ JWT, kid}, claims {iss
// the account, scope, aud the token endpoint, iat assertionBackdate before now, exp assertionLife after iat}.
func assertion(c Credentials, aud string, now time.Time) (string, error) {
	h := map[string]string{"alg": "RS256", "typ": "JWT"}
	if c.KeyID != "" {
		h["kid"] = c.KeyID
	}
	header, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": c.ClientEmail, "scope": Scope, "aud": aud,
		"iat": now.Add(-assertionBackdate).Unix(), "exp": now.Add(assertionLife - assertionBackdate).Unix()})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.Key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// NewHTTPClient is the HTTP client for Google: HTTP/2 over TLS where Google offers it, with a connection that is
// closed when it idles for long.
func NewHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2:   true,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        4,
	}}
}

// Request is one data message to one app install.
type Request struct {
	Token    string            // the registration token: in the body, and never in a log
	Package  string            // android.restricted_package_name: FCM delivers only to an install of this app
	Priority int               // 10 is android.priority high, 5 normal
	TTL      time.Duration     // android.ttl, whole seconds, at most MaxTTL; 0: delivered at once or never
	Data     map[string]string // the data payload: the hub's r and s
}

// message is the body of messages:send.
type message struct {
	Message struct {
		Token   string            `json:"token"`
		Data    map[string]string `json:"data"`
		Android struct {
			Priority              string `json:"priority"`
			TTL                   string `json:"ttl"`
			RestrictedPackageName string `json:"restricted_package_name"`
		} `json:"android"`
	} `json:"message"`
}

// Client sends messages to FCM for one service account. It is safe for concurrent use.
type Client struct {
	// BaseURL is FCM's; New sets BaseURL.
	BaseURL string
	// TokenURL is Google's token endpoint; New sets TokenURL.
	TokenURL string
	// HTTP is the client the requests go through; New sets NewHTTPClient's.
	HTTP *http.Client
	// Now is the clock assertions are signed by, and a refusal is remembered by; New sets time.Now.
	Now func() time.Time
	// RetryWithin is how soon a failed connection is tried once more; New sets RetryWithin.
	RetryWithin time.Duration

	creds Credentials
	sem   chan struct{} // held while the access token is read or fetched

	mu     sync.Mutex
	access string    // the access token in use
	until  time.Time // when to fetch a new one

	// The token endpoint's last refusal in a row, under sem: refusals counts them (0: none since the last token),
	// refusal is the Result the messages get until refusedUntil.
	refusals     int
	refusal      Result
	refusedUntil time.Time
}

// New makes a Client for Google's endpoints. It connects to nobody until the first push.
func New(c Credentials) *Client {
	return &Client{BaseURL: BaseURL, TokenURL: TokenURL, HTTP: NewHTTPClient(), Now: time.Now,
		RetryWithin: RetryWithin, creds: c, sem: make(chan struct{}, 1)}
}

// ProjectID is the Firebase project the client sends for.
func (c *Client) ProjectID() string { return c.creds.ProjectID }

// Result is what one message came to.
type Result struct {
	Status int           // FCM's HTTP status; 0 when nothing came back
	Reason string        // FCM's error code ("UNREGISTERED"), else Google's status ("PERMISSION_DENIED"), when given
	Err    error         // nothing came back; it never holds the token
	Took   time.Duration // real time, from the first request to the last answer or failure
	// refused: Google's token endpoint refused the relay's assertion, so no message can go.
	refused bool
}

// KeyRefused reports whether Google refuses the relay's service account for every message, so that none can go until
// the relay's operator puts it right: the token endpoint refused the signed assertion (a deleted or disabled key, a
// wrong clock), FCM answered 401 to a freshly fetched access token, or 403 PERMISSION_DENIED (the account may not send
// for the project). A 403 about one token (SENDER_ID_MISMATCH) is an answer, not this.
func (r Result) KeyRefused() bool {
	return r.refused || r.Status == http.StatusUnauthorized ||
		r.Status == http.StatusForbidden && r.Reason == "PERMISSION_DENIED"
}

// Send sends one message. A request that fails in the connection itself within RetryWithin is made once more on a new
// connection; a 401 forgets the access token and sends the message once more with a new one.
func (c *Client) Send(ctx context.Context, req Request) Result {
	ctx, cancel := context.WithTimeout(ctx, SendWithin)
	defer cancel()
	start := time.Now()
	res, connFailed := c.attempt(ctx, req)
	if connFailed && ctx.Err() == nil && time.Since(start) < c.RetryWithin {
		c.HTTP.CloseIdleConnections()
		res, connFailed = c.attempt(ctx, req)
	}
	if !connFailed && !res.refused && res.Status == http.StatusUnauthorized && ctx.Err() == nil {
		res, _ = c.attempt(ctx, req) // attempt has forgotten the access token: this one goes with a new one
	}
	res.Took = time.Since(start)
	return res
}

// attempt makes one request to FCM, with an access token fetched first when there is none. connFailed says that the
// message's request was made and failed in the connection itself.
func (c *Client) attempt(ctx context.Context, req Request) (res Result, connFailed bool) {
	access, res := c.accessToken(ctx)
	if access == "" {
		return res, false
	}
	var m message
	m.Message.Token, m.Message.Data = req.Token, req.Data
	m.Message.Android.Priority = "normal"
	if req.Priority == 10 {
		m.Message.Android.Priority = "high"
	}
	m.Message.Android.TTL = strconv.FormatInt(int64(min(max(req.TTL, 0), MaxTTL)/time.Second), 10) + "s"
	m.Message.Android.RestrictedPackageName = req.Package
	body, err := json.Marshal(m)
	if err != nil {
		return Result{Err: err}, false
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	endpoint := c.BaseURL + "/v1/projects/" + c.creds.ProjectID + "/messages:send"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{Err: cause(err)}, false
	}
	hreq.Header.Set("Authorization", "Bearer "+access)
	hreq.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return Result{Err: cause(err)}, true
	}
	defer func() { _ = resp.Body.Close() }()
	res = Result{Status: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
		res.Reason = reasonOf(raw)
	}
	if res.Status == http.StatusUnauthorized {
		c.forget(access)
	}
	return res, false
}

// reasonOf is the error code of an FCM error body: the FcmError detail's errorCode ("UNREGISTERED"), else the
// google.rpc.Status's status ("PERMISSION_DENIED"), else "".
func reasonOf(raw []byte) string {
	var body struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Type      string `json:"@type"`
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	for _, d := range body.Error.Details {
		if d.Type == "type.googleapis.com/google.firebase.fcm.v1.FcmError" && reasonPattern.MatchString(d.ErrorCode) {
			return d.ErrorCode
		}
	}
	if reasonPattern.MatchString(body.Error.Status) {
		return body.Error.Status
	}
	return ""
}

// accessToken is the access token in use, or a new one from the token endpoint. Without one, the Result says why:
// refused when Google refused the assertion, Err when it could not be asked.
func (c *Client) accessToken(ctx context.Context) (string, Result) {
	// One exchange at a time (the others wait for its token), and a waiter gives up with its own deadline.
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return "", Result{Err: fmt.Errorf("fcm: waiting for an access token: %w", ctx.Err())}
	}
	defer func() { <-c.sem }()
	now := c.Now()
	c.mu.Lock()
	access, until := c.access, c.until
	c.mu.Unlock()
	if access != "" && now.Before(until) {
		return access, Result{}
	}
	if now.Before(c.refusedUntil) {
		return "", c.refusal // Google refused the key a moment ago: not asked again yet
	}
	jwt, err := assertion(c.creds, c.TokenURL, now)
	if err != nil {
		return "", Result{Err: fmt.Errorf("fcm: signing the assertion: %w", err)}
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt}}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", Result{Err: cause(err)}
	}
	hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return "", Result{Err: fmt.Errorf("fcm: the token endpoint: %w", cause(err))}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(raw, &tok)
	switch {
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized ||
		resp.StatusCode == http.StatusForbidden:
		return "", c.refused(Result{Status: resp.StatusCode, Reason: cleanReason(tok.Error), refused: true}, now)
	case resp.StatusCode != http.StatusOK:
		return "", Result{Err: fmt.Errorf("fcm: the token endpoint answered %d", resp.StatusCode)}
	case tok.AccessToken == "" || tok.ExpiresIn <= 0:
		return "", Result{Err: errors.New("fcm: the token endpoint's answer holds no access token")}
	}
	life := time.Duration(tok.ExpiresIn) * time.Second
	if life > 2*tokenMargin {
		life -= tokenMargin
	} else {
		life /= 2
	}
	c.mu.Lock()
	c.access, c.until = tok.AccessToken, now.Add(life)
	c.mu.Unlock()
	c.refusals, c.refusal, c.refusedUntil = 0, Result{}, time.Time{}
	return tok.AccessToken, Result{}
}

// refused remembers the token endpoint's refusal res at now, under sem, and returns it. A first refusal is not held:
// the next message asks again, so a refusal that Google takes back at once costs one message. From the second in a
// row on, the messages get res without asking until refusedFirst, then twice as long each time up to refusedMax, has
// passed.
func (c *Client) refused(res Result, now time.Time) Result {
	c.refusals++
	c.refusal = res
	if c.refusals > 1 {
		hold := refusedFirst << min(c.refusals-2, 10)
		c.refusedUntil = now.Add(min(hold, refusedMax))
	}
	return res
}

// forget drops the access token old, so that the next message fetches a new one; a newer one stays.
func (c *Client) forget(old string) {
	c.mu.Lock()
	if c.access == old {
		c.access = ""
	}
	c.mu.Unlock()
}

// reasonPattern is what a reason of Google's may hold in a log line.
var reasonPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// cleanReason is an OAuth error code fit for a log line ("invalid_grant"), else "token_refused".
func cleanReason(s string) string {
	if reasonPattern.MatchString(s) {
		return s
	}
	return "token_refused"
}

// cause strips the request from an error of the HTTP client: its text holds the URL.
func cause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

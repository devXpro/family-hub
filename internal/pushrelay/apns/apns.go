// Package apns sends pushes to Apple's push service: HTTP/2 to api.push.apple.com (or api.sandbox.push.apple.com for
// a development build), a POST to /3/device/<token>, authenticated with an ES256 provider token signed by the
// developer team's .p8 key. It is the push relay's only way to Apple (docs/PUSH.md, "The relay").
//
// A device's token is in the request's path: no error this package returns holds it, and no caller may log it.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Apple's hosts, by environment.
const (
	ProductionHost = "https://api.push.apple.com"
	SandboxHost    = "https://api.sandbox.push.apple.com"
)

const (
	// jwtLife is how long a provider token is used: Apple wants one kept between 20 and 60 minutes, and answers a new
	// one made more often than every 20 with 429 TooManyProviderTokenUpdates.
	jwtLife = 50 * time.Minute

	// Timeout bounds one request to Apple. A push that takes longer is a call that rings late.
	Timeout = 10 * time.Second

	// RetryWithin is how soon a request that failed in the connection itself is tried once more, on a new connection.
	// A connection that took longer to fail is not tried again: the push would be late.
	RetryWithin = 2 * time.Second

	// maxKeyFile bounds an APNs key file: a .p8 is a few hundred bytes.
	maxKeyFile = 8 << 10

	// expiredToken is Apple's reason for a provider token it takes for expired (or signed by a clock far off).
	expiredToken = "ExpiredProviderToken"
)

// tenChars is the shape of an Apple team id and of an APNs key id.
var tenChars = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// ValidID reports whether id has the shape of an APNs key id or of a team id: ten capital letters and digits.
func ValidID(id string) bool { return tenChars.MatchString(id) }

// LoadKey reads an APNs authentication key: the .p8 file the developer portal gives once, a PKCS#8 PEM that holds an
// ECDSA P-256 key. It must be a regular file of the process's own user that nobody else may read or write, and that
// is not executable (0400 or 0600). What an error says is about the file, never what is in it.
func LoadKey(path string) (*ecdsa.PrivateKey, error) {
	// O_NONBLOCK: a FIFO in its place fails the check below instead of hanging the open.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the operator names the key file
	if err != nil {
		return nil, fmt.Errorf("apns: the key file: %w", err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("apns: the key file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("apns: the key file %s is not a regular file", path)
	}
	if perm := fi.Mode().Perm(); perm&0o177 != 0 {
		return nil, fmt.Errorf("apns: the key file %s has mode %04o and it is a secret: chmod 400 %s", path, perm, path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int64(st.Uid) != int64(os.Geteuid()) {
		return nil, fmt.Errorf("apns: the key file %s belongs to uid %d, not to this process's user (uid %d)", path,
			st.Uid, os.Geteuid())
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxKeyFile+1))
	if err != nil {
		return nil, fmt.Errorf("apns: the key file: %w", err)
	}
	if len(raw) > maxKeyFile {
		return nil, fmt.Errorf("apns: the key file %s is over %d KiB: not a .p8 key", path, maxKeyFile>>10)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("apns: the key file %s is not PEM", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apns: the key file %s is not a PKCS#8 private key", path)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("apns: the key file %s is not an ECDSA P-256 key", path)
	}
	return key, nil
}

// signJWT makes the provider token: header {alg ES256, kid}, claims {iss the team, iat now}, and the signature as the
// raw r and s of ES256, 32 bytes each.
func signJWT(key *ecdsa.PrivateKey, keyID, teamID string, now time.Time) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": keyID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": teamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	der, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	var rs struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &rs); err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	rs.R.FillBytes(raw[:32])
	rs.S.FillBytes(raw[32:])
	return signing + "." + enc.EncodeToString(raw), nil
}

// NewHTTPClient is the HTTP client for Apple: HTTP/2 over TLS, with a connection that is closed when it idles for
// long, so that a push does not meet one the network dropped meanwhile.
func NewHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2:   true,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        4,
	}}
}

// Request is one push.
type Request struct {
	Token      string // the device's token, lowercase hex: it goes in the path, and never in a log
	Env        string // "production" or "sandbox": which of Client.Hosts it goes to
	PushType   string // apns-push-type: "alert" or "voip"
	Topic      string // apns-topic: the app's bundle id, with ".voip" for a VoIP push
	Priority   int    // apns-priority: 10 is at once, 5 when convenient
	Expiration int64  // apns-expiration, Unix seconds; 0: delivered at once or never
	CollapseID string // apns-collapse-id; "": none
	ID         string // apns-id, a UUID; "": Apple makes one
	Body       []byte // the payload, a JSON object
}

// Client sends pushes to Apple under one key. It is safe for concurrent use.
type Client struct {
	// Hosts is the base URL of each environment, "production" and "sandbox"; New sets Apple's.
	Hosts map[string]string
	// HTTP is the client the requests go through; New sets NewHTTPClient's.
	HTTP *http.Client
	// Now is the clock the provider token is signed by; New sets time.Now.
	Now func() time.Time
	// RetryWithin is how soon a failed connection is tried once more; New sets RetryWithin.
	RetryWithin time.Duration

	key    *ecdsa.PrivateKey
	keyID  string
	teamID string

	mu     sync.Mutex
	token  string    // the provider token in use
	madeAt time.Time // when it was signed
}

// New makes a Client for Apple's hosts. It connects to nobody until the first push.
func New(key *ecdsa.PrivateKey, keyID, teamID string) *Client {
	return &Client{Hosts: map[string]string{"production": ProductionHost, "sandbox": SandboxHost}, HTTP: NewHTTPClient(),
		Now: time.Now, RetryWithin: RetryWithin, key: key, keyID: keyID, teamID: teamID}
}

// bearer is the provider token: the one signed less than jwtLife ago, else a new one.
func (c *Client) bearer() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Now()
	if age := now.Sub(c.madeAt); c.token != "" && age >= 0 && age < jwtLife {
		return c.token, nil
	}
	token, err := signJWT(c.key, c.keyID, c.teamID, now)
	if err != nil {
		return "", fmt.Errorf("apns: signing the provider token: %w", err)
	}
	c.token, c.madeAt = token, now
	return token, nil
}

// forget drops the provider token old, so that the next push signs a new one; a newer one stays.
func (c *Client) forget(old string) {
	c.mu.Lock()
	if c.token == old {
		c.token = ""
	}
	c.mu.Unlock()
}

// Result is what one push came to.
type Result struct {
	Status int           // Apple's HTTP status; 0 when nothing came back
	Reason string        // Apple's word for what is wrong ("BadDeviceToken"), when it gave one
	APNsID string        // the id Apple knows the push by
	Err    error         // nothing came back; it never holds the token
	Took   time.Duration // real time, from the first request to the last answer or failure
}

// Send makes one push. A request that fails in the connection itself within RetryWithin is made once more on a new
// connection; an answer that the provider token expired makes a new one and sends the push once more with it.
func (c *Client) Send(ctx context.Context, req Request) Result {
	start := time.Now()
	res, connFailed := c.attempt(ctx, req)
	if connFailed && ctx.Err() == nil && time.Since(start) < c.RetryWithin {
		c.HTTP.CloseIdleConnections()
		res, _ = c.attempt(ctx, req)
	}
	if res.Status == http.StatusForbidden && res.Reason == expiredToken && ctx.Err() == nil {
		res, _ = c.attempt(ctx, req) // attempt has forgotten the expired token: this one goes with a new one
	}
	res.Took = time.Since(start)
	return res
}

// attempt makes one request to Apple. connFailed says that the request was made and failed in the connection itself
// (a refused or reset connection, one the network dropped): the one failure worth a try on a new connection.
func (c *Client) attempt(ctx context.Context, req Request) (res Result, connFailed bool) {
	host, ok := c.Hosts[req.Env]
	if !ok {
		return Result{Err: fmt.Errorf("apns: no host for the environment %q", req.Env)}, false
	}
	bearer, err := c.bearer()
	if err != nil {
		return Result{Err: err}, false
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+req.Token, bytes.NewReader(req.Body))
	if err != nil {
		return Result{Err: cause(err)}, false
	}
	hreq.Header.Set("authorization", "bearer "+bearer)
	hreq.Header.Set("content-type", "application/json")
	hreq.Header.Set("apns-push-type", req.PushType)
	hreq.Header.Set("apns-topic", req.Topic)
	hreq.Header.Set("apns-priority", strconv.Itoa(req.Priority))
	hreq.Header.Set("apns-expiration", strconv.FormatInt(req.Expiration, 10))
	if req.ID != "" {
		hreq.Header.Set("apns-id", req.ID)
	}
	if req.CollapseID != "" {
		hreq.Header.Set("apns-collapse-id", req.CollapseID)
	}
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return Result{Err: cause(err)}, true
	}
	defer func() { _ = resp.Body.Close() }()
	res = Result{Status: resp.StatusCode, APNsID: resp.Header.Get("apns-id")}
	if raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096)); err == nil && len(raw) > 0 {
		var failure struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(raw, &failure) == nil {
			res.Reason = failure.Reason
		}
	}
	if res.Status == http.StatusForbidden && res.Reason == expiredToken {
		c.forget(bearer)
	}
	return res, false
}

// cause strips the request from an error of the HTTP client: its text holds the URL, and the URL holds the device's
// token, which no log may hold.
func cause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// KeyRefused reports whether a 403 from Apple says that it refuses the key itself for every push (the key, its id or
// its team), so that no push can go until the relay's operator puts it right. ExpiredProviderToken counts too: Send
// returns it only after a freshly made token was refused as well, which means the relay's clock is wrong. A refusal of
// the key's environment is EnvRefused, not this.
func (r Result) KeyRefused() bool {
	if r.Status != http.StatusForbidden {
		return false
	}
	switch r.Reason {
	case "InvalidProviderToken", "MissingProviderToken", "BadCertificate", expiredToken:
		return true
	}
	return false
}

// EnvRefused reports whether a 403 from Apple says that the key does not serve the push's environment (a key for
// production only, and a push to the sandbox): only pushes to that environment fail, the key itself is fine.
func (r Result) EnvRefused() bool {
	return r.Status == http.StatusForbidden &&
		(r.Reason == "BadEnvironmentKeyIdInToken" || r.Reason == "BadCertificateEnvironment")
}

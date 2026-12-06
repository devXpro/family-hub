// Package deployclient is the hub's core.Deployer: it calls the deployer's API over the unix socket and signs
// every request with the hub's deploy key.
//
// The token in X-Hub-Deploy is an EdDSA JWT with aud "deployer", iat and exp 60 s apart, a random jti, and the
// request's method (htm), target (htu: path and raw query) and body hash (bh: base64url of sha256), so a captured
// token is good for that one request only, once.
package deployclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/identity"
)

// Timeouts of a call when its context has none closer.
const (
	DefaultTimeout = 30 * time.Second
	PlanTimeout    = 6 * time.Minute // a plan clones the repo
	ReleaseTimeout = time.Minute     // a release check may read the repo; the deployer gives that 45 s
	tokenLifetime  = 60 * time.Second
	maxResponse    = 8 << 20
)

// Config of the client.
type Config struct {
	Socket string // the deployer's socket; deployapi.DefaultSocket in the stack
}

// Client calls the deployer.
type Client struct {
	hc  *http.Client
	key ed25519.PrivateKey
	kid string
	now func() time.Time
}

var _ core.Deployer = (*Client)(nil)

// New returns a Client for the socket that signs with key, naming it kid.
func New(socket string, key ed25519.PrivateKey, kid string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}
	return &Client{hc: &http.Client{Transport: tr}, key: key, kid: kid, now: time.Now}
}

// Module provides core.Deployer from a Config and the hub's identity.DeployKey.
var Module = fx.Module("deployclient", fx.Provide(fx.Annotate(
	func(cfg Config, k identity.DeployKey) *Client { return New(cfg.Socket, k.Private, k.KID) },
	fx.As(new(core.Deployer)),
)))

// Error is a non-2xx answer of the deployer. It unwraps to core.ErrNotFound, ErrConflict or ErrForbidden for 404,
// 409 and 403.
type Error struct {
	Status  int
	Code    string // deployapi.Error.Error, e.g. "invalid"
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("deployer: %d %s: %s", e.Status, e.Code, e.Message)
}

// Unwrap maps the status to the core errors.
func (e *Error) Unwrap() error {
	switch e.Status {
	case http.StatusNotFound:
		return core.ErrNotFound
	case http.StatusConflict:
		return core.ErrConflict
	case http.StatusForbidden:
		return core.ErrForbidden
	}
	return nil
}

// Modules lists the deployed modules.
func (c *Client) Modules(ctx context.Context) ([]deployapi.ModuleInfo, error) {
	var out []deployapi.ModuleInfo
	return out, c.do(ctx, http.MethodGet, "/v1/modules", nil, &out, DefaultTimeout)
}

// Module returns one module, or an error that is core.ErrNotFound.
func (c *Client) Module(ctx context.Context, id core.ModuleID) (deployapi.ModuleInfo, error) {
	var out deployapi.ModuleInfo
	return out, c.do(ctx, http.MethodGet, modulePath(id, ""), nil, &out, DefaultTimeout)
}

// Release asks whether a module has an update: the latest release of its repo against what runs. refresh
// reads the repo again instead of taking the deployer's read of the last minute.
func (c *Client) Release(ctx context.Context, id core.ModuleID, refresh bool) (deployapi.Release, error) {
	target := modulePath(id, "/release")
	if refresh {
		target += "?refresh=1"
	}
	var out deployapi.Release
	return out, c.do(ctx, http.MethodGet, target, nil, &out, ReleaseTimeout)
}

// Plan resolves a ref and checks the module there without building it.
func (c *Client) Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	var out deployapi.PlanResponse
	return out, c.do(ctx, http.MethodPost, "/v1/plan", req, &out, PlanTimeout)
}

// Deploy starts a deploy job.
func (c *Client) Deploy(ctx context.Context, id core.ModuleID, req deployapi.DeployRequest) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodPost, modulePath(id, "/deploy"), req, &out, DefaultTimeout)
}

// Rollback starts a rollback job.
func (c *Client) Rollback(ctx context.Context, id core.ModuleID) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodPost, modulePath(id, "/rollback"), nil, &out, DefaultTimeout)
}

// Start starts a start job.
func (c *Client) Start(ctx context.Context, id core.ModuleID) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodPost, modulePath(id, "/start"), nil, &out, DefaultTimeout)
}

// Stop starts a stop job.
func (c *Client) Stop(ctx context.Context, id core.ModuleID) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodPost, modulePath(id, "/stop"), nil, &out, DefaultTimeout)
}

// Remove starts a remove job; wipeData also deletes the module's data and secrets.
func (c *Client) Remove(ctx context.Context, id core.ModuleID, wipeData bool) (deployapi.Job, error) {
	data := "keep"
	if wipeData {
		data = "wipe"
	}
	var out deployapi.Job
	return out, c.do(ctx, http.MethodDelete, modulePath(id, "")+"?data="+data, nil, &out, DefaultTimeout)
}

// SetSecrets sets or replaces manifest secrets of a deployed module.
func (c *Client) SetSecrets(ctx context.Context, id core.ModuleID, values map[string]string) error {
	return c.do(ctx, http.MethodPut, modulePath(id, "/secrets"), deployapi.SecretsRequest{Values: values}, nil, DefaultTimeout)
}

// Job returns a job.
func (c *Client) Job(ctx context.Context, id string) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil, &out, DefaultTimeout)
}

// Allowlist returns the deployer's repo patterns.
func (c *Client) Allowlist(ctx context.Context) ([]string, error) {
	var out deployapi.Allowlist
	if err := c.do(ctx, http.MethodGet, "/v1/allowlist", nil, &out, DefaultTimeout); err != nil {
		return nil, err
	}
	return out.Patterns, nil
}

func modulePath(id core.ModuleID, suffix string) string {
	return "/v1/modules/" + url.PathEscape(string(id)) + suffix
}

// do sends one signed request; in, when set, is the JSON body, and out receives the JSON answer.
func (c *Client) do(ctx context.Context, method, target string, in, out any, timeout time.Duration) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://deployer"+target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	token, err := c.sign(method, req.URL.RequestURI(), body)
	if err != nil {
		return err
	}
	req.Header.Set(deployapi.AuthHeader, token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("deployer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("deployer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e deployapi.Error
		_ = json.Unmarshal(data, &e)
		return &Error{Status: resp.StatusCode, Code: e.Error, Message: e.Message}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("deployer: the answer: %w", err)
	}
	return nil
}

type claims struct {
	jwt.RegisteredClaims
	Method   string `json:"htm"`
	Target   string `json:"htu"`
	BodyHash string `json:"bh"`
}

// sign makes the X-Hub-Deploy token for one request.
func (c *Client) sign(method, target string, body []byte) (string, error) {
	now := c.now()
	jti := make([]byte, 16)
	_, _ = rand.Read(jti) // crypto/rand.Read never fails since Go 1.24
	sum := sha256.Sum256(body)
	t := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{deployapi.Audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(tokenLifetime)),
			ID:        base64.RawURLEncoding.EncodeToString(jti),
		},
		Method:   method,
		Target:   target,
		BodyHash: base64.RawURLEncoding.EncodeToString(sum[:]),
	})
	t.Header["kid"] = c.kid
	return t.SignedString(c.key)
}

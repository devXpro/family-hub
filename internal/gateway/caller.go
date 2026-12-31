package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// CallerOptions bound the hub's own calls. The zero value is the production setting.
type CallerOptions struct {
	StatusTimeout time.Duration // GET status and GET setup; 0 means 10 s
	SetupTimeout  time.Duration // PUT setup, which may try the credentials on a portal; 0 means 90 s
	DeleteTimeout time.Duration // DELETE account and DELETE person; 0 means 130 s, as a module has 120 s (§5.3)
}

func (o CallerOptions) withDefaults() CallerOptions {
	if o.StatusTimeout <= 0 {
		o.StatusTimeout = 10 * time.Second
	}
	if o.SetupTimeout <= 0 {
		o.SetupTimeout = 90 * time.Second
	}
	if o.DeleteTimeout <= 0 {
		o.DeleteTimeout = 130 * time.Second
	}
	return o
}

// maxAnswerBytes caps the JSON answer of a status or setup call.
const maxAnswerBytes = 64 << 10

// ErrUpstream marks a failed module call: no answer, a status other than 2xx, or an answer that is not the
// contract's JSON. errors.As with *UpstreamError gives the module and its status.
var ErrUpstream = errors.New("module call failed")

// UpstreamError is a failed module call.
type UpstreamError struct {
	Module core.ModuleID
	Status int   // the module's HTTP status; 0 when there was no usable answer
	Err    error // the cause, if any
}

func (e *UpstreamError) Error() string {
	msg := "module " + string(e.Module) + ": call failed"
	if e.Status != 0 {
		msg += fmt.Sprintf(" with status %d", e.Status)
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

// Is makes errors.Is(err, ErrUpstream) hold.
func (e *UpstreamError) Is(target error) bool { return target == ErrUpstream }

// Unwrap returns the cause.
func (e *UpstreamError) Unwrap() error { return e.Err }

// Caller makes the hub's own calls to a module for one account (core.ModuleCaller): status, setup and delete,
// signed like the gateway's with clt=hub and the scope of the endpoint. It does not check whether the module is on
// for the account; the caller of Caller decides that (an account is erased from every module, on or off).
// Setup values are never logged.
type Caller struct {
	modules core.ModuleRegistry
	mint    minter
	client  *proxyClient
	log     *zap.Logger
	opts    CallerOptions
}

var _ core.ModuleCaller = (*Caller)(nil)

// NewCaller returns a Caller over d's Site, Signer, Modules, Log and Now.
func NewCaller(d Deps, o CallerOptions) *Caller {
	d = d.withDefaults()
	return &Caller{
		modules: d.Modules,
		mint:    newMinter(d),
		client:  newProxyClient(0), // the context bounds every call
		log:     d.Log,
		opts:    o.withDefaults(),
	}
}

// Close drops the idle connections to the modules.
func (c *Caller) Close() { c.client.close() }

// Status implements core.ModuleCaller: GET /hub/v1/status for the viewer's account.
func (c *Caller) Status(ctx context.Context, m core.ModuleID, v core.Viewer) (contract.Status, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.Status{}, err
	}
	var out contract.Status
	if err := c.call(ctx, m, who, contract.ScopeStatus, http.MethodGet, contract.PathStatus, nil,
		c.opts.StatusTimeout, &out); err != nil {
		return contract.Status{}, err
	}
	return out, nil
}

// HubStatus implements core.ModuleCaller: GET /hub/v1/status for account a, made by the hub itself (the admin
// alerts' background check). The token carries the account's owner as sub and no name or role. Only configured and
// healthy come back: the module's detail is dropped here, so it is never stored, logged or shown.
func (c *Caller) HubStatus(ctx context.Context, m core.ModuleID, a core.AccountID, owner core.PersonID) (contract.Status,
	error) {
	if a == "" || owner == "" {
		return contract.Status{}, errors.New("gateway: a hub status call needs the account and its owner")
	}
	var out contract.Status
	// Debug: the alerts watcher makes this call every minute for every account.
	if err := c.callAt(ctx, zapcore.DebugLevel, m, subject{person: owner, account: a}, contract.ScopeStatus,
		http.MethodGet, contract.PathStatus, nil, c.opts.StatusTimeout, &out); err != nil {
		return contract.Status{}, err
	}
	return contract.Status{Configured: out.Configured, Healthy: out.Healthy}, nil
}

// GetSetup implements core.ModuleCaller: GET /hub/v1/setup, which fields of the viewer's account are set.
func (c *Caller) GetSetup(ctx context.Context, m core.ModuleID, v core.Viewer) (contract.SetupState, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.SetupState{}, err
	}
	var out contract.SetupState
	// Debug: an open setup sheet with a waiting step reads it every contract.SetupWaitSeconds.
	if err := c.callAt(ctx, zapcore.DebugLevel, m, who, contract.ScopeSetup, http.MethodGet, contract.PathSetup, nil,
		c.opts.StatusTimeout, &out); err != nil {
		return contract.SetupState{}, err
	}
	return out, nil
}

// PutSetup implements core.ModuleCaller: PUT /hub/v1/setup with values for the viewer's account.
func (c *Caller) PutSetup(ctx context.Context, m core.ModuleID, v core.Viewer,
	values map[string]string) (contract.SetupState, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.SetupState{}, err
	}
	if values == nil {
		values = map[string]string{}
	}
	body, err := json.Marshal(contract.SetupRequest{Values: values})
	if err != nil {
		return contract.SetupState{}, fmt.Errorf("gateway: encode the setup: %w", err)
	}
	var out contract.SetupState
	if err := c.call(ctx, m, who, contract.ScopeSetup, http.MethodPut, contract.PathSetup, body,
		c.opts.SetupTimeout, &out); err != nil {
		return contract.SetupState{}, err
	}
	return out, nil
}

// DeleteAccount implements core.ModuleCaller: DELETE /hub/v1/account for account a on behalf of actor. The token
// carries the actor as sub and no name or role: the actor may be the superadmin, who is no member of a.
func (c *Caller) DeleteAccount(ctx context.Context, m core.ModuleID, a core.AccountID, actor core.PersonID) error {
	if a == "" || actor == "" {
		return errors.New("gateway: deleting an account needs the account and an actor")
	}
	return c.call(ctx, m, subject{person: actor, account: a}, contract.ScopeDelete, http.MethodDelete,
		contract.PathAccount, nil, c.opts.DeleteTimeout, nil)
}

// DeletePerson implements core.ModuleCaller: DELETE /hub/v1/person/{p} for person p of account a. The token
// names the person erased as sub, with no name or role (docs/CONTRACT.md, "Person delete").
func (c *Caller) DeletePerson(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID) error {
	if a == "" || p == "" {
		return errors.New("gateway: deleting a person needs the account and the person")
	}
	return c.call(ctx, m, subject{person: p, account: a}, contract.ScopeDelete, http.MethodDelete,
		contract.PersonPath(string(p)), nil, c.opts.DeleteTimeout, nil)
}

// call makes one signed request to module m and decodes a 2xx JSON answer into out, unless out is nil.
func (c *Caller) call(ctx context.Context, m core.ModuleID, who subject, scope, method, path string, body []byte,
	timeout time.Duration, out any) error {
	return c.callAt(ctx, zapcore.InfoLevel, m, who, scope, method, path, body, timeout, out)
}

// callAt is call that logs a successful request at lvl; failures are always Warn.
func (c *Caller) callAt(ctx context.Context, lvl zapcore.Level, m core.ModuleID, who subject, scope, method,
	path string, body []byte, timeout time.Duration, out any) error {
	return c.callLimit(ctx, lvl, m, who, scope, method, path, body, timeout, maxAnswerBytes, out)
}

// callLimit is callAt that reads at most limit bytes of the answer.
func (c *Caller) callLimit(ctx context.Context, lvl zapcore.Level, m core.ModuleID, who subject, scope, method,
	path string, body []byte, timeout time.Duration, limit int64, out any) (err error) {
	start, status := time.Now(), 0
	defer func() {
		fields := []zap.Field{
			zap.String("module", string(m)), zap.String("account", string(who.account)),
			zap.String("person", string(who.person)), zap.String("scope", scope), zap.String("method", method),
			zap.Int("status", status), zap.Duration("duration", time.Since(start)),
		}
		if err != nil {
			c.log.Warn("hub call failed", append(fields, zap.Error(err))...)
			return
		}
		c.log.Log(lvl, "hub call", fields...)
	}()

	mod, _, err := c.modules.Get(ctx, m)
	if err != nil {
		return fmt.Errorf("module %s: %w", m, err)
	}
	if mod.State != core.ModuleRunning {
		return &UpstreamError{Module: m, Err: fmt.Errorf("the module is %s", mod.State)}
	}
	p, query, _ := strings.Cut(path, "?") // the outbox's ?wait=
	u, err := upstreamURL(mod, p, query)
	if err != nil {
		return &UpstreamError{Module: m, Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("module %s: %w", m, err)
	}
	token, err := c.mint.token(who, mod.ID, contract.ClientHub, scope, req, body)
	if err != nil {
		return fmt.Errorf("module %s: %w", m, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setHubHeaders(req, contract.IdentityHeader, token, core.NewID("req"))

	resp, err := c.client.client.Do(req)
	if err != nil {
		return &UpstreamError{Module: m, Err: err}
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &UpstreamError{Module: m, Status: resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
		return &UpstreamError{Module: m, Status: resp.StatusCode, Err: fmt.Errorf("decode the answer: %w", err)}
	}
	return nil
}

// viewerSubject is the signed-in person of v, who must belong to v's account: the account claim isolates data.
func viewerSubject(v core.Viewer) (subject, error) {
	if v.Person.ID == "" || v.Account.ID == "" {
		return subject{}, errors.New("gateway: the viewer has no person or no account")
	}
	if v.Person.AccountID != v.Account.ID {
		return subject{}, errors.New("gateway: the viewer's person is not in the viewer's account")
	}
	return subject{person: v.Person.ID, account: v.Account.ID, name: v.Person.Name, role: v.Person.Role}, nil
}

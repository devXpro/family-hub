package requests

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const issuer = "https://hub.requests.test"

type env struct {
	srv    *httptest.Server
	signer *contract.Signer
	c      *Client
}

func start(t *testing.T, c *Client) *env {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: "notes"})
	require.NoError(t, err)
	mux := http.NewServeMux()
	c.Register(mux, v)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{srv: srv, signer: signer, c: c}
}

// call sends method to path with body, signed for scope ("" signs nothing); claims may change the identity.
func (e *env) call(t *testing.T, method, path, scope string, body []byte,
	claims func(*contract.IdentityClaims)) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, e.srv.URL+path, bytes.NewReader(body))
	require.NoError(t, err)
	if scope != "" {
		now := time.Now().Unix()
		c := contract.IdentityClaims{Issuer: issuer, Audience: "notes", Client: contract.ClientHub, Scope: scope,
			IssuedAt: now, ExpiresAt: now + 60, ID: rand.Text(), Method: method, Target: req.URL.RequestURI(),
			BodyHash: contract.BodyHash(body)}
		if claims != nil {
			claims(&c)
		}
		tok, err := e.signer.Sign(c)
		require.NoError(t, err)
		req.Header.Set(contract.IdentityHeader, tok)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, answer
}

func (e *env) poll(t *testing.T, wait int) contract.Requests {
	t.Helper()
	code, body := e.call(t, http.MethodGet, contract.PathRequests+"?wait_s="+strconv.Itoa(wait), contract.ScopeRequests, nil, nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	var out contract.Requests
	require.NoError(t, json.Unmarshal(body, &out))
	require.NotNil(t, out.Requests, "an empty list, never null")
	return out
}

func (e *env) post(t *testing.T, id string, r contract.RequestResult) int {
	t.Helper()
	body, err := json.Marshal(r)
	require.NoError(t, err)
	code, _ := e.call(t, http.MethodPost, contract.RequestResultPath(id), contract.ScopeRequests, body, nil)
	return code
}

// TestRefusals: both endpoints take only the hub's identity of scope requests, naming nobody.
func TestRefusals(t *testing.T) {
	e := start(t, New())
	for name, tc := range map[string]struct {
		method, path, scope string
		claims              func(*contract.IdentityClaims)
	}{
		"unsigned poll":    {method: http.MethodGet, path: contract.PathRequests},
		"outbox scope":     {method: http.MethodGet, path: contract.PathRequests, scope: contract.ScopeOutbox},
		"a person named":   {method: http.MethodGet, path: contract.PathRequests, scope: contract.ScopeRequests, claims: func(c *contract.IdentityClaims) { c.Account, c.Subject = "acc_1", "per_1" }},
		"an assistant":     {method: http.MethodGet, path: contract.PathRequests, scope: contract.ScopeRequests, claims: func(c *contract.IdentityClaims) { c.Client = contract.ClientClaude }},
		"unsigned result":  {method: http.MethodPost, path: contract.RequestResultPath("r-0123456789abcdef")},
		"result of status": {method: http.MethodPost, path: contract.RequestResultPath("r-0123456789abcdef"), scope: contract.ScopeStatus},
	} {
		t.Run(name, func(t *testing.T) {
			code, body := e.call(t, tc.method, tc.path, tc.scope, []byte(`{"status":200}`), tc.claims)
			assert.Equal(t, http.StatusUnauthorized, code)
			assert.Empty(t, body)
		})
	}
	code, _ := e.call(t, http.MethodGet, contract.PathRequests+"?wait_s=x", contract.ScopeRequests, nil, nil)
	assert.Equal(t, http.StatusBadRequest, code)
}

// TestDo: a request waits in the queue until the hub polls, comes out with its op and args, and its result reaches
// Do; a result for an unknown id is 204 and changes nothing.
func TestDo(t *testing.T) {
	e := start(t, New())
	assert.Empty(t, e.poll(t, 0).Requests, "nothing queued")

	type out struct {
		res contract.RequestResult
		err error
	}
	got := make(chan out, 1)
	go func() {
		res, err := e.c.Do(t.Context(), contract.OpLiveCreate, contract.LiveCreate{Account: "acc_1", Person: "per_1",
			TTL: 60})
		got <- out{res, err}
	}()
	// A held poll wakes as soon as the request is made.
	reqs := e.poll(t, 5)
	require.Len(t, reqs.Requests, 1)
	r := reqs.Requests[0]
	assert.Regexp(t, contract.RequestIDPattern, r.ID)
	assert.Equal(t, contract.OpLiveCreate, r.Op)
	assert.JSONEq(t, `{"account":"acc_1","person":"per_1","ttl_s":60}`, string(r.Args))
	assert.Empty(t, e.poll(t, 0).Requests, "handed out once, not again before ResendAfter")

	assert.Equal(t, http.StatusNoContent, e.post(t, "r-ffffffffffffffff", contract.RequestResult{Status: 201}),
		"an unknown id is 204")
	created := contract.LiveCreated{Session: "l-0123456789abcdef", ExpiresAt: "2026-12-21T21:00:00Z", Path: "/live/notes/l-0123456789abcdef"}
	raw, err := json.Marshal(created)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, e.post(t, r.ID, contract.RequestResult{Status: 201, Result: raw}))
	o := <-got
	require.NoError(t, o.err)
	assert.True(t, o.res.OK())
	var dec contract.LiveCreated
	require.NoError(t, Decode(o.res, &dec))
	assert.Equal(t, created, dec)
	assert.Equal(t, http.StatusNoContent, e.post(t, r.ID, contract.RequestResult{Status: 201, Result: raw}),
		"a second post of the same result")
	assert.Zero(t, e.c.Pending())
}

// TestRefusedResult: a refusal is a result, not an error.
func TestRefusedResult(t *testing.T) {
	e := start(t, New())
	done := make(chan contract.RequestResult, 1)
	go func() {
		res, err := e.c.Do(t.Context(), "nope.op", nil)
		assert.NoError(t, err)
		done <- res
	}()
	reqs := e.poll(t, 5)
	require.Len(t, reqs.Requests, 1)
	assert.Empty(t, reqs.Requests[0].Args, "no args")
	require.Equal(t, http.StatusNoContent, e.post(t, reqs.Requests[0].ID,
		contract.RequestResult{Status: http.StatusBadRequest, Error: contract.RequestUnknownOp}))
	res := <-done
	assert.False(t, res.OK())
	assert.Equal(t, contract.RequestUnknownOp, res.Error)
	assert.Error(t, Decode(res, &struct{}{}))
}

// TestResend: a request handed out without a result comes out again after ResendAfter (a poll answer the hub never
// read), with the same id.
func TestResend(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	c := New()
	c.ResendAfter = 10 * time.Second
	c.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	e := start(t, c)
	go func() {
		_, _ = c.Do(t.Context(), contract.OpLiveDelete, contract.LiveDelete{Session: "l-0123456789abcdef"})
	}()
	require.Eventually(t, func() bool { return c.Pending() == 1 }, 5*time.Second, 10*time.Millisecond)
	first := e.poll(t, 0).Requests
	require.Len(t, first, 1)
	assert.Empty(t, e.poll(t, 0).Requests)
	mu.Lock()
	now = now.Add(11 * time.Second)
	mu.Unlock()
	again := e.poll(t, 0).Requests
	require.Len(t, again, 1)
	assert.Equal(t, first[0].ID, again[0].ID)
}

// TestTimeout: without a result Do gives up with ErrUnavailable and the request leaves the queue; a context that
// ends gives its error.
func TestTimeout(t *testing.T) {
	c := New()
	c.Timeout = 50 * time.Millisecond
	e := start(t, c)
	_, err := c.Do(t.Context(), contract.OpLiveCreate, nil)
	require.ErrorIs(t, err, ErrUnavailable)
	assert.Zero(t, c.Pending())
	assert.Empty(t, e.poll(t, 0).Requests)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Do(ctx, contract.OpLiveCreate, nil)
	assert.ErrorIs(t, err, context.Canceled)

	_, err = c.Do(t.Context(), contract.OpLiveCreate, map[string]string{"x": string(make([]byte, contract.RequestMaxArgs))})
	assert.Error(t, err, "args too long are refused before they are queued")
}

// TestBatch: one answer holds at most RequestsMaxBatch requests; the rest come with the next one.
func TestBatch(t *testing.T) {
	c := New()
	e := start(t, c)
	n := contract.RequestsMaxBatch + 3
	for range n {
		go func() { _, _ = c.Do(t.Context(), contract.OpLiveCreate, nil) }()
	}
	require.Eventually(t, func() bool { return c.Pending() == n }, 5*time.Second, 10*time.Millisecond)
	assert.Len(t, e.poll(t, 0).Requests, contract.RequestsMaxBatch)
	assert.Len(t, e.poll(t, 0).Requests, 3)
}

// TestPollEndsEmpty: a held poll with nothing to ask answers an empty list when its wait is over.
func TestPollEndsEmpty(t *testing.T) {
	e := start(t, New())
	start := time.Now()
	assert.Empty(t, e.poll(t, 1).Requests)
	assert.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
}

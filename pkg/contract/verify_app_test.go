package contract

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// appClaims are valid claims of an app API request from the native app memoapp.
func (f *fixture) appClaims(method, target string, body []byte) IdentityClaims {
	c := f.claims(method, target, body, ScopeApp)
	c.Client, c.App = ClientApp, "memoapp"
	return c
}

// publicClaims are valid claims of an X-Hub-Public token: the hub's, naming nobody.
func (f *fixture) publicClaims(method, target string, body []byte) IdentityClaims {
	c := f.claims(method, target, body, ScopePublic)
	c.Subject, c.Account, c.Name, c.Role, c.Client = "", "", "", "", ClientHub
	return c
}

// publicRequest is a request carrying c, signed, in X-Hub-Public.
func (f *fixture) publicRequest(method, target string, body []byte, c IdentityClaims) *http.Request {
	f.t.Helper()
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	tok, err := f.signer.Sign(c)
	require.NoError(f.t, err)
	r.Header.Set(PublicHeader, tok)
	return r
}

func TestVerifyApp(t *testing.T) {
	f := newFixture(t)
	body := []byte(`{"title":"Pick up Bella"}`)
	c := f.appClaims(http.MethodPost, "/api/v1/tasks", body)
	got, err := f.v.Verify(f.request(http.MethodPost, "/api/v1/tasks", body, c), body, ScopeApp)
	require.NoError(t, err)
	assert.Equal(t, "memoapp", got.App)
	assert.Equal(t, ClientApp, got.Client)

	tests := []struct {
		name   string
		mutate func(c *IdentityClaims)
		scope  string
	}{
		{"an assistant's client", func(c *IdentityClaims) { c.Client = ClientClaude }, ScopeApp},
		{"no app", func(c *IdentityClaims) { c.App = "" }, ScopeApp},
		{"no person", func(c *IdentityClaims) { c.Subject = "" }, ScopeApp},
		{"mcp scope", func(c *IdentityClaims) { c.Scope = ScopeMCP }, ScopeApp},
		{"an app token on mcp", nil, ScopeMCP},
		{"an app on mcp", func(c *IdentityClaims) { c.Scope = ScopeMCP }, ScopeMCP},
		{"an app claim on mcp", func(c *IdentityClaims) { c.Scope, c.Client = ScopeMCP, ClientClaude }, ScopeMCP},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := f.appClaims(http.MethodPost, "/api/v1/tasks", body)
			if tt.mutate != nil {
				tt.mutate(&c)
			}
			_, err := f.v.Verify(f.request(http.MethodPost, "/api/v1/tasks", body, c), body, tt.scope)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnauthorized)
		})
	}
}

func TestVerifyPublic(t *testing.T) {
	f := newFixture(t)
	body := []byte(`{"cap":"c","device":"d"}`)
	const target = "/api/public/v1/calls/hub:rem_1:1/heard"
	c := f.publicClaims(http.MethodPost, target, body)
	got, err := f.v.VerifyPublic(f.publicRequest(http.MethodPost, target, body, c), body)
	require.NoError(t, err)
	assert.Equal(t, c, got)

	raw, err := f.signer.Sign(c)
	require.NoError(t, err)
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(raw, ".")[1])
	require.NoError(t, err)
	var names map[string]any
	require.NoError(t, json.Unmarshal(payload, &names))
	assert.NotContains(t, names, "sub", "a public token names no person")
	assert.NotContains(t, names, "acc", "nor an account")
	assert.NotContains(t, names, "app")

	tests := []struct {
		name   string
		mutate func(c *IdentityClaims)
	}{
		{"a person", func(c *IdentityClaims) { c.Subject = "per_1" }},
		{"an account", func(c *IdentityClaims) { c.Account = "acc_1" }},
		{"an app", func(c *IdentityClaims) { c.App = "memoapp" }},
		{"an assistant's client", func(c *IdentityClaims) { c.Client = ClientChatGPT }},
		{"the app scope", func(c *IdentityClaims) { c.Scope = ScopeApp }},
		{"wrong aud", func(c *IdentityClaims) { c.Audience = "school" }},
		{"wrong htu", func(c *IdentityClaims) { c.Target = "/api/public/v1/calls/other/heard" }},
		{"wrong bh", func(c *IdentityClaims) { c.BodyHash = BodyHash(nil) }},
		{"expired", func(c *IdentityClaims) { c.IssuedAt -= 100; c.ExpiresAt -= 100 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := f.publicClaims(http.MethodPost, target, body)
			tt.mutate(&c)
			_, err := f.v.VerifyPublic(f.publicRequest(http.MethodPost, target, body, c), body)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnauthorized)
		})
	}

	t.Run("a GET with a capability in the query", func(t *testing.T) {
		const get = "/api/public/v1/calls/hub:rem_1:1?cap=abc"
		c := f.publicClaims(http.MethodGet, get, nil)
		_, err := f.v.VerifyPublic(f.publicRequest(http.MethodGet, get, nil, c), nil)
		require.NoError(t, err)
		c = f.publicClaims(http.MethodGet, get, nil)
		_, err = f.v.VerifyPublic(f.publicRequest(http.MethodGet, get+"d", nil, c), nil)
		assert.ErrorIs(t, err, ErrUnauthorized, "htu covers the query")
	})
	t.Run("replayed", func(t *testing.T) {
		r := f.publicRequest(http.MethodPost, target, body, f.publicClaims(http.MethodPost, target, body))
		_, err := f.v.VerifyPublic(r, body)
		require.NoError(t, err)
		_, err = f.v.VerifyPublic(r, body)
		assert.ErrorIs(t, err, ErrUnauthorized)
	})
	t.Run("in the identity header", func(t *testing.T) {
		c := f.publicClaims(http.MethodPost, target, body)
		r := f.request(http.MethodPost, target, body, c)
		_, err := f.v.Verify(r, body, ScopePublic)
		require.ErrorIs(t, err, ErrUnauthorized, "the public scope never comes in X-Hub-Identity")
		_, err = f.v.VerifyPublic(r, body)
		assert.ErrorIs(t, err, ErrUnauthorized, "nor is X-Hub-Identity read for it")
	})
	t.Run("an identity token in the public header", func(t *testing.T) {
		c := f.appClaims(http.MethodPost, target, body)
		_, err := f.v.VerifyPublic(f.publicRequest(http.MethodPost, target, body, c), body)
		assert.ErrorIs(t, err, ErrUnauthorized)
	})
}

func TestPublicMiddleware(t *testing.T) {
	f := newFixture(t)
	var seen IdentityClaims
	var inIdentity bool
	h := f.v.PublicMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = PublicClaimsFromContext(r.Context())
		_, inIdentity = ClaimsFromContext(r.Context())
		b, _ := io.ReadAll(r.Body)
		_, _ = w.Write(b)
	}))
	const target = "/api/public/v1/calls/x"
	body := []byte(`{"cap":"c"}`)
	c := f.publicClaims(http.MethodPost, target, body)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, f.publicRequest(http.MethodPost, target, body, c))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, c, seen)
	assert.False(t, inIdentity, "a public token is never an identity")
	assert.Equal(t, string(body), w.Body.String(), "the body is restored")

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body)))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Body.String())

	big := bytes.Repeat([]byte("a"), MaxPublicBodyBytes+1)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, f.publicRequest(http.MethodPost, target, big, f.publicClaims(http.MethodPost, target, big)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

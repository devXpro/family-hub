package contract

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// outboxClaims are valid claims of an outbox call: the hub's, naming nobody.
func (f *fixture) outboxClaims(method, target string, body []byte) IdentityClaims {
	c := f.claims(method, target, body, ScopeOutbox)
	c.Subject, c.Account, c.Name, c.Role, c.Client = "", "", "", "", ClientHub
	return c
}

func TestVerifyOutbox(t *testing.T) {
	f := newFixture(t)
	c := f.outboxClaims(http.MethodGet, PathOutbox+"?wait=25", nil)
	got, err := f.v.Verify(f.request(http.MethodGet, PathOutbox+"?wait=25", nil, c), nil, ScopeOutbox)
	require.NoError(t, err)
	assert.Equal(t, ScopeOutbox, got.Scope)
	assert.Empty(t, got.Account)

	body := []byte(`{"ids":["a"]}`)
	tests := []struct {
		name   string
		mutate func(c *IdentityClaims)
		scope  string
	}{
		{"an account", func(c *IdentityClaims) { c.Account = "acc_1" }, ScopeOutbox},
		{"a person", func(c *IdentityClaims) { c.Subject = "per_1" }, ScopeOutbox},
		{"a name", func(c *IdentityClaims) { c.Name = "Alice" }, ScopeOutbox},
		{"a role", func(c *IdentityClaims) { c.Role = "owner" }, ScopeOutbox},
		{"an app", func(c *IdentityClaims) { c.Client, c.App = ClientApp, "memoapp" }, ScopeOutbox},
		{"an assistant's client", func(c *IdentityClaims) { c.Client = ClientClaude }, ScopeOutbox},
		{"an outbox token on status", nil, ScopeStatus},
		{"a status token on the outbox", func(c *IdentityClaims) { c.Scope = ScopeStatus }, ScopeOutbox},
		{"a notify token without a person", func(c *IdentityClaims) { c.Scope = ScopeNotify }, ScopeNotify},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := f.outboxClaims(http.MethodPost, PathOutboxAck, body)
			if tt.mutate != nil {
				tt.mutate(&c)
			}
			_, err := f.v.Verify(f.request(http.MethodPost, PathOutboxAck, body, c), body, tt.scope)
			require.ErrorIs(t, err, ErrUnauthorized)
		})
	}
}

func TestVerifyNotifyAndTab(t *testing.T) {
	f := newFixture(t)
	body := []byte(`{"id":"x","state":"answered","at":"2026-12-10T09:00:00.000Z"}`)
	c := f.claims(http.MethodPost, PathNotifyResult, body, ScopeNotify)
	c.Client = ClientHub
	got, err := f.v.Verify(f.request(http.MethodPost, PathNotifyResult, body, c), body, ScopeNotify)
	require.NoError(t, err)
	assert.NotEmpty(t, got.Subject)

	c = f.claims(http.MethodGet, PathTab, nil, ScopeTab)
	c.Client = ClientHub
	got, err = f.v.Verify(f.request(http.MethodGet, PathTab, nil, c), nil, ScopeTab)
	require.NoError(t, err)
	assert.NotEmpty(t, got.Account)
}

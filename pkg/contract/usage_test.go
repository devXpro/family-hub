package contract

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// usage: true parses, validates and round-trips; without it the manifest declares nothing.
func TestManifestUsage(t *testing.T) {
	m := validManifest(t)
	assert.False(t, m.Usage)

	m, err := Parse([]byte(validYAML + "usage: true\n"))
	require.NoError(t, err)
	assert.True(t, m.Usage)
	assert.Empty(t, Validate(m))

	raw, err := json.Marshal(m)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"usage":true`)
	var back Manifest
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.True(t, back.Usage)
}

// The wire form of a usage report, as CONTRACT.md "Usage" shows it.
func TestUsageWire(t *testing.T) {
	var u Usage
	require.NoError(t, json.Unmarshal([]byte(`{"accounts":[{"account":"acc_1","bytes":1200000}],"shared":42,"x":1}`), &u))
	assert.Equal(t, Usage{Accounts: []AccountUsage{{Account: "acc_1", Bytes: 1200000}}, Shared: 42}, u)
}

// The usage report is about the module as a whole: the hub's token names nobody, and any other shape is refused.
func TestVerifyUsage(t *testing.T) {
	f := newFixture(t)
	usage := func() IdentityClaims {
		c := f.claims(http.MethodGet, PathUsage, nil, ScopeUsage)
		c.Subject, c.Account, c.Name, c.Role, c.Client = "", "", "", "", ClientHub
		return c
	}
	got, err := f.v.Verify(f.request(http.MethodGet, PathUsage, nil, usage()), nil, ScopeUsage)
	require.NoError(t, err)
	assert.Equal(t, ScopeUsage, got.Scope)

	for name, mutate := range map[string]func(c *IdentityClaims){
		"an account":            func(c *IdentityClaims) { c.Account = "acc_1" },
		"a person":              func(c *IdentityClaims) { c.Subject = "per_1" },
		"a name":                func(c *IdentityClaims) { c.Name = "Alice" },
		"an assistant's client": func(c *IdentityClaims) { c.Client = ClientClaude },
		"an outbox token":       func(c *IdentityClaims) { c.Scope = ScopeOutbox },
	} {
		t.Run(name, func(t *testing.T) {
			c := usage()
			mutate(&c)
			_, err := f.v.Verify(f.request(http.MethodGet, PathUsage, nil, c), nil, ScopeUsage)
			require.ErrorIs(t, err, ErrUnauthorized)
		})
	}
}

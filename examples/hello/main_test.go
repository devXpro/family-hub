package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/conformance"
	"github.com/devXpro/family-hub/pkg/contract"
)

const issuer = "https://hub.hello.test"

func start(t *testing.T) (*httptest.Server, *contract.Signer) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: "hello"})
	require.NoError(t, err)
	ts := httptest.NewServer(newHandler(v, newStore()))
	t.Cleanup(ts.Close)
	return ts, signer
}

func TestConformance(t *testing.T) {
	ts, signer := start(t)
	data, err := os.ReadFile(contract.ManifestFile)
	require.NoError(t, err)
	m, err := contract.Parse(data)
	require.NoError(t, err)
	require.Empty(t, contract.Validate(m))
	df, err := os.ReadFile(contract.DockerfileName)
	require.NoError(t, err)
	require.Empty(t, contract.ValidateDockerfile(df, m))

	r := conformance.Run(context.Background(), conformance.Config{BaseURL: ts.URL, Manifest: m, Signer: signer, Issuer: issuer})
	assert.True(t, r.OK(), r.String())
}

// signing plays the hub's gateway: it signs every request for one account.
type signing struct {
	signer  *contract.Signer
	account string
}

func (s signing) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		var err error
		if body, err = io.ReadAll(r.Body); err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	now := time.Now().Unix()
	tok, err := s.signer.Sign(contract.IdentityClaims{
		Issuer: issuer, Audience: "hello", Subject: "per_" + s.account, Account: s.account, Client: contract.ClientClaude,
		Scope: contract.ScopeMCP, IssuedAt: now, ExpiresAt: now + 60, ID: rand.Text(),
		Method: r.Method, Target: r.URL.RequestURI(), BodyHash: contract.BodyHash(body),
	})
	if err != nil {
		return nil, err
	}
	r.Header.Set(contract.IdentityHeader, tok)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, ts *httptest.Server, signer *contract.Signer, account string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: signing{signer, account}}, DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.False(t, res.IsError, "%v", res.Content)
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return tc.Text
}

func TestNotesStayInTheirAccount(t *testing.T) {
	ts, signer := start(t)
	a := connect(t, ts, signer, "acc_a")
	b := connect(t, ts, signer, "acc_b")

	assert.Equal(t, "Saved. Your family has 1 notes.", callText(t, a, "note_add", map[string]any{"text": "buy milk"}))
	assert.Equal(t, "1. buy milk\n", callText(t, a, "note_list", nil))
	assert.Equal(t, "No notes yet.", callText(t, b, "note_list", nil))

	res, err := a.CallTool(context.Background(), &mcp.CallToolParams{Name: "note_add", Arguments: map[string]any{"text": " "}})
	require.NoError(t, err)
	assert.True(t, res.IsError, "an empty note is a tool error")
}

func TestStore(t *testing.T) {
	s := newStore()
	_, err := s.add("a", string(bytes.Repeat([]byte("я"), maxNoteLen+1)))
	require.Error(t, err)
	for range maxNotes {
		_, err = s.add("a", "x")
		require.NoError(t, err)
	}
	_, err = s.add("a", "x")
	require.Error(t, err)
	s.deleteAccount("a")
	g, notes := s.list("a")
	assert.Empty(t, g)
	assert.Empty(t, notes)
}

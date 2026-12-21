package contract

// docs/snippets/vector.json holds the test vectors of the Python and Ruby verifiers (verify.py, verify.rb): tokens of
// the Go signer, made with a throwaway key from a fixed seed, so the file is the same every time it is made.
// TestSnippetsVector checks that the file is exactly what the signer makes, and that the Go verifier takes each token
// and refuses each refusal, as the snippets must. After a change of the claims:
// go test ./pkg/contract -run TestSnippetsVector -update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateVector = flag.Bool("update", false, "write docs/snippets/vector.json")

const vectorPath = "../../docs/snippets/vector.json"

// vectorRequest is one request of the vector with its token. Header "public" is X-Hub-Public, else X-Hub-Identity
// for an endpoint of Scope.
type vectorRequest struct {
	Name   string `json:"name,omitempty"`
	Header string `json:"header,omitempty"`
	Method string `json:"method"`
	Target string `json:"target"`
	Body   string `json:"body"`
	Scope  string `json:"scope,omitempty"`
	Token  string `json:"token"`
}

// snippetVector makes the content of docs/snippets/vector.json.
func snippetVector(t *testing.T) []byte {
	t.Helper()
	const issuer, module, iat = "https://hub.example.test", "hello", 1800000000
	seed := sha256.Sum256([]byte("family-hub docs/snippets/vector.json: a throwaway test key, not a secret"))
	signer := NewSigner(ed25519.NewKeyFromSeed(seed[:]))
	n := 0
	sign := func(r vectorRequest, claims ...func(*IdentityClaims)) vectorRequest {
		n++
		c := IdentityClaims{Issuer: issuer, Audience: module, IssuedAt: iat, ExpiresAt: iat + IdentityTTLSeconds,
			ID: fmt.Sprintf("vector-%02d", n), Method: r.Method, Target: r.Target, BodyHash: BodyHash([]byte(r.Body))}
		for _, f := range claims {
			f(&c)
		}
		tok, err := signer.Sign(c)
		require.NoError(t, err)
		r.Token = tok
		return r
	}
	person := func(client, scope, app string) func(*IdentityClaims) {
		return func(c *IdentityClaims) {
			c.Subject, c.Account, c.Name, c.Role = "per_1", "acc_1", "Alice", "owner"
			c.Client, c.Scope, c.App = client, scope, app
		}
	}
	public := func(c *IdentityClaims) { c.Client, c.Scope = ClientHub, ScopePublic }
	// outboxClaims are the claims of a hub call to the module's outbox: the hub's own, naming nobody.
	outboxClaims := func(c *IdentityClaims) { c.Client, c.Scope = ClientHub, ScopeOutbox }
	// requestsClaims are the claims of a hub call of the request channel: the hub's own, naming nobody, as outboxClaims.
	requestsClaims := func(c *IdentityClaims) { c.Client, c.Scope = ClientHub, ScopeRequests }
	named := func(name string, r vectorRequest) vectorRequest {
		r.Name = name
		return r
	}

	mcp := vectorRequest{Method: "POST", Target: "/mcp?x=1", Body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		Scope: ScopeMCP}
	app := vectorRequest{Method: "GET", Target: "/api/v1/notes?since=3", Scope: ScopeApp}
	pub := vectorRequest{Header: "public", Method: "POST", Target: "/api/public/v1/items/i_1/seen", Body: "{}"}
	pubAsIdentity := vectorRequest{Method: pub.Method, Target: pub.Target, Body: pub.Body, Scope: ScopePublic}
	mcpAsPublic := vectorRequest{Header: "public", Method: mcp.Method, Target: mcp.Target, Body: mcp.Body}

	outbox := vectorRequest{Method: "POST", Target: PathOutboxAck, Body: `{"ids":["a"]}`, Scope: ScopeOutbox}
	requests := vectorRequest{Method: "GET", Target: PathRequests + "?wait_s=25", Scope: ScopeRequests}
	live := vectorRequest{Method: "GET", Target: LivePath("l-0123456789abcdef"), Scope: ScopeLive}

	identity := sign(mcp, person(ClientClaude, ScopeMCP, ""))
	doc := map[string]any{
		"comment": "Test vectors of verify.py and verify.rb: tokens of the Go signer (contract.Signer) with a " +
			"throwaway key, not a secret. pkg/contract's TestSnippetsVector makes this file and checks it.",
		"issuer": issuer, "module_id": module, "now": iat + 10, "jwks": json.RawMessage(signer.JWKS()),
		"method": identity.Method, "target": identity.Target, "body": identity.Body, "scope": identity.Scope,
		"token":    identity.Token,
		"app":      sign(app, person(ClientApp, ScopeApp, "desk")),
		"public":   sign(pub, public),
		"outbox":   sign(outbox, outboxClaims),
		"requests": sign(requests, requestsClaims),
		"live":     sign(live, person(ClientHub, ScopeLive, "")),
		"refusals": []vectorRequest{
			named("scp app without clt app", sign(app, person(ClientClaude, ScopeApp, "desk"))),
			named("clt app without an app", sign(app, person(ClientApp, ScopeApp, ""))),
			named("an app on scp mcp", sign(mcp, person(ClientClaude, ScopeMCP, "desk"))),
			named("clt app on scp mcp", sign(mcp, person(ClientApp, ScopeMCP, "desk"))),
			named("no acc", sign(mcp, person(ClientClaude, ScopeMCP, ""), func(c *IdentityClaims) { c.Account = "" })),
			named("scp public in X-Hub-Identity", sign(pubAsIdentity, public)),
			named("an identity in X-Hub-Public", sign(mcpAsPublic, person(ClientClaude, ScopeMCP, ""))),
			named("a public token naming a person", sign(pub, public, func(c *IdentityClaims) {
				c.Subject, c.Account = "per_1", "acc_1"
			})),
			named("a public token naming an app", sign(pub, public, func(c *IdentityClaims) { c.App = "desk" })),
			named("an outbox token naming an account", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Account = "acc_1" })),
			named("an outbox token naming a person", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Subject = "per_1" })),
			named("an outbox token naming a name", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Name = "Alice" })),
			named("an outbox token naming a role", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Role = "owner" })),
			named("an outbox token naming an app", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.App = "desk" })),
			named("an outbox token of the app client", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Client = ClientApp })),
			named("an outbox token of an assistant", sign(outbox, outboxClaims, func(c *IdentityClaims) { c.Client = ClientClaude })),
			named("an outbox token on scp mcp", sign(mcp, outboxClaims)),
			named("an mcp token on the outbox", sign(outbox, person(ClientClaude, ScopeMCP, ""))),
			named("a requests token naming an account", sign(requests, requestsClaims, func(c *IdentityClaims) { c.Account = "acc_1" })),
			named("a requests token naming a person", sign(requests, requestsClaims, func(c *IdentityClaims) { c.Subject = "per_1" })),
			named("a requests token of an assistant", sign(requests, requestsClaims, func(c *IdentityClaims) { c.Client = ClientClaude })),
			named("an outbox token on the request channel", sign(requests, outboxClaims)),
			named("a live token without a person", sign(live, func(c *IdentityClaims) { c.Client, c.Scope = ClientHub, ScopeLive })),
			named("a public token of another client", sign(pub, public, func(c *IdentityClaims) {
				c.Client = ClientClaude
			})),
		},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

func TestSnippetsVector(t *testing.T) {
	want := snippetVector(t)
	if *updateVector {
		require.NoError(t, os.WriteFile(vectorPath, want, 0o644)) //nolint:gosec // G306: a published test vector
	}
	got, err := os.ReadFile(vectorPath)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got),
		"docs/snippets/vector.json is not what the Go signer makes; run go test ./pkg/contract -run TestSnippetsVector -update")

	var v struct {
		Issuer   string          `json:"issuer"`
		ModuleID string          `json:"module_id"`
		Now      int64           `json:"now"`
		JWKS     json.RawMessage `json:"jwks"`
		vectorRequest
		App      vectorRequest   `json:"app"`
		Outbox   vectorRequest   `json:"outbox"`
		Requests vectorRequest   `json:"requests"`
		Live     vectorRequest   `json:"live"`
		Public   vectorRequest   `json:"public"`
		Refusals []vectorRequest `json:"refusals"`
	}
	require.NoError(t, json.Unmarshal(got, &v))
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, v.JWKS, 0o600))
	verifier := func() *Verifier {
		ver, err := NewVerifier(VerifierConfig{JWKSFile: jwks, Issuer: v.Issuer, ModuleID: v.ModuleID,
			Now: func() time.Time { return time.Unix(v.Now, 0) }})
		require.NoError(t, err)
		return ver
	}
	check := func(ver *Verifier, r vectorRequest) (IdentityClaims, error) {
		req := httptest.NewRequest(r.Method, r.Target, strings.NewReader(r.Body))
		if r.Header == "public" {
			req.Header.Set(PublicHeader, r.Token)
			return ver.VerifyPublic(req, []byte(r.Body))
		}
		req.Header.Set(IdentityHeader, r.Token)
		return ver.Verify(req, []byte(r.Body), r.Scope)
	}

	ver := verifier()
	c, err := check(ver, v.vectorRequest)
	require.NoError(t, err)
	assert.Equal(t, "acc_1", c.Account)
	_, err = check(ver, v.vectorRequest)
	require.ErrorIs(t, err, ErrUnauthorized, "a replay")

	c, err = check(verifier(), v.App)
	require.NoError(t, err)
	assert.Equal(t, "desk", c.App)
	c, err = check(verifier(), v.Public)
	require.NoError(t, err)
	assert.Empty(t, c.Account+c.Subject+c.App)

	c, err = check(verifier(), v.Outbox)
	require.NoError(t, err)
	assert.Equal(t, ScopeOutbox, c.Scope)
	assert.Empty(t, c.Account+c.Subject+c.Name+c.Role+c.App)

	c, err = check(verifier(), v.Requests)
	require.NoError(t, err)
	assert.Equal(t, ScopeRequests, c.Scope)
	assert.Empty(t, c.Account+c.Subject+c.Name+c.Role+c.App)

	c, err = check(verifier(), v.Live)
	require.NoError(t, err)
	assert.Equal(t, ScopeLive, c.Scope)
	assert.Equal(t, "acc_1", c.Account)
	assert.Equal(t, ClientHub, c.Client)

	require.Len(t, v.Refusals, 24)
	for _, r := range v.Refusals {
		_, err := check(verifier(), r)
		assert.ErrorIs(t, err, ErrUnauthorized, r.Name)
	}
}

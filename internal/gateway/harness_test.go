package gateway

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

const hubURL = "https://hub.example.com"

// failsafe bounds every wait of a test on a channel; reaching it is a failure, never a pass.
const failsafe = 10 * time.Second

// allClaims are the claim names of §5.4.
var allClaims = []string{"iss", "aud", "sub", "acc", "name", "role", "clt", "scp", "iat", "exp", "jti", "htm", "htu", "bh"}

// ownVerifier checks X-Hub-Identity the way §5.4 tells a module to, sharing no code with the hub or with
// pkg/contract: it reads the JWKS file and the JWS itself and checks the Ed25519 signature with crypto/ed25519.
type ownVerifier struct {
	jwksFile string
	issuer   string
	module   string

	mu   sync.Mutex
	seen map[string]time.Time
}

func (v *ownVerifier) verify(r *http.Request, body []byte, scope string) (contract.IdentityClaims, error) {
	var c contract.IdentityClaims
	tokenHeader, want := contract.IdentityHeader, allClaims
	switch scope {
	case contract.ScopeApp:
		want = append(slices.Clone(allClaims), "app") // the native app
	case contract.ScopePublic:
		tokenHeader = contract.PublicHeader // and nobody in it
		want = slices.DeleteFunc(slices.Clone(allClaims), func(n string) bool { return n == "sub" || n == "acc" })
	}
	if scope != contract.ScopePublic && len(r.Header.Values(contract.PublicHeader)) > 0 {
		return c, errors.New("an X-Hub-Public header besides the identity")
	}
	vals := r.Header.Values(tokenHeader)
	if len(vals) != 1 {
		return c, fmt.Errorf("%d identity headers", len(vals))
	}
	parts := strings.Split(vals[0], ".")
	if len(parts) != 3 {
		return c, errors.New("not a compact JWS")
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}
	if err := strictSegment(parts[0], &header); err != nil {
		return c, fmt.Errorf("header: %w", err)
	}
	if header.Alg != "EdDSA" || header.Typ != "JWT" || header.Kid == "" {
		return c, fmt.Errorf("header %+v", header)
	}
	keys, err := v.keys()
	if err != nil {
		return c, err
	}
	pub, ok := keys[header.Kid]
	if !ok {
		return c, fmt.Errorf("kid %q is not in the JWKS", header.Kid)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return c, errors.New("bad signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return c, err
	}
	var names map[string]json.RawMessage
	if err := json.Unmarshal(payload, &names); err != nil {
		return c, err
	}
	for _, n := range want {
		if _, ok := names[n]; !ok {
			return c, fmt.Errorf("claim %q is missing", n)
		}
	}
	if len(names) != len(want) {
		return c, fmt.Errorf("%d claims, want %d", len(names), len(want))
	}
	if err := strictSegment(parts[1], &c); err != nil {
		return c, fmt.Errorf("claims: %w", err)
	}
	now := time.Now().Unix()
	sum := sha256.Sum256(body)
	jti, jtiErr := base64.RawURLEncoding.DecodeString(c.ID)
	switch {
	case c.Issuer != v.issuer:
		return c, fmt.Errorf("iss %q", c.Issuer)
	case c.Audience != v.module:
		return c, fmt.Errorf("aud %q", c.Audience)
	case now < c.IssuedAt-contract.IdentitySkewSeconds || now > c.ExpiresAt+contract.IdentitySkewSeconds:
		return c, fmt.Errorf("iat %d, exp %d, now %d", c.IssuedAt, c.ExpiresAt, now)
	case c.ExpiresAt <= c.IssuedAt || c.ExpiresAt-c.IssuedAt > contract.IdentityTTLSeconds:
		return c, fmt.Errorf("lifetime %d s", c.ExpiresAt-c.IssuedAt)
	case jtiErr != nil || len(jti) != 16:
		return c, fmt.Errorf("jti %q is not 16 bytes in base64url", c.ID)
	case c.Method != r.Method:
		return c, fmt.Errorf("htm %q for %s", c.Method, r.Method)
	case c.Target != r.RequestURI:
		return c, fmt.Errorf("htu %q for %q", c.Target, r.RequestURI)
	case c.BodyHash != base64.RawURLEncoding.EncodeToString(sum[:]):
		return c, errors.New("bh does not match the body")
	case c.Scope != scope:
		return c, fmt.Errorf("scp %q for an endpoint of %q", c.Scope, scope)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if at, seen := v.seen[c.ID]; seen && time.Since(at) < contract.ReplayWindowSeconds*time.Second {
		return c, errors.New("replayed jti")
	}
	v.seen[c.ID] = time.Now()
	return c, nil
}

// keys reads the JWKS file: RFC 7517 with RFC 8037 keys, nothing but the members §5.4 names, at most two keys, and
// every kid made from its key as §5.4 says.
func (v *ownVerifier) keys() (map[string]ed25519.PublicKey, error) {
	doc, err := os.ReadFile(v.jwksFile)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Kid string `json:"kid"`
			X   string `json:"x"`
			Use string `json:"use"`
			Alg string `json:"alg"`
		} `json:"keys"`
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	if len(set.Keys) == 0 || len(set.Keys) > 2 {
		return nil, fmt.Errorf("jwks: %d keys", len(set.Keys))
	}
	keys := map[string]ed25519.PublicKey{}
	for _, k := range set.Keys {
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			return nil, errors.New("jwks: bad x")
		}
		sum := sha256.Sum256(x)
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Use != "sig" || k.Alg != "EdDSA" ||
			k.Kid != base64.RawURLEncoding.EncodeToString(sum[:8]) {
			return nil, fmt.Errorf("jwks: key %+v", k)
		}
		keys[k.Kid] = x
	}
	return keys, nil
}

func strictSegment(seg string, into any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

// scopeOf is the scope §5.3 gives an endpoint of a module; the harness's app API (module "notes") is at /app.
func scopeOf(path string) string {
	switch {
	case path == "/app/public" || strings.HasPrefix(path, "/app/public/"):
		return contract.ScopePublic
	case path == "/app" || strings.HasPrefix(path, "/app/"):
		return contract.ScopeApp
	case path == contract.PathStatus:
		return contract.ScopeStatus
	case path == contract.PathSetup:
		return contract.ScopeSetup
	case path == contract.PathAccount, strings.HasPrefix(path, contract.PersonPath("")):
		return contract.ScopeDelete
	case strings.HasPrefix(path, "/hub/v1/workers/"):
		return contract.ScopeWorkers
	}
	return contract.ScopeMCP
}

// received is one request as a fake module got it.
type received struct {
	method string
	uri    string // the raw request target
	header http.Header
	body   []byte
	claims contract.IdentityClaims
	ownErr error // ownVerifier's verdict
	libErr error // pkg/contract's Verifier's verdict
}

// fakeModule is a module behind httptest. It checks every identity token with ownVerifier and with pkg/contract's
// Verifier, records what it got, and answers with its handler.
type fakeModule struct {
	srv *httptest.Server
	own *ownVerifier
	lib *contract.Verifier

	mu      sync.Mutex
	got     []received
	handler http.HandlerFunc
}

func newFakeModule(t *testing.T, jwksFile string, id core.ModuleID) *fakeModule {
	t.Helper()
	lib, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwksFile, Issuer: hubURL, ModuleID: string(id)})
	require.NoError(t, err)
	m := &fakeModule{
		own: &ownVerifier{jwksFile: jwksFile, issuer: hubURL, module: string(id), seen: map[string]time.Time{}},
		lib: lib,
	}
	m.srv = httptest.NewServer(m)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *fakeModule) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	scope := scopeOf(r.URL.Path)
	claims, ownErr := m.own.verify(r, body, scope)
	var libErr error
	if scope == contract.ScopePublic {
		_, libErr = m.lib.VerifyPublic(r, body)
	} else {
		_, libErr = m.lib.Verify(r, body, scope)
	}
	m.mu.Lock()
	m.got = append(m.got, received{
		method: r.Method, uri: r.RequestURI, header: r.Header.Clone(), body: body, claims: claims,
		ownErr: ownErr, libErr: libErr,
	})
	h := m.handler
	m.mu.Unlock()
	if h == nil {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	h(w, r)
}

func (m *fakeModule) handle(h http.HandlerFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handler = h
}

func (m *fakeModule) requests() []received {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.got)
}

// only returns the one request the module got, checked by both verifiers.
func (m *fakeModule) only(t *testing.T) received {
	t.Helper()
	got := m.requests()
	require.Len(t, got, 1)
	requireVerified(t, got[0])
	return got[0]
}

func requireVerified(t *testing.T, r received) {
	t.Helper()
	require.NoError(t, r.ownErr, "the module's own check of the identity")
	require.NoError(t, r.libErr, "pkg/contract's check of the identity")
}

// harness is a hub with the gateway in front of fakeModule "hello", over fakes of the hub's services and the real
// identity keys.
type harness struct {
	keysDir  string
	keys     *identity.Keys
	tokens   *fakeTokens
	grants   *fakeGrants
	registry *fakeRegistry
	people   *fakePeople
	module   *fakeModule
	notes    *fakeModule // module notes, with the app API at /app
	gw       *Gateway
	caller   *Caller
	hub      *httptest.Server
	client   *http.Client
	logs     *observer.ObservedLogs
}

// testSessionKey is the harness's session key; wrappedSession computes the ids it makes without the gateway's code.
var testSessionKey = bytes.Repeat([]byte{7}, 32)

// wrappedSession is the Mcp-Session-Id a caller of grant g sees for module m's session id: base64url of
// HMAC-SHA256(key, "family-hub mcp-session v1\x00" m "\x00" g "\x00" id), cut to 22 characters, a dot, and id.
func wrappedSession(m core.ModuleID, g core.GrantID, id string) string {
	mac := hmac.New(sha256.New, testSessionKey)
	mac.Write([]byte("family-hub mcp-session v1\x00" + string(m) + "\x00" + string(g) + "\x00" + id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:22] + "." + id
}

func helloManifest() contract.Manifest {
	return contract.Manifest{
		Contract: contract.Version, ID: "hello", Name: "Hello", Version: "1.0.0",
		HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{
			{Name: "note_add", Title: "Add a note", Access: contract.AccessWrite},
			{Name: "note_list", Title: "List the notes", Access: contract.AccessRead},
		},
		LegacyREST: true, //nolint:staticcheck // the obsolete field on purpose: the hub ignores it (TestTheLegacyDoorIsGone)
	}
}

// testApps are the harness's native apps, from the FH_NATIVE_APPS of a hub that had its one app built in before: the
// id, name and port it had, and a scheme.
var testApps = func() core.NativeApps {
	apps, err := core.ParseNativeApps("memoapp:MemoApp:8742:com.example.memoapp")
	if err != nil {
		panic(err)
	}
	return apps
}()

func newHarness(t *testing.T, o Options, co CallerOptions) *harness {
	t.Helper()
	h := &harness{keysDir: t.TempDir()}
	keys, err := identity.Open(h.keysDir, zap.NewNop(), nil)
	require.NoError(t, err)
	t.Cleanup(keys.Close)
	h.keys = keys
	h.module = newFakeModule(t, filepath.Join(h.keysDir, identity.JWKSFile), "hello")
	h.notes = newFakeModule(t, filepath.Join(h.keysDir, identity.JWKSFile), "notes")

	h.registry = newFakeRegistry()
	up := h.module.srv.URL
	h.registry.put(core.Module{ID: "hello", Name: "Hello", State: core.ModuleRunning, Upstream: up}, helloManifest())
	other := helloManifest()
	other.ID = "other"
	h.registry.put(core.Module{ID: "other", State: core.ModuleRunning, Upstream: up}, other)
	plain := helloManifest()
	plain.ID = "plain"
	h.registry.put(core.Module{ID: "plain", State: core.ModuleRunning, Upstream: up}, plain)
	h.registry.put(core.Module{ID: "stopped", State: core.ModuleStopped, Upstream: up}, helloManifest())
	notes := helloManifest()
	notes.ID, notes.HTTP.API = "notes", "/app"
	h.registry.put(core.Module{ID: "notes", State: core.ModuleRunning, Upstream: h.notes.srv.URL}, notes)
	h.registry.enable("acc_a", "hello", "other", "plain", "stopped", "notes")

	disabled := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	h.people = &fakePeople{people: map[core.PersonID]core.Person{
		"per_alice": {ID: "per_alice", AccountID: "acc_a", Name: "Alice", Role: core.RoleOwner},
		"per_bob":   {ID: "per_bob", AccountID: "acc_a", Name: "Bob", Role: core.RoleMember},
		"per_off":   {ID: "per_off", AccountID: "acc_a", Name: "Gone Away", Role: core.RoleMember, DisabledAt: &disabled},
		"per_carol": {ID: "per_carol", AccountID: "acc_b", Name: "Carol", Role: core.RoleOwner},
	}}
	access := func(p core.PersonID, a core.AccountID, m core.ModuleID, as core.Assistant) core.AccessInfo {
		return core.AccessInfo{GrantID: "grt_" + core.GrantID(p), PersonID: p, AccountID: a, ResourceID: m,
			ClientID: "cli_" + core.ClientID(as), Assistant: as, Scope: contract.ScopeMCP}
	}
	h.tokens = &fakeTokens{tokens: map[string]core.AccessInfo{
		"tok-alice": access("per_alice", "acc_a", "hello", core.AssistantChatGPT),
		"tok-bob":   access("per_bob", "acc_a", "hello", core.AssistantClaude),
		"tok-other": access("per_alice", "acc_a", "other", core.AssistantChatGPT),
		"tok-off":   access("per_off", "acc_a", "hello", core.AssistantChatGPT),
		"tok-ghost": access("per_ghost", "acc_a", "hello", core.AssistantChatGPT),
		"tok-moved": access("per_alice", "acc_b", "hello", core.AssistantChatGPT),
		"tok-carol": access("per_carol", "acc_b", "hello", core.AssistantChatGPT),
		// native apps (the app API of module notes)
		"tok-memo":       access("per_bob", "acc_a", "notes", "app:memoapp"),
		"tok-memo-hello": access("per_bob", "acc_a", "hello", "app:memoapp"),
		"tok-memo-carol": access("per_carol", "acc_b", "notes", "app:memoapp"),
		"tok-desk":       access("per_bob", "acc_a", "notes", "app:desk"),
		"tok-gpt-notes":  access("per_bob", "acc_a", "notes", core.AssistantChatGPT),
	}}
	h.grants = newFakeGrants()
	for tok, info := range h.tokens.tokens {
		h.grants.add(tok, info.GrantID)
	}
	observed, logs := observer.New(zapcore.DebugLevel)
	h.logs = logs
	d := Deps{
		Site: core.Site{PublicURL: hubURL, ClientIP: core.ClientIPCloudflare}, Signer: keys, Tokens: h.tokens,
		Modules: h.registry, People: h.people, Grants: h.grants, Log: zap.New(observed), SessionKey: testSessionKey,
		Apps: testApps,
	}
	h.gw = New(d, o)
	t.Cleanup(h.gw.Close)
	h.caller = NewCaller(d, co)
	t.Cleanup(h.caller.Close)
	engine := gin.New()
	h.gw.RegisterRoutes(engine)
	h.hub = httptest.NewServer(engine)
	t.Cleanup(h.hub.Close)
	h.client = &http.Client{Transport: &http.Transport{}}
	t.Cleanup(h.client.CloseIdleConnections)
	return h
}

// request builds a request to the hub; a non-empty auth becomes the Authorization header as it is.
func (h *harness) request(t *testing.T, method, path, auth string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, h.hub.URL+path, body)
	require.NoError(t, err)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

// answer is a whole response of the hub.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (h *harness) do(t *testing.T, req *http.Request) answer {
	t.Helper()
	resp, err := h.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return answer{status: resp.StatusCode, header: resp.Header, body: b}
}

// errorCode is the "error" of a JSON error answer.
func (a answer) errorCode(t *testing.T) string {
	t.Helper()
	var e errorBody
	require.NoError(t, json.Unmarshal(a.body, &e), "body %q", a.body)
	return e.Error
}

// callEntries are the gateway's "module call" log lines.
func (h *harness) callEntries() []observer.LoggedEntry {
	return h.logs.FilterMessage("module call").AllUntimed()
}

// requireNoSecrets fails if any log line holds one of secrets, in its message or in any field.
func (h *harness) requireNoSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	for _, e := range h.logs.AllUntimed() {
		text := e.Message
		for k, v := range e.ContextMap() {
			text += fmt.Sprintf(" %s=%v", k, v)
		}
		for _, s := range secrets {
			require.NotContains(t, text, s, "log line %q", e.Message)
		}
	}
}

// wait receives from ch, failing the test after failsafe.
func wait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(failsafe):
		require.FailNow(t, "timed out waiting for "+what)
	}
	var zero T
	return zero
}

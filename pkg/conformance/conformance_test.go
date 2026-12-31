package conformance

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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

const issuer = "https://hub.conformance.test"

func manifest() contract.Manifest {
	return contract.Manifest{
		Contract: 1, ID: "notes", Name: "Notes",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "note_list", Access: contract.AccessRead}, {Name: "note_add", Access: contract.AccessWrite}},
		Setup: []contract.SetupField{{Key: "greeting", Label: map[string]string{"en": "Greeting"}, Type: contract.FieldText}},
	}
}

// faults break one rule of the contract each.
type faults struct {
	healthNeedsIdentity bool
	statusUnsigned      bool
	statusAnyScope      bool
	acceptReplays       bool
	wrongReadOnly       bool
	missingTool         bool
	extraTool           bool
	setupMissingField   bool
	deleteOnce          bool
	jsonResponse        bool
	stateful            bool
	apiUnguarded        bool // the app API routes before it checks the identity
	publicUnguarded     bool // the public sub-path routes before it checks X-Hub-Public
	personUnguarded     bool // person delete takes any request
	personDeleteOnce    bool // person delete answers 404 the second time
	setupUnguarded      bool // setup takes any request
	setupStatusScope    bool // setup takes an identity of scope status too
	deleteUnguarded     bool // account delete takes any request
	// setupState, when set, is the setup state the module answers (its fields are filled in).
	setupState func() contract.SetupState
	// extra adds routes to the module's mux; guard wraps a handler in the verifier of a scope.
	extra func(mux *http.ServeMux, guard func(scope string, h http.Handler) http.Handler)
}

// module is a small module under test: the go-sdk behind contract.Verifier.
func module(t *testing.T, f faults) (*httptest.Server, *contract.Signer) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	newVerifier := func() *contract.Verifier {
		v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: "notes"})
		require.NoError(t, err)
		return v
	}
	shared := newVerifier()
	guard := func(scope string, h http.Handler) http.Handler {
		if f.acceptReplays {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				newVerifier().Middleware(scope)(h).ServeHTTP(w, r)
			})
		}
		return shared.Middleware(scope)(h)
	}

	srv := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	type in struct {
		Text string `json:"text,omitempty"`
	}
	handler := func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "note_list", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !f.wrongReadOnly}}, handler)
	if !f.missingTool {
		mcp.AddTool(srv, &mcp.Tool{Name: "note_add"}, handler)
	}
	if f.extraTool {
		mcp.AddTool(srv, &mcp.Tool{Name: "note_drop"}, handler)
	}
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: !f.stateful, JSONResponse: f.jsonResponse})

	var mu sync.Mutex
	deleted := 0
	mux := http.NewServeMux()
	health := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	if f.healthNeedsIdentity {
		health = guard(contract.ScopeStatus, health)
	}
	mux.Handle("GET /healthz", health)
	mux.Handle("/mcp", guard(contract.ScopeMCP, mcpHandler))
	status := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, contract.Status{Configured: true, Healthy: true})
	}))
	switch {
	case f.statusUnsigned:
	case f.statusAnyScope:
		status = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, s := range []string{contract.ScopeStatus, contract.ScopeMCP} {
				if _, _, err := shared.Authenticate(r.Clone(r.Context()), s); err == nil {
					writeJSON(w, contract.Status{})
					return
				}
			}
			w.WriteHeader(http.StatusUnauthorized)
		})
	default:
		status = guard(contract.ScopeStatus, status)
	}
	mux.Handle("GET "+contract.PathStatus, status)
	setup := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fields := map[string]bool{"greeting": false}
		if f.setupMissingField {
			fields = map[string]bool{}
		}
		st := contract.SetupState{Configured: true}
		if f.setupState != nil {
			st = f.setupState()
			fields["password"], fields["code"] = false, false
		}
		st.Fields = fields
		writeJSON(w, st)
	}))
	switch {
	case f.setupUnguarded:
	case f.setupStatusScope:
		setup = eitherScope(shared, setup, contract.ScopeSetup, contract.ScopeStatus)
	default:
		setup = guard(contract.ScopeSetup, setup)
	}
	mux.Handle("GET "+contract.PathSetup, setup)
	mux.Handle("PUT "+contract.PathSetup, setup)
	del := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		deleted++
		if f.deleteOnce && deleted > 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	if !f.deleteUnguarded {
		del = guard(contract.ScopeDelete, del)
	}
	mux.Handle("DELETE "+contract.PathAccount, del)
	personDeleted := 0
	person := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if c, ok := contract.ClaimsFromContext(r.Context()); ok && c.Subject != r.PathValue("person") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		personDeleted++
		if f.personDeleteOnce && personDeleted > 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	if !f.personUnguarded {
		person = guard(contract.ScopeDelete, person)
	}
	mux.Handle("DELETE "+contract.PathPerson, person)
	// The app API under /api: an identity of scope app before any routing, X-Hub-Public below /api/public/.
	api := http.NewServeMux()
	api.Handle("GET /api/v1/status", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"ok": "yes"})
	}))
	public := http.NewServeMux()
	public.Handle("GET /api/public/v1/calls/{call}", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"state": "ringing"})
	}))
	switch {
	case f.apiUnguarded:
		mux.Handle("/api/", api)
	default:
		mux.Handle("/api/", guard(contract.ScopeApp, api))
	}
	switch {
	case f.publicUnguarded:
		mux.Handle("/api/public/", public)
	default:
		mux.Handle("/api/public/", shared.PublicMiddleware()(public))
	}
	if f.extra != nil {
		f.extra(mux, guard)
	}
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, signer
}

// eitherScope lets a request through with a valid identity of any of scopes: a module that checks the scope wrongly.
func eitherScope(v *contract.Verifier, h http.Handler, scopes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, s := range scopes {
			if _, err := v.Verify(r, body, s); err == nil {
				r.Body = io.NopCloser(bytes.NewReader(body))
				h.ServeHTTP(w, r)
				return
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func run(t *testing.T, f faults) Report {
	t.Helper()
	return runWith(t, f, manifest())
}

func runWith(t *testing.T, f faults, m contract.Manifest) Report {
	t.Helper()
	ts, signer := module(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !f.healthNeedsIdentity {
		require.NoError(t, WaitHealthy(ctx, nil, ts.URL, m))
	}
	return Run(ctx, Config{BaseURL: ts.URL, Manifest: m, Signer: signer, Issuer: issuer})
}

func failed(r Report) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.Name)
		}
	}
	return out
}

func TestRunPasses(t *testing.T) {
	for name, f := range map[string]faults{
		"stateless SSE":  {},
		"stateless JSON": {jsonResponse: true},
		"stateful SSE":   {stateful: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := run(t, f)
			assert.True(t, r.OK(), r.String())
			assert.Len(t, r.Checks, 24)
			assert.Contains(t, r.String(), "24 passed, 0 failed")
		})
	}
}

func TestRunCatches(t *testing.T) {
	tests := []struct {
		name string
		f    faults
		want []string
	}{
		{"health needs identity", faults{healthNeedsIdentity: true}, []string{"health"}},
		{"status unsigned", faults{statusUnsigned: true}, []string{
			"refuse: unsigned status", "refuse: wrong key", "refuse: wrong iss", "refuse: wrong aud", "refuse: expired",
			"refuse: wrong htm", "refuse: wrong htu", "refuse: wrong scope on status", "refuse: replayed",
		}},
		{"status takes any scope", faults{statusAnyScope: true}, []string{"refuse: wrong scope on status"}},
		{"replays accepted", faults{acceptReplays: true}, []string{"refuse: replayed",
			"refuse: bad identities on setup get", "refuse: bad identities on setup put",
			"refuse: bad identities on account delete"}},
		{"read tool without readOnlyHint", faults{wrongReadOnly: true}, []string{"mcp: tools/list"}},
		{"tool missing", faults{missingTool: true}, []string{"mcp: tools/list"}},
		{"tool not in manifest", faults{extraTool: true}, []string{"mcp: tools/list"}},
		{"setup lacks a field", faults{setupMissingField: true}, []string{"setup: get", "setup: empty put"}},
		{"delete not idempotent", faults{deleteOnce: true}, []string{"delete: second"}},
		{"setup takes anything", faults{setupUnguarded: true}, []string{
			"refuse: bad identities on setup get", "refuse: bad identities on setup put",
		}},
		{"setup takes a status identity", faults{setupStatusScope: true}, []string{
			"refuse: bad identities on setup get", "refuse: bad identities on setup put",
		}},
		{"delete takes anything", faults{deleteUnguarded: true}, []string{"refuse: bad identities on account delete"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, tt.f)
			assert.False(t, r.OK())
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// TestRunWithAPI: the app API checks run only when the manifest declares http.api.
func TestRunWithAPI(t *testing.T) {
	m := manifest()
	m.HTTP.API = "/api"
	r := runWith(t, faults{}, m)
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 29)

	tests := []struct {
		name string
		f    faults
		want []string
	}{
		{"api routes first", faults{apiUnguarded: true}, []string{
			"refuse: unsigned api", "refuse: wrong scope on api", "refuse: app without app claim",
		}},
		{"public routes first", faults{publicUnguarded: true}, []string{"refuse: unsigned public"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, tt.f, m)
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// TestRunWithPersonDelete: the person delete checks run only when the manifest declares person_delete.
func TestRunWithPersonDelete(t *testing.T) {
	assert.True(t, run(t, faults{personUnguarded: true}).OK(), "not declared: not checked")

	m := manifest()
	m.PersonDelete = true
	r := runWith(t, faults{}, m)
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 28)

	tests := []struct {
		name string
		f    faults
		want []string
	}{
		{"person delete takes anything", faults{personUnguarded: true}, []string{
			"refuse: unsigned person delete", "refuse: wrong scope on person delete",
		}},
		{"person delete not idempotent", faults{personDeleteOnce: true}, []string{"person delete: second"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, tt.f, m)
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// TestIdentityRefusalsDetail: a hub-only endpoint's check names each bad identity that got through and its status.
func TestIdentityRefusalsDetail(t *testing.T) {
	detail := func(r Report, name string) string {
		for _, c := range r.Checks {
			if c.Name == name {
				return c.Detail
			}
		}
		return "no check " + name
	}
	r := run(t, faults{setupStatusScope: true})
	assert.Equal(t, "GET /hub/v1/setup let through: wrong scope (200)",
		detail(r, "refuse: bad identities on setup get"))
	assert.Equal(t, "PUT /hub/v1/setup let through: wrong scope (200)",
		detail(r, "refuse: bad identities on setup put"))

	r = run(t, faults{deleteUnguarded: true})
	assert.Equal(t, "DELETE /hub/v1/account let through: unsigned (204), wrong key (204), wrong iss (204), "+
		"wrong aud (204), expired (204), wrong htm (204), wrong htu (204), wrong bh (204), wrong scope (204), "+
		"replayed (204)", detail(r, "refuse: bad identities on account delete"))
}

func TestToolsListDetail(t *testing.T) {
	r := run(t, faults{wrongReadOnly: true, missingTool: true})
	for _, c := range r.Checks {
		if c.Name == "mcp: tools/list" {
			assert.Equal(t, "note_add is in the manifest but not listed; note_list has access read but no readOnlyHint true", c.Detail)
		}
	}
}

func TestRunWithoutSetup(t *testing.T) {
	ts, signer := module(t, faults{})
	m := manifest()
	m.Setup = nil
	r := Run(context.Background(), Config{BaseURL: ts.URL + "/", Manifest: m, Signer: signer, Issuer: issuer})
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 20)
	for _, c := range r.Checks {
		assert.False(t, strings.HasPrefix(c.Name, "setup"), c.Name)
		assert.NotContains(t, c.Name, "on setup")
	}
}

func TestRunConfigErrors(t *testing.T) {
	r := Run(context.Background(), Config{BaseURL: "http://127.0.0.1:1", Issuer: issuer})
	assert.False(t, r.OK())
	assert.Equal(t, []string{"setup"}, failed(r))
	assert.False(t, Report{}.OK(), "an empty report is not a pass")
}

func TestRunUnreachable(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	r := Run(context.Background(), Config{BaseURL: "http://127.0.0.1:1", Manifest: manifest(), Signer: contract.NewSigner(key), Issuer: issuer})
	assert.False(t, r.OK())
	for _, c := range r.Checks {
		assert.False(t, c.OK, c.Name)
	}
}

func TestWaitHealthyGivesUp(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	err := WaitHealthy(ctx, nil, ts.URL, manifest())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "503")
}

func TestFindAnswerSSE(t *testing.T) {
	body := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n" +
		": a comment\n" +
		"id: 7\ndata: {\"jsonrpc\":\"2.0\",\n" +
		"data: \"id\":3,\"result\":{\"ok\":true}}\n\n"
	a := answer{status: 200, header: http.Header{"Content-Type": {"text/event-stream"}}, body: []byte(body)}
	m, err := findAnswer(a, 3)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ok":true}`, string(m.Result))

	_, err = findAnswer(a, 4)
	require.Error(t, err)

	_, err = findAnswer(answer{header: http.Header{"Content-Type": {"text/plain"}}, body: []byte("x")}, 1)
	require.ErrorContains(t, err, "neither JSON nor SSE")
}

// sealKey is one sealing key for the package's tests: an RSA 3072 key takes a while to make.
var sealKey = func() *sealed.KeyPair {
	k, err := sealed.NewKeyPair()
	if err != nil {
		panic(err)
	}
	return k
}()

// steppedManifest is a person-scoped setup in two steps with a sealed field in the first.
func steppedManifest() contract.Manifest {
	m := manifest()
	m.PersonDelete = true
	m.SetupScope = contract.SetupScopePerson
	m.SetupSteps = []contract.SetupStep{{ID: "login", Note: map[string]string{"en": "Sign in"}}, {ID: "code"}}
	m.Setup = []contract.SetupField{
		{Key: "greeting", Label: map[string]string{"en": "Greeting"}, Type: contract.FieldText, Step: "login"},
		{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed, Step: "login"},
		{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Step: "code"},
	}
	m.SetupErrors = map[string]map[string]string{"invalid_code": {"en": "The code is wrong"}}
	return m
}

func answering(st contract.SetupState) faults {
	return faults{setupState: func() contract.SetupState { return st }}
}

// TestRunWithSetupKeys: the manifest, step and key checks run only for a manifest that uses the new setup keys, and
// catch an undeclared step, a missing or unusable key and a manifest that breaks the setup rules.
func TestRunWithSetupKeys(t *testing.T) {
	for _, name := range []string{"manifest: setup", "setup: step", "setup: key"} {
		for _, c := range run(t, faults{}).Checks {
			assert.NotEqual(t, name, c.Name, "a flat, account-scoped setup is checked as before")
		}
	}

	m := steppedManifest()
	key := sealKey.Public()
	for name, st := range map[string]contract.SetupState{
		"the first step, named":         {Step: "login", Key: &key},
		"the first step, unnamed":       {Key: &key},
		"a step without a sealed field": {Step: "code"},
	} {
		t.Run(name, func(t *testing.T) {
			r := runWith(t, answering(st), m)
			assert.True(t, r.OK(), r.String())
			assert.Len(t, r.Checks, 31)
		})
	}

	weak := key
	weak.Alg = "RSA-OAEP"
	noPerson := steppedManifest()
	noPerson.PersonDelete = false
	tests := []struct {
		name string
		m    contract.Manifest
		st   contract.SetupState
		want []string
	}{
		{"an undeclared step", m, contract.SetupState{Step: "elsewhere", Key: &key}, []string{"setup: step"}},
		{"no key at a sealed step", m, contract.SetupState{Step: "login"}, []string{"setup: key"}},
		{"an unusable key", m, contract.SetupState{Step: "login", Key: &weak}, []string{"setup: key"}},
		{"an unusable key at another step", m, contract.SetupState{Step: "code", Key: &weak}, []string{"setup: key"}},
		{"person scope without person_delete", noPerson, contract.SetupState{Key: &key}, []string{"manifest: setup"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, answering(tt.st), tt.m)
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// codeManifest is a setup in two steps whose second only shows a code, one the person types on another device.
func codeManifest() contract.Manifest {
	m := manifest()
	m.SetupSteps = []contract.SetupStep{{ID: "login"}, {ID: "link", Note: map[string]string{"en": "Type the code"}}}
	m.Setup = []contract.SetupField{
		{Key: "greeting", Label: map[string]string{"en": "Greeting"}, Type: contract.FieldText, Step: "login"},
		{Key: "pairing", Label: map[string]string{"en": "Pairing code"}, Type: contract.FieldCode, Step: "link"},
	}
	return m
}

// TestRunWithSetupCodes: a module that shows a code at its waiting step passes (its fields need not name the code
// field); the codes check runs only for a manifest with a code field and catches every code the hub would refuse.
func TestRunWithSetupCodes(t *testing.T) {
	for _, c := range run(t, faults{}).Checks {
		assert.NotEqual(t, "setup: codes", c.Name, "no code field, no codes check")
	}

	m := codeManifest()
	require.Empty(t, contract.Validate(m))
	for name, st := range map[string]contract.SetupState{
		"the waiting step shows its code": {Step: "link", Codes: map[string]string{"pairing": "AB12-CD34"}},
		"the waiting step, no code yet":   {Step: "link"},
		"the first step":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			r := runWith(t, answering(st), m)
			assert.True(t, r.OK(), r.String())
			assert.Contains(t, r.String(), "PASS setup: codes")
		})
	}

	for name, st := range map[string]contract.SetupState{
		"a key of no field":            {Step: "link", Codes: map[string]string{"elsewhere": "AB12"}},
		"a field the person types":     {Step: "login", Codes: map[string]string{"greeting": "AB12"}},
		"a code field of another step": {Codes: map[string]string{"pairing": "AB12"}},
		"lower case":                   {Step: "link", Codes: map[string]string{"pairing": "ab12"}},
		"too long":                     {Step: "link", Codes: map[string]string{"pairing": strings.Repeat("A", 33)}},
		"empty":                        {Step: "link", Codes: map[string]string{"pairing": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			r := runWith(t, answering(st), m)
			assert.Equal(t, []string{"setup: codes"}, failed(r), r.String())
			assert.NotContains(t, r.String(), "ab12", "the detail never repeats a code")
		})
	}
}

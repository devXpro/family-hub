//go:build integration

package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// The fixture module of the personal setup: a login and a sealed password, then a one-time code.
const (
	stepModule = "notes"
	goodCode   = "123456"
)

// stepManifest is examples/hello's manifest turned into a person-scoped setup in two steps with a sealed field.
func stepManifest(t *testing.T) contract.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", "hub-module.yaml"))
	require.NoError(t, err)
	m, err := contract.Parse(raw)
	require.NoError(t, err)
	m.ID, m.Name, m.Description = stepModule, "Notes", "A module whose login needs a one-time code"
	m.PersonDelete = true
	m.SetupScope = contract.SetupScopePerson
	m.SetupSteps = []contract.SetupStep{
		{ID: "login", Note: map[string]string{"en": "Sign in to the service"}},
		{ID: "code", Note: map[string]string{"en": "Enter the code the service sent you"}},
	}
	m.Setup = []contract.SetupField{
		{Key: "login", Label: map[string]string{"en": "Login"}, Type: contract.FieldText, Required: true, Step: "login"},
		{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed, Required: true,
			Step: "login"},
		{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Required: true, Step: "code"},
	}
	m.SetupErrors = map[string]map[string]string{
		"invalid_code": {"en": "The code is wrong"},
		"key_expired":  {"en": "The form expired, send it again"},
	}
	require.Empty(t, contract.Validate(m))
	return m
}

// stepPerson is one person's setup in the fixture module.
type stepPerson struct {
	login, code string
	password    []byte // opened from the sealed value
	err         string
}

// stepFixture is the fixture module: it verifies every identity itself, keys the setup by (account, person) and
// opens the sealed password with its key.
type stepFixture struct {
	key    *sealed.KeyPair
	mu     sync.Mutex
	people map[string]*stepPerson // account|person
}

func (f *stepFixture) state(p *stepPerson) contract.SetupState {
	st := contract.SetupState{Fields: map[string]bool{"login": false, "password": false, "code": false}}
	if p == nil {
		p = &stepPerson{}
	}
	st.Fields["login"], st.Fields["password"], st.Fields["code"] = p.login != "", p.password != nil, p.code != ""
	st.Error = p.err
	switch {
	case p.login == "" || p.password == nil:
		st.Step, st.Key = "login", new(f.key.Public())
	case p.code == "":
		st.Step = "code"
	default:
		st.Step, st.Configured = "code", true
	}
	return st
}

// opened returns the password the module opened for a person, or nil.
func (f *stepFixture) opened(acc core.AccountID, p core.PersonID) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.people[string(acc)+"|"+string(p)]; s != nil {
		return bytes.Clone(s.password)
	}
	return nil
}

func (f *stepFixture) serveSetup(w http.ResponseWriter, r *http.Request) {
	c, _ := contract.ClaimsFromContext(r.Context())
	k := c.Account + "|" + c.Subject
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPut {
		var req contract.SetupRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.put(k, c, req.Values)
	}
	writeFixtureJSON(w, f.state(f.people[k]))
}

// put applies one PUT: every key "" forgets the person; otherwise the sent keys of the current step.
func (f *stepFixture) put(k string, c contract.IdentityClaims, values map[string]string) {
	forget := len(values) > 0
	for _, v := range values {
		forget = forget && v == ""
	}
	if forget {
		delete(f.people, k)
		return
	}
	p := f.people[k]
	if p == nil {
		p = &stepPerson{}
		f.people[k] = p
	}
	p.err = ""
	if v, ok := values["login"]; ok {
		p.login = v
	}
	if v, ok := values["password"]; ok && v != "" {
		plain, err := sealed.Open(f.key, v, stepModule, c.Account, c.Subject, "password")
		switch {
		case err == nil:
			p.password = plain
		case errors.Is(err, sealed.ErrUnknownKey):
			p.err = "key_expired"
		default:
			p.err = "invalid_credentials"
		}
	}
	if v, ok := values["code"]; ok && v != "" {
		if v != goodCode {
			p.err = "invalid_code"
			return
		}
		p.code = v
	}
}

func writeFixtureJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// runStepFixture serves the fixture module in the test process on the hub's identity keys.
func runStepFixture(t *testing.T, jwks, issuer string) (*stepFixture, string) {
	t.Helper()
	key, err := sealed.NewKeyPair()
	require.NoError(t, err)
	f := &stepFixture{key: key, people: map[string]*stepPerson{}}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: stepModule})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	setup := v.Middleware(contract.ScopeSetup)(http.HandlerFunc(f.serveSetup))
	mux.Handle("GET "+contract.PathSetup, setup)
	mux.Handle("PUT "+contract.PathSetup, setup)
	mux.Handle("GET "+contract.PathStatus, v.Middleware(contract.ScopeStatus)(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			c, _ := contract.ClaimsFromContext(r.Context())
			f.mu.Lock()
			defer f.mu.Unlock()
			st := f.state(f.people[c.Account+"|"+c.Subject])
			writeFixtureJSON(w, contract.Status{Configured: st.Configured, Healthy: true})
		})))
	gone := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	mux.Handle("DELETE "+contract.PathAccount, v.Middleware(contract.ScopeDelete)(http.HandlerFunc(gone)))
	mux.Handle("DELETE "+contract.PathPerson, v.Middleware(contract.ScopeDelete)(http.HandlerFunc(gone)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

type stepSetup struct {
	Fields []struct {
		Key  string `json:"key"`
		Type string `json:"type"`
		Set  bool   `json:"set"`
		Step string `json:"step"`
	} `json:"fields"`
	Configured bool              `json:"configured"`
	Error      string            `json:"error"`
	Step       string            `json:"step"`
	Key        *contract.SealKey `json:"key"`
	Note       map[string]string `json:"note"`
	ErrorText  map[string]string `json:"error_text"`
}

// TestEndToEndPersonSetup drives the fixture module through the real hub: two people of one account each set up
// their own, a member included; a plaintext for a sealed field is refused; and a unique marker, sealed in the
// "browser" and submitted, reaches the module and appears nowhere in the hub's logs, its database (the audit
// included) or any answer.
func TestEndToEndPersonSetup(t *testing.T) {
	dep := admintest.NewDeployer()
	var fixture *stepFixture
	h := startHubWith(t, nil, fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		func(h *hub, cfg config.Config) {
			var upstream string
			fixture, upstream = runStepFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
			dep.SetInfo(deployapi.ModuleInfo{ID: stepModule, Repo: "github.com/example/notes", Path: "app",
				Commit: strings.Repeat("cd", 20), State: string(core.ModuleRunning), Upstream: upstream,
				Manifest: stepManifest(t), Since: time.Now().UTC()})
		})
	marker := "fh-marker-" + randHex(12)
	path := "/api/account/modules/" + stepModule + "/setup"

	// Alice, the owner, and Bob, a member of her family.
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	token := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(token)
	aliceMe := alice.register(h.device(), token, "Alice", "Family")
	alice.json(http.MethodPut, "/api/admin/modules/"+stepModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
	alice.json(http.MethodPost, "/api/account/modules/"+stepModule+"/enable", nil, http.StatusNoContent, nil)
	var invite struct {
		URL string `json:"url"`
	}
	alice.json(http.MethodPost, "/api/account/invites", map[string]string{"name": "Bob"}, http.StatusOK, &invite)
	inviteToken, ok := strings.CutPrefix(invite.URL, h.url+"/join#t=")
	require.True(t, ok, invite.URL)
	h.secret(inviteToken)
	bob := h.browser()
	bobMe := bob.register(h.device(), inviteToken, "Bob", "")
	require.Equal(t, aliceMe.Account.ID, bobMe.Account.ID)

	// The module list tells the web app the scope, the steps and the error texts.
	var acc struct {
		Modules []struct {
			ID          string                       `json:"id"`
			SetupScope  string                       `json:"setup_scope"`
			SetupSteps  []contract.SetupStep         `json:"setup_steps"`
			SetupErrors map[string]map[string]string `json:"setup_errors"`
		} `json:"modules"`
	}
	bob.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
	require.Len(t, acc.Modules, 1)
	assert.Equal(t, contract.SetupScopePerson, acc.Modules[0].SetupScope)
	assert.Len(t, acc.Modules[0].SetupSteps, 2)
	assert.Equal(t, "The code is wrong", acc.Modules[0].SetupErrors["invalid_code"]["en"])

	// setup sends one setup request as b and decodes the answer.
	setup := func(b *browser, method string, vals map[string]string) stepSetup {
		t.Helper()
		var body any
		if vals != nil {
			body = map[string]any{"values": vals}
		}
		var out stepSetup
		b.json(method, path, body, http.StatusOK, &out)
		return out
	}

	// Both start at the login step with the module's key.
	st := setup(alice, http.MethodGet, nil)
	assert.Equal(t, "login", st.Step)
	assert.Equal(t, "Sign in to the service", st.Note["en"])
	require.NotNil(t, st.Key)
	require.NoError(t, sealed.CheckKey(*st.Key))
	key := *st.Key

	// A plaintext for the sealed field never gets through.
	status, _, raw := alice.do(http.MethodPut, path, map[string]any{"values": map[string]string{
		"login": "alice", "password": marker}})
	assert.Equal(t, http.StatusBadRequest, status, "%s", raw)
	assert.Nil(t, fixture.opened(aliceMe.Account.ID, aliceMe.Person.ID))

	// Alice's browser seals the marker for her and submits it: the module opens it, the hub moves her on.
	value, err := sealed.Seal(key, []byte(marker), stepModule, string(aliceMe.Account.ID), string(aliceMe.Person.ID),
		"password")
	require.NoError(t, err)
	st = setup(alice, http.MethodPut, map[string]string{"login": "alice", "password": value})
	assert.Equal(t, "code", st.Step)
	assert.Nil(t, st.Key, "no key at a step without a sealed field")
	assert.Equal(t, []byte(marker), fixture.opened(aliceMe.Account.ID, aliceMe.Person.ID))

	// The same sealed value replayed by Bob does not open: the label binds it to Alice.
	st = setup(bob, http.MethodPut, map[string]string{"login": "bob", "password": value})
	assert.Equal(t, "login", st.Step)
	assert.Equal(t, "invalid_credentials", st.Error)
	assert.Nil(t, fixture.opened(bobMe.Account.ID, bobMe.Person.ID))

	// Bob, a member, sets up his own; Alice's state is untouched by it.
	bobValue, err := sealed.Seal(key, []byte("bob-"+marker), stepModule, string(bobMe.Account.ID),
		string(bobMe.Person.ID), "password")
	require.NoError(t, err)
	st = setup(bob, http.MethodPut, map[string]string{"password": bobValue})
	assert.Equal(t, "code", st.Step)
	st = setup(bob, http.MethodPut, map[string]string{"code": "000000"})
	assert.Equal(t, "invalid_code", st.Error)
	assert.Equal(t, map[string]string{"en": "The code is wrong"}, st.ErrorText)
	st = setup(bob, http.MethodPut, map[string]string{"code": goodCode})
	assert.True(t, st.Configured)
	st = setup(alice, http.MethodGet, nil)
	assert.Equal(t, "code", st.Step, "Alice still has her own step")
	assert.False(t, st.Configured)

	// Alice switches the module off for the family. Bob can no longer log in, but he can still sign out: the module
	// is listed for him in "leaving" until he does.
	type leaving struct {
		Modules []struct {
			ID string `json:"id"`
		} `json:"modules"`
		Leaving []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Hidden bool   `json:"hidden"`
		} `json:"leaving"`
	}
	alice.json(http.MethodPost, "/api/account/modules/"+stepModule+"/disable", nil, http.StatusNoContent, nil)
	var bobAcc leaving
	bob.json(http.MethodGet, "/api/account", nil, http.StatusOK, &bobAcc)
	assert.Empty(t, bobAcc.Modules, "a member sees the switched-on modules only")
	require.Len(t, bobAcc.Leaving, 1)
	assert.Equal(t, stepModule, bobAcc.Leaving[0].ID)
	assert.False(t, bobAcc.Leaving[0].Hidden)
	status, _, raw = bob.do(http.MethodPut, path, map[string]any{"values": map[string]string{"code": goodCode}})
	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(raw), `"error":"module_off"`)

	// Bob forgets himself: every key "". Alice keeps hers.
	st = setup(bob, http.MethodPut, map[string]string{"login": "", "password": "",
		"code": ""})
	assert.Equal(t, "login", st.Step)
	assert.False(t, st.Configured)
	assert.Nil(t, fixture.opened(bobMe.Account.ID, bobMe.Person.ID))
	assert.Equal(t, []byte(marker), fixture.opened(aliceMe.Account.ID, aliceMe.Person.ID))
	bobAcc = leaving{}
	bob.json(http.MethodGet, "/api/account", nil, http.StatusOK, &bobAcc)
	assert.Empty(t, bobAcc.Leaving, "signed out: the module is gone for Bob")
	assert.Empty(t, bobAcc.Modules)

	// The audit names who set up which fields, never a value.
	var audit []map[string]any
	alice.json(http.MethodGet, "/api/account/audit", nil, http.StatusOK, &audit)
	setups := 0
	for _, e := range audit {
		if e["action"] == "module.setup" {
			setups++
		}
	}
	assert.GreaterOrEqual(t, setups, 5)

	// Alice switches it on again and finishes her setup; then the superadmin (Alice too) hides the module from the
	// family. Alice can still sign out of it, and once she has, the module is gone for her.
	alice.json(http.MethodPost, "/api/account/modules/"+stepModule+"/enable", nil, http.StatusNoContent, nil)
	st = setup(alice, http.MethodPut, map[string]string{"code": goodCode})
	require.True(t, st.Configured)
	alice.json(http.MethodPut, "/api/admin/modules/"+stepModule+"/visibility",
		map[string]any{"all": false, "accounts": []string{}}, http.StatusOK, nil)
	var aliceAcc leaving
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &aliceAcc)
	assert.Empty(t, aliceAcc.Modules)
	require.Len(t, aliceAcc.Leaving, 1)
	assert.True(t, aliceAcc.Leaving[0].Hidden)
	bobAcc = leaving{}
	bob.json(http.MethodGet, "/api/account", nil, http.StatusOK, &bobAcc)
	assert.Empty(t, bobAcc.Leaving, "a hidden module never shows to someone not connected to it")
	status, _, _ = bob.do(http.MethodGet, path, nil)
	assert.Equal(t, http.StatusNotFound, status, "nor answers a setup read for them")
	// Alice reads her own state: it names the sign-out's keys.
	st = setup(alice, http.MethodGet, nil)
	assert.True(t, st.Configured)
	keys := make([]string, 0, len(st.Fields))
	for _, f := range st.Fields {
		keys = append(keys, f.Key)
	}
	assert.ElementsMatch(t, []string{"login", "password", "code"}, keys)
	status, _, raw = alice.do(http.MethodPut, path, map[string]any{"values": map[string]string{"code": goodCode}})
	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(raw), `"error":"module_off"`)
	st = setup(alice, http.MethodPut, map[string]string{"login": "", "password": "", "code": ""})
	assert.False(t, st.Configured)
	assert.Nil(t, fixture.opened(aliceMe.Account.ID, aliceMe.Person.ID))
	aliceAcc = leaving{}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &aliceAcc)
	assert.Empty(t, aliceAcc.Leaving)
	status, _, _ = alice.do(http.MethodPut, path, map[string]any{"values": map[string]string{"login": "",
		"password": "", "code": ""}})
	assert.Equal(t, http.StatusNotFound, status, "signed out of a hidden module: it is gone, as for anyone")
	status, _, _ = alice.do(http.MethodGet, path, nil)
	assert.Equal(t, http.StatusNotFound, status)

	// The marker and the sealed values appear nowhere: not in a log line, the database or any answer.
	needles := []string{marker, value, bobValue}
	logs := h.allLogs()
	db := h.dumpDatabase()
	answers := strings.Join(h.answers, "\n")
	for _, n := range needles {
		assert.NotContains(t, logs, n, "a log line")
		assert.NotContains(t, db, n, "the database")
		assert.NotContains(t, answers, n, "an answer")
	}
	assert.NotEmpty(t, db, "the dump reads the hub's database")
	assert.Contains(t, db, "module.setup", "the dump holds the audit")
}

// allLogs is every log line of the hub with its fields.
func (h *hub) allLogs() string {
	var b strings.Builder
	for _, e := range h.logs.All() {
		b.WriteString(e.Message)
		for k, v := range e.ContextMap() {
			fmt.Fprintf(&b, " %s=%v", k, v)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// dumpDatabase returns every document of the hub's database as extended JSON, one per line.
func (h *hub) dumpDatabase() string {
	h.t.Helper()
	ctx := h.t.Context()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(h.t, err)
	defer func() { _ = client.Disconnect(ctx) }()
	db := client.Database(h.db)
	names, err := db.ListCollectionNames(ctx, bson.D{})
	require.NoError(h.t, err)
	var b strings.Builder
	for _, name := range names {
		cur, err := db.Collection(name).Find(ctx, bson.D{})
		require.NoError(h.t, err)
		for cur.Next(ctx) {
			doc, err := bson.MarshalExtJSON(cur.Current, false, false)
			require.NoError(h.t, err)
			b.WriteString(name + " ")
			b.Write(doc)
			b.WriteString("\n")
		}
		require.NoError(h.t, cur.Err())
		_ = cur.Close(ctx)
	}
	return b.String()
}

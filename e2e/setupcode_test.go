//go:build integration

package e2e

import (
	"encoding/json"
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
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The fixture module of setup codes: a phone number, then a pairing code the person types on another device.
const codeModule = "pairing"

// codeModuleManifest is examples/hello's manifest turned into a person-scoped setup whose second step only shows a
// code (a waiting step).
func codeModuleManifest(t *testing.T) contract.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", "hub-module.yaml"))
	require.NoError(t, err)
	m, err := contract.Parse(raw)
	require.NoError(t, err)
	m.ID, m.Name, m.Description = codeModule, "Pairing", "A module linked by a code typed on another device"
	m.PersonDelete = true
	m.SetupScope = contract.SetupScopePerson
	m.SetupSteps = []contract.SetupStep{
		{ID: "phone", Note: map[string]string{"en": "Your phone number"}},
		{ID: "link", Note: map[string]string{"en": "Type this code on your other device"}},
	}
	m.Setup = []contract.SetupField{
		{Key: "phone", Label: map[string]string{"en": "Phone"}, Type: contract.FieldText, Required: true, Step: "phone"},
		{Key: "code", Label: map[string]string{"en": "Pairing code"}, Type: contract.FieldCode, Step: "link",
			Help: map[string]string{"en": "It works for a few minutes."}},
	}
	require.Empty(t, contract.Validate(m))
	return m
}

// codePerson is one person's setup in the fixture module.
type codePerson struct {
	phone, code string
	linked      bool
}

// codeFixture is the fixture module: it verifies every identity itself and keys the setup by (account, person). A
// phone number makes a fresh code; link stands for the other device taking it.
type codeFixture struct {
	mu      sync.Mutex
	people  map[string]*codePerson // account|person
	sawCode bool                   // a PUT ever carried the code field's key
}

func (f *codeFixture) state(p *codePerson) contract.SetupState {
	st := contract.SetupState{Fields: map[string]bool{"phone": false}, Step: "phone"}
	if p == nil || p.phone == "" {
		return st
	}
	st.Fields["phone"], st.Step = true, "link"
	if p.linked {
		st.Configured = true
		return st
	}
	st.Codes = map[string]string{"code": p.code}
	return st
}

func (f *codeFixture) serveSetup(w http.ResponseWriter, r *http.Request) {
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
		if _, ok := req.Values["code"]; ok {
			f.sawCode = true
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if v, ok := req.Values["phone"]; ok {
			if v == "" {
				delete(f.people, k) // the disconnect: every key but the code field's ""
			} else {
				f.people[k] = &codePerson{phone: v, code: "PX-" + strings.ToUpper(randHex(6))}
			}
		}
	}
	writeFixtureJSON(w, f.state(f.people[k]))
}

// link marks the code of a person as typed on the other device.
func (f *codeFixture) link(acc core.AccountID, p core.PersonID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.people[string(acc)+"|"+string(p)]; s != nil {
		s.linked = true
	}
}

// runCodeFixture serves the fixture module in the test process on the hub's identity keys.
func runCodeFixture(t *testing.T, jwks, issuer string) (*codeFixture, string) {
	t.Helper()
	f := &codeFixture{people: map[string]*codePerson{}}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: codeModule})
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

type codeSetup struct {
	Fields []struct {
		Key  string `json:"key"`
		Type string `json:"type"`
		Step string `json:"step"`
	} `json:"fields"`
	Configured bool              `json:"configured"`
	Step       string            `json:"step"`
	Note       map[string]string `json:"note"`
	Codes      map[string]string `json:"codes"`
}

// TestEndToEndSetupCode drives the fixture module through the real hub: the account lists it with has_setup; the
// owner sends a phone number and gets the module's code at the waiting step, again on every re-read and empty PUT; a
// write carrying the code field never reaches the module; the other device takes the code and the setup is done;
// with the module switched off, the disconnect (every key but the code's "") still goes through. The code appears in
// the answers only: in no log line, and nowhere in the database (the audit included).
func TestEndToEndSetupCode(t *testing.T) {
	dep := admintest.NewDeployer()
	var fixture *codeFixture
	h := startHubWith(t, nil, fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		func(h *hub, cfg config.Config) {
			var upstream string
			fixture, upstream = runCodeFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
			dep.SetInfo(deployapi.ModuleInfo{ID: codeModule, Repo: "github.com/example/pairing", Path: "app",
				Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
				Manifest: codeModuleManifest(t), Since: time.Now().UTC()})
		})
	path := "/api/account/modules/" + codeModule + "/setup"

	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	token := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(token)
	me := alice.register(h.device(), token, "Alice", "Family")
	alice.json(http.MethodPut, "/api/admin/modules/"+codeModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
	alice.json(http.MethodPost, "/api/account/modules/"+codeModule+"/enable", nil, http.StatusNoContent, nil)

	var acc struct {
		Modules []struct {
			ID       string `json:"id"`
			HasSetup *bool  `json:"has_setup"`
		} `json:"modules"`
	}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
	require.Len(t, acc.Modules, 1)
	require.NotNil(t, acc.Modules[0].HasSetup)
	assert.True(t, *acc.Modules[0].HasSetup)

	setup := func(method string, vals map[string]string) codeSetup {
		t.Helper()
		var body any
		if vals != nil {
			body = map[string]any{"values": vals}
		}
		var out codeSetup
		alice.json(method, path, body, http.StatusOK, &out)
		return out
	}

	st := setup(http.MethodGet, nil)
	assert.Equal(t, "phone", st.Step)
	assert.Nil(t, st.Codes)
	require.Len(t, st.Fields, 2)
	assert.Equal(t, contract.FieldCode, st.Fields[1].Type)

	// The phone number moves the setup to the waiting step, which shows the module's code.
	st = setup(http.MethodPut, map[string]string{"phone": "+48 600 000 000"})
	assert.Equal(t, "link", st.Step)
	assert.Equal(t, "Type this code on your other device", st.Note["en"])
	code := st.Codes["code"]
	require.True(t, contract.ValidSetupCode(code), code)

	// The apps read it again while they wait ("Check" too, a GET); a PUT with no values answers the same code.
	assert.Equal(t, code, setup(http.MethodGet, nil).Codes["code"])
	assert.Equal(t, code, setup(http.MethodPut, map[string]string{}).Codes["code"])

	// A write never carries the code field: refused before the module.
	for _, vals := range []map[string]string{{"code": code}, {"code": ""}, {"phone": "", "code": ""}} {
		status, _, raw := alice.do(http.MethodPut, path, map[string]any{"values": vals})
		assert.Equal(t, http.StatusBadRequest, status, "%s", raw)
		assert.Contains(t, string(raw), `"error":"invalid"`)
	}

	// The other device takes the code: the setup is done, and no code is shown any more.
	fixture.link(me.Account.ID, me.Person.ID)
	st = setup(http.MethodGet, nil)
	assert.True(t, st.Configured)
	assert.Nil(t, st.Codes)

	// Switched off for the family, the disconnect still goes through: every key but the code's "".
	alice.json(http.MethodPost, "/api/account/modules/"+codeModule+"/disable", nil, http.StatusNoContent, nil)
	status, _, raw := alice.do(http.MethodPut, path, map[string]any{"values": map[string]string{"phone": "+48 600"}})
	assert.Equal(t, http.StatusForbidden, status, "%s", raw)
	st = setup(http.MethodPut, map[string]string{"phone": ""})
	assert.False(t, st.Configured)
	assert.Equal(t, "phone", st.Step)
	var leaving struct {
		Leaving []struct {
			ID string `json:"id"`
		} `json:"leaving"`
	}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &leaving)
	assert.Empty(t, leaving.Leaving, "signed out: nothing left to leave")

	fixture.mu.Lock()
	sawCode := fixture.sawCode
	fixture.mu.Unlock()
	assert.False(t, sawCode, "no write with the code field reached the module")

	// The audit names the fields the person sent, never the code field; the code is in no log line and nowhere in
	// the database.
	var audit []map[string]any
	alice.json(http.MethodGet, "/api/account/audit", nil, http.StatusOK, &audit)
	var fields []string
	for _, e := range audit {
		if e["action"] == "module.setup" {
			detail, _ := e["detail"].(map[string]any)
			f, _ := detail["fields"].(string)
			fields = append(fields, f)
		}
	}
	assert.ElementsMatch(t, []string{"phone", "", "phone"}, fields)
	assert.NotContains(t, h.allLogs(), code, "a log line")
	db := h.dumpDatabase()
	assert.NotContains(t, db, code, "the database")
	assert.Contains(t, db, "module.setup", "the dump holds the audit")
}

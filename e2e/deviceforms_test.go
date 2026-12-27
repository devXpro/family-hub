//go:build integration

package e2e

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// cardsModule is the fixture module of the forms sealed to the device: its form add has a site and a login (text)
// and a password sealed to the device.
const cardsModule = "cards"

func cardsManifest(t *testing.T) contract.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", "hub-module.yaml"))
	require.NoError(t, err)
	m, err := contract.Parse(raw)
	require.NoError(t, err)
	m.ID, m.Name, m.Description, m.Notify = cardsModule, "Cards", "A module that keeps logins on the phone", nil
	m.Forms = map[string]contract.Form{"add": {Title: map[string]string{"en": "Add a login"},
		Fields: []contract.SetupField{
			{Key: "site", Label: map[string]string{"en": "Site"}, Type: contract.FieldText, Required: true,
				Autocomplete: contract.AutocompleteURL},
			{Key: "login", Label: map[string]string{"en": "Login"}, Type: contract.FieldText},
			{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed,
				Seal: contract.SealDevice, Required: true, Autocomplete: contract.AutocompleteCurrentPassword},
		}}}
	require.Empty(t, contract.Validate(m))
	return m
}

// cardsFixture is the module: it answers its form with a key it should not send (the hub drops it) and keeps every
// submission it gets, as a module would store the bundle.
type cardsFixture struct {
	mu      sync.Mutex
	submits []contract.FormRequest
	claims  []contract.IdentityClaims
	// bundle and values, once set, are offered with the form for the sealed prefill.
	bundle *contract.FormBundle
	values map[string]string
}

// offer makes the module offer b with the form, prefilled with values, as a module offers a stored bundle.
func (f *cardsFixture) offer(b *contract.FormBundle, values map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bundle, f.values = b, values
}

func runCardsFixture(t *testing.T, jwks, issuer string) (*cardsFixture, string) {
	t.Helper()
	f := &cardsFixture{}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: cardsModule})
	require.NoError(t, err)
	key, err := sealed.NewKeyPair()
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("GET "+contract.PathForm, v.Middleware(contract.ScopeForm)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			pub := key.Public()
			f.mu.Lock()
			st := contract.FormState{Key: &pub, Notice: "The password stays on your iPhone.", Values: f.values,
				Bundle: f.bundle}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(st)
		})))
	mux.Handle("POST "+contract.PathForm, v.Middleware(contract.ScopeForm)(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			var req contract.FormRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			c, _ := contract.ClaimsFromContext(r.Context())
			f.mu.Lock()
			f.submits = append(f.submits, req)
			f.claims = append(f.claims, c)
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"toast":"Login added"}`))
		})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *cardsFixture) got() ([]contract.FormRequest, []contract.IdentityClaims) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]contract.FormRequest(nil), f.submits...), append([]contract.IdentityClaims(nil), f.claims...)
}

// TestEndToEndDeviceForms: a form whose password is sealed to the device, through the real hub. Bob's app registers
// his iPhone with device keys made in software; the form it reads names the id of that key and carries no module
// key; the bundle it seals to its own key reaches the module exactly as sent, with the text fields in values and no
// password. A bundle sealed to a key that is not Bob's, one with no room for the text it binds, one over the size
// limit, a password in values and Alice's browser are refused before the module is asked. A bundle whose bound text
// differs from the values fits the hub's checks, and the phone refuses it at the confirmation (expect). The hub's
// logs and database hold no bundle and no password.
func TestEndToEndDeviceForms(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)

	dep := admintest.NewDeployer()
	var fixture *cardsFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",watchos:" + ringBundle + ".watchkitapp",
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(h *hub, cfg config.Config) {
		var upstream string
		fixture, upstream = runCardsFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: cardsModule, Repo: "github.com/example/cards", Path: "app",
			Commit: strings.Repeat("cd", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: cardsManifest(t), Since: time.Now().UTC()})
	})

	// Alice signs up in the browser, switches the module on and invites Bob, who signs up in the app.
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice.register(h.device(), setup, "Alice", "Example Family")
	alice.json(http.MethodPut, "/api/admin/modules/"+cardsModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
	alice.json(http.MethodPost, "/api/account/modules/"+cardsModule+"/enable", nil, http.StatusNoContent, nil)
	var invite struct {
		URL string `json:"url"`
	}
	alice.json(http.MethodPost, "/api/account/invites", map[string]string{"name": "Bob"}, http.StatusOK, &invite)
	inviteToken, ok := strings.CutPrefix(invite.URL, h.url+"/join#t=")
	require.True(t, ok, invite.URL)
	h.secret(inviteToken)

	phone := h.appClient()
	code, raw := phone.do(http.MethodPost, "/api/auth/register/begin",
		map[string]string{"token": inviteToken, "name": "Bob", "account_name": ""})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(t, json.Unmarshal(raw, &begun))
	d := h.device()
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	require.NoError(t, err)
	d.auth.Options.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/finish",
		map[string]any{"credential": json.RawMessage(cred), "session_transport": "header"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var signed struct {
		Session struct {
			Token string `json:"token"`
		} `json:"session"`
		signedIn
	}
	require.NoError(t, json.Unmarshal(raw, &signed))
	phone.token = signed.Session.Token
	h.secret(phone.token)
	acc, bob := string(signed.Account.ID), string(signed.Person.ID)

	const formPath = "/api/account/modules/" + cardsModule + "/forms/add"
	const addQuery = "?lang=en&section=&row=&action=add"
	var form struct {
		formJSON
		Device *struct {
			Agree []string `json:"agree"`
		} `json:"device"`
	}

	// Before his iPhone has keys, the form names none: the app asks him to set the phone up first.
	code, raw = phone.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.NoError(t, json.Unmarshal(raw, &form))
	require.NotNil(t, form.Device)
	assert.Empty(t, form.Device.Agree)

	// The app registers his iPhone with its two keys and their proof for this hub and device.
	const deviceID = "dBob-iPhone-e2e-00003"
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	sign, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	agree, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	signPub, agreePub := confirm.PublicKey(sign), agree.PublicKey().Bytes()
	proof, err := confirm.Sign(sign, confirm.KeysStatement(h.url, deviceID, signPub, agreePub))
	require.NoError(t, err)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "production", "voip_token": strings.Repeat("a4", 32),
		"alert_token": strings.Repeat("b4", 32), "seal_key": base64.StdEncoding.EncodeToString(sealKey),
		"name": "iPhone", "keys": map[string]string{"sign": confirm.Encode(signPub),
			"agree": confirm.Encode(agreePub), "proof": confirm.Encode(proof)}})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)

	// The form: the fields with their seal, the id of his key, no module key (no field is sealed to the module).
	code, raw = phone.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	form.Device = nil
	require.NoError(t, json.Unmarshal(raw, &form))
	require.NotNil(t, form.Device)
	assert.Equal(t, []string{confirm.KID(agreePub)}, form.Device.Agree)
	assert.Nil(t, form.Key, "the module's key is dropped: nothing here is sealed to the module")
	assert.NotContains(t, string(raw), confirm.Encode(agreePub), "an id, never the key")
	assert.Contains(t, string(raw), `"seal":"device"`)

	// The browser reads the same form without the ids (it shows "use the app") and may not send it.
	status, _, body := alice.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), `"device":{`)
	status, _, body = alice.do(http.MethodPost, formPath+"?lang=en", map[string]any{"section": "", "row": "",
		"action": "add", "values": map[string]string{"site": "https://login.example.com"}})
	require.Equal(t, http.StatusForbidden, status, "%s", body)
	assert.Contains(t, string(body), "device_required")

	// The app seals the password with the text fields bound in, to its own key, signs it with its local bundle key
	// (never registered with the hub), and sends the form.
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	password := "Password-marker-" + randHex(6)
	h.secret(password)
	values := map[string]string{"site": "https://login.example.com", "login": "bob@example.com"}
	sealFor := func(to []byte, bound map[string]string) string {
		t.Helper()
		v, err := confirm.SealBundle(bundleKey, to, confirm.Bundle{V: confirm.BundleVersion,
			Values: map[string]string{"password": password}, Bound: bound}, h.url, cardsModule, acc, bob, "add")
		require.NoError(t, err)
		h.secret(v)
		return v
	}
	post := func(values map[string]string, bundle string) (int, []byte) {
		t.Helper()
		return phone.do(http.MethodPost, formPath+"?lang=en", map[string]any{"section": "", "row": "",
			"action": "add", "values": values, "bundle": bundle})
	}
	bundle := sealFor(agreePub, values)
	code, raw = post(values, bundle)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	res, err := contract.ParseTabActionResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "Login added", res.Toast)
	assert.NotContains(t, string(raw), bundle)
	submits, claims := fixture.got()
	require.Len(t, submits, 1)
	assert.Equal(t, contract.FormRequest{Values: values, Action: "add", Bundle: bundle}, submits[0],
		"the bundle as the app sent it, the password in no value")
	assert.Equal(t, bob, claims[0].Subject)
	assert.Equal(t, contract.ScopeForm, claims[0].Scope)
	assert.Equal(t, confirm.KID(agreePub), confirm.BundleKID(submits[0].Bundle))

	// Refused before the module is asked, with nothing of the bundle in the answer.
	other, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	long := map[string]string{"site": "https://login.example.com/" + strings.Repeat("p", 400)}
	for name, tt := range map[string]struct {
		values map[string]string
		bundle string
	}{
		"a bundle sealed to a key that is not his": {values, sealFor(other.PublicKey().Bytes(), values)},
		"a bundle with no room for the text":       {long, sealFor(agreePub, map[string]string{"site": "x"})},
		"a bundle over the size limit":             {values, bundle + strings.Repeat("A", confirm.DeviceMaxValueLen)},
		"no bundle at all":                         {values, confirm.DevicePrefix + strings.Repeat("A", 22) + ".AAAA"},
		"an unsigned bundle":                       {values, bundle[:strings.LastIndex(bundle, ".")]},
		"the password in values":                   {map[string]string{"password": password}, bundle},
	} {
		code, raw := post(tt.values, tt.bundle)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", name, raw)
		assert.NotContains(t, string(raw), tt.bundle, name)
		assert.NotContains(t, string(raw), password, name)
	}
	submits, _ = fixture.got()
	assert.Len(t, submits, 1, "the module was asked once")

	// A bound site that is not the one sent fits the hub's checks: the hub cannot open a bundle. The phone opens it for
	// a confirmation whose expect names the site the module got, and refuses (failed/mismatch).
	misbound := sealFor(agreePub, map[string]string{"site": "https://evil.example.org", "login": "bob@example.com"})
	code, raw = post(values, misbound)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	submits, _ = fixture.got()
	require.Len(t, submits, 2)
	ownKey := confirm.PublicKey(bundleKey)
	opened, err := confirm.OpenBundle(agree, ownKey, submits[1].Bundle, h.url, cardsModule, acc, bob, "add")
	require.NoError(t, err)
	assert.False(t, confirm.CheckExpect(opened, map[string]string{"site": submits[1].Values["site"]}))
	opened, err = confirm.OpenBundle(agree, ownKey, submits[0].Bundle, h.url, cardsModule, acc, bob, "add")
	require.NoError(t, err)
	assert.True(t, confirm.CheckExpect(opened, map[string]string{"site": submits[0].Values["site"]}))
	assert.Equal(t, password, opened.Values["password"])

	// A forged bundle: someone with his public agree key (here taken from the test; on a real hub only the hub and
	// its database hold it) seals values of their own with his real binding and signs with a key of their own. The
	// hub checks the signature's shape only, so it passes the bundle on; his phone verifies with its own bundle key
	// and refuses it before opening anything.
	attacker, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	forged, err := confirm.SealBundle(attacker, agreePub, confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"password": "attacker's"}, Bound: values}, h.url, cardsModule, acc, bob, "add")
	require.NoError(t, err)
	code, raw = post(values, forged)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	submits, _ = fixture.got()
	require.Len(t, submits, 3)
	assert.Equal(t, forged, submits[2].Bundle, "the hub passes it on unchanged")
	_, err = confirm.OpenBundle(agree, ownKey, submits[2].Bundle, h.url, cardsModule, acc, bob, "add")
	require.ErrorIs(t, err, confirm.ErrSignature, "the phone refuses a bundle it did not sign")

	// The sealed prefill: the module offers the stored bundle with the form, prefilled with the text it got with it.
	// His app gets it byte for byte, the phone opens it next to exactly that text, and a browser never gets it.
	fixture.offer(&contract.FormBundle{Form: "add", Value: bundle}, values)
	code, raw = phone.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var offered struct {
		Bundle *contract.FormBundle `json:"bundle"`
		Fields []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"fields"`
	}
	require.NoError(t, json.Unmarshal(raw, &offered))
	require.NotNil(t, offered.Bundle)
	assert.Equal(t, contract.FormBundle{Form: "add", Value: bundle}, *offered.Bundle)
	prefilled := map[string]string{}
	for _, f := range offered.Fields {
		prefilled[f.Key] = f.Value
	}
	outcome, fill := confirm.Prefill(agree, ownKey, []string{confirm.KID(agreePub)}, cardsManifest(t).Forms["add"],
		prefilled, *offered.Bundle, h.url, cardsModule, acc, bob)
	assert.Equal(t, confirm.PrefillFill, outcome)
	assert.Equal(t, map[string]string{"password": password}, fill)
	status, _, body = alice.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), `"bundle"`, "a browser never gets one")
	fixture.offer(&contract.FormBundle{Form: "ghost", Value: bundle}, values) // dropped and logged by rule only
	code, raw = phone.do(http.MethodGet, formPath+addQuery, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.NotContains(t, string(raw), `"bundle"`)

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	assert.NotContains(t, logs, confirm.DevicePrefix, "no bundle in the logs")
	db := h.dumpDatabase()
	assert.NotContains(t, db, confirm.DevicePrefix, "no bundle in the database")
	assert.NotContains(t, db, password, "no password in the database")
	assert.NotContains(t, db, "bob@example.com", "no value of the form in the database")
}

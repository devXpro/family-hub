package tabs_test

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// The sealed prefill on the hub (docs/CONTRACT.md, "Sealed prefill"): a module's offered bundle reaches the app's
// session only, and only when its shape passes confirm.PrefillProblem; anything else is dropped and logged once per
// module, form and rule, never with the bundle.

var (
	pfText = func(key string) contract.SetupField {
		return contract.SetupField{Key: key, Label: map[string]string{"en": key}, Type: contract.FieldText}
	}
	pfDevice = func(key string) contract.SetupField {
		return contract.SetupField{Key: key, Label: map[string]string{"en": key}, Type: contract.FieldSealed, Seal: contract.SealDevice}
	}
)

// prefillModule deploys module "keys" with the forms add and edit (a site, a name, and a login and a password sealed to
// the device), pair (a device field next to a pins field) and note (no field sealed to the device).
func (e *env) prefillModule() {
	e.t.Helper()
	man := contract.Manifest{Contract: 1, ID: "keys", Name: "keys", Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_x", Title: "Read", Access: "read"}}, Tab: notesTab,
		Forms: map[string]contract.Form{
			"add":  {Title: map[string]string{"en": "Add"}, Fields: []contract.SetupField{pfText("site"), pfDevice("login"), pfDevice("password")}},
			"edit": {Title: map[string]string{"en": "Edit"}, Fields: []contract.SetupField{pfText("site"), pfText("alias"), pfDevice("login"), pfDevice("password")}},
			"pair": {Title: map[string]string{"en": "Pair"}, Fields: []contract.SetupField{pfDevice("secret"),
				{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Scan: contract.ScanQR, Pins: contract.PinsReceiver}}},
			"note": {Title: map[string]string{"en": "Note"}, Fields: []contract.SetupField{pfText("text")}},
		}}
	e.deploy(man, core.Visibility{All: true})
	e.enable("keys")
}

// prefillBundle seals a bundle of form "add" to agree, binding bound, with a throwaway bundle key: the hub cannot
// verify the signature, only its shape.
func prefillBundle(t *testing.T, agree *ecdh.PrivateKey, bound map[string]string, acc, person string) string {
	t.Helper()
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	v, err := confirm.SealBundle(bundleKey, agree.PublicKey().Bytes(), confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"login": "alice@example.com", "password": "correct horse"}, Bound: bound},
		publicURL, "keys", acc, person, "add")
	require.NoError(t, err)
	return v
}

func TestFormBundleReachesTheAppOnly(t *testing.T) {
	e := newEnv(t)
	e.prefillModule()
	app := e.appSession(e.owner)
	agree := e.hold(e.owner.ID)
	value := prefillBundle(t, agree, map[string]string{"site": "https://login.example.com", "alias": "work"},
		string(e.acc.ID), string(e.owner.ID))
	e.caller.state = contract.FormState{Values: map[string]string{"site": "https://login.example.com", "alias": "work"},
		Bundle: &contract.FormBundle{Form: "add", Value: value}}
	const path = "/api/account/modules/keys/forms/edit?section=s&row=r1&action=edit"

	w := e.do(http.MethodGet, path, nil, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Bundle *contract.FormBundle `json:"bundle"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, &contract.FormBundle{Form: "add", Value: value}, got.Bundle, "byte for byte, to the app")

	// A browser's session never gets one, and its answer is the one it got before bundles existed.
	browser := e.do(http.MethodGet, path, nil, e.session(e.owner))
	require.Equal(t, http.StatusOK, browser.Code, browser.Body.String())
	assert.NotContains(t, browser.Body.String(), "bundle")
	assert.NotContains(t, browser.Body.String(), value)
	e.caller.state.Bundle = nil
	before := e.do(http.MethodGet, path, nil, e.session(e.owner))
	assert.Equal(t, before.Body.String(), browser.Body.String())

	// A module that offers none: the app's answer has no bundle key at all.
	w = e.do(http.MethodGet, path, nil, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), `"bundle"`)

	// The hub never logs the bundle.
	for _, en := range e.logs.All() {
		assert.NotContains(t, en.Message, value)
		for _, v := range en.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), value)
		}
	}
}

func TestFormBundleDropRules(t *testing.T) {
	e := newEnv(t)
	e.prefillModule()
	app := e.appSession(e.owner)
	agree := e.hold(e.owner.ID)
	acc, person := string(e.acc.ID), string(e.owner.ID)
	good := prefillBundle(t, agree, map[string]string{"site": "https://login.example.com"}, acc, person)
	unsigned := good[:strings.LastIndex(good, ".")]
	long := "https://login.example.com/" + strings.Repeat("a", 400)
	tests := []struct {
		name   string
		form   string // the form opened
		values map[string]string
		bundle contract.FormBundle
		rule   string
	}{
		{"bundle.form is no form of the manifest", "edit", nil, contract.FormBundle{Form: "ghost", Value: good},
			confirm.PrefillRuleForm},
		{"bundle.form has no field sealed to the device", "edit", nil, contract.FormBundle{Form: "note", Value: good},
			confirm.PrefillRuleForm},
		{"the opened form has a pins field", "pair", nil, contract.FormBundle{Form: "add", Value: good},
			confirm.PrefillRuleOpened},
		{"the opened form has no field sealed to the device", "note", nil, contract.FormBundle{Form: "add", Value: good},
			confirm.PrefillRuleOpened},
		{"not a bundle string (unsigned)", "edit", nil, contract.FormBundle{Form: "add", Value: unsigned},
			confirm.PrefillRuleShape},
		{"a plaintext", "edit", nil, contract.FormBundle{Form: "add", Value: "hunter2"}, confirm.PrefillRuleShape},
		{"no room for the text the state prefills", "edit", map[string]string{"site": long},
			contract.FormBundle{Form: "add", Value: good}, confirm.PrefillRuleHolds},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.bundle
			e.caller.state = contract.FormState{Values: tt.values, Bundle: &b}
			for range 2 {
				w := e.do(http.MethodGet, "/api/account/modules/keys/forms/"+tt.form+"?action=edit", nil, "", asApp(app))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.NotContains(t, w.Body.String(), `"bundle"`, "dropped")
			}
			logged := 0
			for _, en := range e.logs.FilterMessageSnippet("offered a bundle").All() {
				if en.ContextMap()["form"] == tt.form && en.ContextMap()["rule"] == tt.rule {
					logged++
					assert.Equal(t, "keys", en.ContextMap()["module"])
					assert.NotContains(t, fmt.Sprint(en.ContextMap()), b.Value, "the rule, never the content")
				}
			}
			assert.Equal(t, 1, logged, "logged once per module, form and rule")
		})
	}
}

package tabs_test

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// loginForm is a form with every kind of field: a text with a hint, a datetime, and a sealed password.
var loginForm = contract.Form{
	Title:       map[string]string{"en": "Add a login", "de": "Login hinzufügen"},
	Description: map[string]string{"en": "Sealed on this device."},
	Submit:      map[string]string{"en": "Add"},
	Fields: []contract.SetupField{
		{Key: "site", Label: map[string]string{"en": "Site"}, Type: contract.FieldText, Required: true,
			Autocomplete: contract.AutocompleteURL},
		{Key: "until", Label: map[string]string{"en": "Until"}, Type: contract.FieldDatetime},
		{Key: "pin", Label: map[string]string{"en": "PIN"}, Type: contract.FieldSecret},
		{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed, Required: true,
			Autocomplete: contract.AutocompleteCurrentPassword},
	},
}

// sealedValue is a value of the sealed form (it opens with no key; the hub checks only the form).
var sealedValue = "sealed.v1.k1." + base64.RawURLEncoding.EncodeToString(make([]byte, 384))

// deviceForm has a field sealed to the device: its value travels in a bundle, never in values.
var deviceForm = contract.Form{
	Title: map[string]string{"en": "Add a card"},
	Fields: []contract.SetupField{
		{Key: "name", Label: map[string]string{"en": "Name"}, Type: contract.FieldText},
		{Key: "number", Label: map[string]string{"en": "Number"}, Type: contract.FieldSealed, Seal: contract.SealDevice},
	},
}

// formsModule deploys module id with a tab and the forms new_note (one text field), site_login (loginForm),
// device_card (deviceForm) and pair (one text field to scan, which pins a receiver).
func (e *env) formsModule(id string, vis core.Visibility) {
	e.t.Helper()
	man := contract.Manifest{Contract: 1, ID: id, Name: id, Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_x", Title: "Read", Access: "read"}}, Tab: notesTab,
		Forms: map[string]contract.Form{
			"new_note": {Title: map[string]string{"en": "New note"}, Fields: []contract.SetupField{
				{Key: "text", Label: map[string]string{"en": "Text"}, Type: contract.FieldText, Required: true}}},
			"site_login":  loginForm,
			"device_card": deviceForm,
			"pair": {Title: map[string]string{"en": "Pair"}, Fields: []contract.SetupField{
				{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Required: true,
					Scan: contract.ScanQR, Pins: contract.PinsReceiver}}},
		}}
	e.deploy(man, vis)
}

func TestGetForm(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.member)
	key := contract.SealKey{KID: "k1", Alg: "RSA-OAEP-256", SPKI: "AAAA"}
	e.caller.state = contract.FormState{Key: &key, Notice: "Saved on this phone.",
		Values: map[string]string{"site": "https://example.com", "until": "2026-12-12T09:00+01:00"}}

	w := e.do(http.MethodGet, "/api/account/modules/notes/forms/site_login?lang=de&section=mine&row=n1&action=edit", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	assert.JSONEq(t, `{"id":"site_login",
		"title":{"en":"Add a login","de":"Login hinzufügen"},"description":{"en":"Sealed on this device."},"submit":{"en":"Add"},
		"fields":[
		  {"key":"site","label":{"en":"Site"},"type":"text","required":true,"autocomplete":"url","value":"https://example.com"},
		  {"key":"until","label":{"en":"Until"},"type":"datetime","required":false,"value":"2026-12-12T09:00+01:00"},
		  {"key":"pin","label":{"en":"PIN"},"type":"secret","required":false},
		  {"key":"password","label":{"en":"Password"},"type":"sealed","required":true,"autocomplete":"current-password"}],
		"key":{"kid":"k1","alg":"RSA-OAEP-256","spki":"AAAA"},"notice":"Saved on this phone."}`, w.Body.String())

	require.Len(t, e.caller.forms, 1)
	call := e.caller.forms[0]
	assert.Equal(t, core.ModuleID("notes"), call.module)
	assert.Equal(t, "site_login", call.id)
	assert.Equal(t, loginForm, call.form, "the manifest's form")
	assert.Equal(t, contract.TabActionRequest{Section: "mine", Row: "n1", Action: "edit"}, call.opener)
	assert.Equal(t, e.member.ID, call.viewer.Person.ID, "the module is asked for the person who fills it in")
	assert.Equal(t, e.acc.ID, call.viewer.Account.ID)
	assert.Equal(t, "de", call.lang)

	// Opened by an action of the document; without a state from the module, the bare form.
	e.caller.state = contract.FormState{}
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?section=&row=&action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"new_note","title":{"en":"New note"},
		"fields":[{"key":"text","label":{"en":"Text"},"type":"text","required":true}]}`, w.Body.String())
	assert.Equal(t, contract.TabActionRequest{Action: "add"}, e.caller.forms[1].opener)
	assert.Equal(t, "en", e.caller.forms[1].lang, "no lang: English")

	// The query may leave the empty ids out.
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// A field sealed to the device carries its seal, so a client that cannot seal to a device draws nothing.
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/device_card?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"device_card","title":{"en":"Add a card"},
		"fields":[{"key":"name","label":{"en":"Name"},"type":"text","required":false},
		  {"key":"number","label":{"en":"Number"},"type":"sealed","required":false,"seal":"device"}]}`, w.Body.String())

	// A field to scan that pins a receiver carries both, for the app.
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/pair?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"pair","title":{"en":"Pair"},
		"fields":[{"key":"code","label":{"en":"Code"},"type":"text","required":true,"scan":"qr","pins":"receiver"}]}`,
		w.Body.String())
}

// TestGetFormDropsPinsPrefill: a module never prefills a field with pins (the phone keeps only what the person
// entered), so the hub drops the value, from any state the module sends, and logs it once per module, form and field.
func TestGetFormDropsPinsPrefill(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.member)
	const path = "/api/account/modules/notes/forms/pair?action=add"
	const bare = `{"id":"pair","title":{"en":"Pair"},
		"fields":[{"key":"code","label":{"en":"Code"},"type":"text","required":true,"scan":"qr","pins":"receiver"}]}`
	warned := func() int { return e.logs.FilterMessageSnippet("prefilled a pins field").Len() }

	e.caller.state = contract.FormState{Notice: "Scan the code.", Values: map[string]string{"code": "YWKM KTLR HZN7 PWC2"}}
	for range 2 {
		w := e.do(http.MethodGet, path, nil, tok)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.NotContains(t, w.Body.String(), "YWKM", "the prefill never reaches a client")
		assert.JSONEq(t, `{"id":"pair","title":{"en":"Pair"},"notice":"Scan the code.",
			"fields":[{"key":"code","label":{"en":"Code"},"type":"text","required":true,"scan":"qr","pins":"receiver"}]}`,
			w.Body.String())
	}
	assert.Equal(t, 1, warned(), "logged once")
	entry := e.logs.FilterMessageSnippet("prefilled a pins field").All()[0]
	assert.Equal(t, "notes", entry.ContextMap()["module"])
	assert.Equal(t, "pair", entry.ContextMap()["form"])
	assert.Equal(t, "code", entry.ContextMap()["field"])
	for _, en := range e.logs.All() {
		assert.NotContains(t, en.Message, "YWKM", "the log never carries the value")
		for _, v := range en.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), "YWKM")
		}
	}

	// An empty prefill is nothing to drop, and a form without a pins field keeps its prefill.
	e.caller.state = contract.FormState{Values: map[string]string{"code": ""}}
	w := e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, bare, w.Body.String())
	assert.Equal(t, 1, warned())
	e.caller.state = contract.FormState{Values: map[string]string{"text": "Milk"}}
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"value":"Milk"`)
}

// fakeKeys is a tabs.DeviceKeys: the agree key ids of each person's iPhones, or err.
type fakeKeys struct {
	mu   sync.Mutex
	kids map[core.PersonID][]string
	err  error
}

func (f *fakeKeys) AgreeKIDs(_ context.Context, _ core.AccountID, p core.PersonID) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.kids[p]), f.err
}

func (f *fakeKeys) HoldsAgreeKey(ctx context.Context, a core.AccountID, p core.PersonID, kid string) (bool, error) {
	kids, err := f.AgreeKIDs(ctx, a, p)
	return slices.Contains(kids, kid), err
}

// hold gives person p an iPhone with a fresh agree key and returns the key.
func (e *env) hold(p core.PersonID) *ecdh.PrivateKey {
	e.t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(e.t, err)
	e.keys.mu.Lock()
	defer e.keys.mu.Unlock()
	if e.keys.kids == nil {
		e.keys.kids = map[core.PersonID][]string{}
	}
	e.keys.kids[p] = append(e.keys.kids[p], confirm.KID(k.PublicKey().Bytes()))
	return k
}

// asApp sends a request with the app's session token and no browser headers.
func asApp(token string) reqOpt {
	return func(r *http.Request) {
		r.Header.Set("Authorization", "Session "+token)
		r.Header.Del("Origin")
		r.Header.Del("Sec-Fetch-Site")
	}
}

// TestGetFormSealedToTheDevice: the app gets the ids of the keys the hub takes a bundle sealed to, the person's
// iPhones'; a browser, and a form with no field sealed to the device, get none.
func TestGetFormSealedToTheDevice(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	app := e.appSession(e.owner)
	k1, k2 := e.hold(e.owner.ID), e.hold(e.owner.ID)
	e.hold(e.member.ID)
	want := []string{confirm.KID(k1.PublicKey().Bytes()), confirm.KID(k2.PublicKey().Bytes())}
	slices.Sort(want)
	e.keys.kids[e.owner.ID] = slices.Clone(want)
	const path = "/api/account/modules/notes/forms/device_card?action=add"

	w := e.do(http.MethodGet, path, nil, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	agree, err := json.Marshal(want)
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"device_card","title":{"en":"Add a card"},
		"fields":[{"key":"name","label":{"en":"Name"},"type":"text","required":false},
		  {"key":"number","label":{"en":"Number"},"type":"sealed","required":false,"seal":"device"}],
		"device":{"agree":`+string(agree)+`}}`, w.Body.String())

	// A person with no keys gets an empty list: the app tells them to set the phone up first.
	w = e.do(http.MethodGet, path, nil, "", asApp(e.appSession(e.person(e.acc, "Carlos", core.RoleMember))))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"device":{"agree":[]}`)

	// The browser shows "use the app" from the fields' seal: no ids.
	w = e.do(http.MethodGet, path, nil, e.session(e.owner))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), `"device":{`)

	// A form without such a field: nothing to seal to the device.
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), `"device":{`)

	// The keys cannot be read: an error, and no form.
	e.keys.err = errors.New("store down")
	w = e.do(http.MethodGet, path, nil, "", asApp(app))
	assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
}

// TestPostFormSealedToTheDevice: the hub takes a bundle from the person's app when it is sealed to one of the
// person's iPhones and has room for the text fields it binds, and passes it to the module as it came; it refuses
// anything else, and a form with such fields from a browser, before the module is asked, and never repeats a bundle.
func TestPostFormSealedToTheDevice(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	app := e.appSession(e.owner)
	mine, hers := e.hold(e.owner.ID), e.hold(e.member.ID)
	nobody, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	acc, person := string(e.acc.ID), string(e.owner.ID)
	// The phone's bundle key: the hub never knows it, so any well-formed signature passes it; the phone verifies.
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	seal := func(k *ecdh.PrivateKey, bound map[string]string, form string) string {
		t.Helper()
		v, err := confirm.SealBundle(bundleKey, k.PublicKey().Bytes(), confirm.Bundle{V: confirm.BundleVersion,
			Values: map[string]string{"number": "4111 1111 1111 1111"}, Bound: bound}, publicURL, "notes", acc, person,
			form)
		require.NoError(t, err)
		return v
	}
	good := seal(mine, map[string]string{"name": "Visa"}, "device_card")
	unsigned := good[:strings.LastIndex(good, ".")]
	zeroSig := unsigned + "." + confirm.Encode(make([]byte, confirm.SigLen))
	long := strings.Repeat("n", 300)
	const path = "/api/account/modules/notes/forms/device_card"
	add := func(values map[string]string, bundle string) map[string]any {
		return map[string]any{"values": values, "section": "", "row": "", "action": "add", "bundle": bundle}
	}
	// refused is a part of the 400's message, "" for a submission the module gets.
	tests := []struct {
		name    string
		body    map[string]any
		refused string
	}{
		{"text only", add(map[string]string{"name": "Visa"}, ""), ""},
		{"a bundle sealed to her iPhone", add(map[string]string{"name": "Visa"}, good), ""},
		{"a bundle that binds nothing", add(map[string]string{}, seal(mine, nil, "device_card")), ""},
		{"a bundle sealed to another person's iPhone", add(map[string]string{"name": "Visa"},
			seal(hers, map[string]string{"name": "Visa"}, "device_card")), "one of your iPhones"},
		{"a bundle sealed to a key nobody holds", add(map[string]string{"name": "Visa"},
			seal(nobody, map[string]string{"name": "Visa"}, "device_card")), "one of your iPhones"},
		{"a bundle with no room for the text it binds", add(map[string]string{"name": long},
			seal(mine, nil, "device_card")), "no room"},
		{"a signature the hub cannot check", add(map[string]string{"name": "Visa"}, zeroSig), ""},
		{"no bundle", add(map[string]string{"name": "Visa"}, "dsealed.v2.k1.AAAA.AAAA"), "at most 3072"},
		{"an unsigned bundle", add(map[string]string{"name": "Visa"}, unsigned), "<signature>"},
		{"a short signature", add(map[string]string{"name": "Visa"},
			unsigned+"."+confirm.Encode(make([]byte, confirm.SigLen-1))), "<signature>"},
		{"the old unsigned format", add(map[string]string{"name": "Visa"},
			strings.Replace(unsigned, confirm.DevicePrefix, "dsealed.v1.", 1)), "<signature>"},
		{"a bundle too long", add(map[string]string{"name": "Visa"}, good+strings.Repeat("A", 3072)), "at most 3072"},
		{"a value sealed to the module", add(map[string]string{"name": "Visa"}, sealedValue), "at most 3072"},
		{"a device field in values", add(map[string]string{"number": sealedValue}, good), "never in values"},
		{"an empty device field in values", add(map[string]string{"number": ""}, ""), "never in values"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(e.caller.submits)
			w := e.do(http.MethodPost, path, tt.body, "", asApp(app))
			if tt.refused == "" {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				require.Len(t, e.caller.submits, before+1)
				got := e.caller.submits[before].req
				assert.Equal(t, tt.body["bundle"], got.Bundle, "the bundle as it came")
				assert.Equal(t, tt.body["values"], got.Values)
				assert.NotContains(t, w.Body.String(), "dsealed", "the answer never repeats a bundle")
				return
			}
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "invalid", errOf(t, w).Error)
			assert.Contains(t, errOf(t, w).Message, tt.refused)
			assert.Len(t, e.caller.submits, before, "the module was not asked")
			if b, _ := tt.body["bundle"].(string); b != "" {
				assert.NotContains(t, w.Body.String(), b, "the answer never repeats a bundle")
			}
			assert.NotContains(t, w.Body.String(), long)
		})
	}

	// A browser sends nothing to such a form, not even its text fields.
	before := len(e.caller.submits)
	for _, body := range []map[string]any{add(map[string]string{"name": "Visa"}, ""),
		add(map[string]string{"name": "Visa"}, good)} {
		w := e.do(http.MethodPost, path, body, e.session(e.owner))
		require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Equal(t, "device_required", errOf(t, w).Error)
	}
	assert.Len(t, e.caller.submits, before, "the module was not asked")

	// A bundle for a form without a field sealed to the device, from the app.
	w := e.do(http.MethodPost, "/api/account/modules/notes/forms/new_note",
		map[string]any{"values": map[string]string{"text": "Milk"}, "action": "add",
			"bundle": seal(mine, map[string]string{"text": "Milk"}, "new_note")}, "", asApp(app))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, errOf(t, w).Message, "send no bundle")
	assert.Len(t, e.caller.submits, before)

	// The keys cannot be read: an error, the module is not asked.
	e.keys.err = errors.New("store down")
	w = e.do(http.MethodPost, path, add(map[string]string{"name": "Visa"}, good), "", asApp(app))
	assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.Len(t, e.caller.submits, before)

	for _, en := range e.logs.All() {
		assert.NotContains(t, en.Message, "dsealed")
		for k, v := range en.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), "dsealed", "field %s", k)
			assert.NotContains(t, fmt.Sprint(v), "Visa", "field %s", k)
		}
	}
}

func TestFormRefusals(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.module("plain", core.Visibility{All: true}, nil)
	e.module("tabonly", core.Visibility{All: true}, notesTab)
	e.formsModule("other-only", core.Visibility{Accounts: []core.AccountID{"acc_other"}})
	e.formsModule("off", core.Visibility{All: true})
	for _, m := range []core.ModuleID{"notes", "plain", "tabonly", "other-only"} {
		e.enable(m)
	}
	tok := e.session(e.member)
	body := map[string]any{"values": map[string]string{"text": "x"}, "section": "", "row": "", "action": "add"}

	tests := []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{"a module that does not exist", "/api/account/modules/nobody/forms/new_note", 404, "not_found"},
		{"a bad id", "/api/account/modules/NOT_VALID/forms/new_note", 404, "not_found"},
		{"a module without a tab", "/api/account/modules/plain/forms/new_note", 404, "not_found"},
		{"a module without the form", "/api/account/modules/tabonly/forms/new_note", 404, "not_found"},
		{"a form the module does not declare", "/api/account/modules/notes/forms/other", 404, "not_found"},
		{"a form id of another shape", "/api/account/modules/notes/forms/New-Note", 404, "not_found"},
		{"a module hidden from the account", "/api/account/modules/other-only/forms/new_note", 404, "not_found"},
		{"a module switched off", "/api/account/modules/off/forms/new_note", 403, "module_off"},
	}
	for _, tt := range tests {
		t.Run("get "+tt.name, func(t *testing.T) {
			w := e.do(http.MethodGet, tt.path+"?section=&row=&action=add", nil, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
		t.Run("post "+tt.name, func(t *testing.T) {
			w := e.do(http.MethodPost, tt.path, body, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
	}

	for name, query := range map[string]string{
		"no action":             "",
		"section without a row": "?section=s&row=&action=add",
		"row without a section": "?section=&row=r&action=add",
		"a slash in the action": "?section=&row=&action=a/b",
		"an id of 129":          "?section=" + strings.Repeat("a", 129) + "&row=r&action=a",
	} {
		t.Run("get, ids: "+name, func(t *testing.T) {
			w := e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note"+query, nil, tok)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "invalid", errOf(t, w).Error)
		})
	}
	assert.Empty(t, e.caller.forms, "none of them reached the module")
	assert.Empty(t, e.caller.submits)

	t.Run("a hidden module looks like one that does not exist", func(t *testing.T) {
		a := e.do(http.MethodGet, "/api/account/modules/other-only/forms/new_note?action=add", nil, tok)
		b := e.do(http.MethodGet, "/api/account/modules/nobody/forms/new_note?action=add", nil, tok)
		assert.Equal(t, b.Code, a.Code)
		assert.Equal(t, b.Body.String(), a.Body.String())
	})
	t.Run("no session", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized,
			e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, "").Code)
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodPost, "/api/account/modules/notes/forms/new_note", body, "").Code)
	})
}

func TestPostForm(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.member)
	doc := sampleDoc()
	e.caller.result = contract.TabActionResult{Toast: "Added", Document: &doc}
	const path = "/api/account/modules/notes/forms/site_login"
	values := map[string]string{"site": "https://example.com", "until": "2026-12-12T09:00:00+01:00", "pin": "",
		"password": sealedValue}

	w := e.do(http.MethodPost, path+"?lang=pt-BR",
		map[string]any{"values": values, "section": "", "row": "", "action": "add"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var res contract.TabActionResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, e.caller.result, res)
	require.Len(t, e.caller.submits, 1)
	call := e.caller.submits[0]
	assert.Equal(t, "site_login", call.id)
	assert.Equal(t, loginForm, call.form)
	assert.Equal(t, contract.FormRequest{Values: values, Action: "add"}, call.req)
	assert.Equal(t, e.member.ID, call.viewer.Person.ID)
	assert.Equal(t, "pt-BR", call.lang)

	// A row's action, values left out, and a module that answers nothing to show: {}.
	e.caller.result = contract.TabActionResult{}
	w = e.do(http.MethodPost, path, map[string]any{"section": "mine", "row": "n1", "action": "edit"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{}`, w.Body.String())
	assert.Equal(t, contract.TabActionRequest{Section: "mine", Row: "n1", Action: "edit"},
		contract.TabActionRequest{Section: e.caller.submits[1].req.Section, Row: e.caller.submits[1].req.Row,
			Action: e.caller.submits[1].req.Action})
	assert.Empty(t, e.caller.submits[1].req.Values)

	// The module's refusal: its sentence at its field, with its code.
	for _, r := range []contract.FormRefusal{
		{Error: contract.FormErrorKeyExpired, Message: "The form expired. Send it again.", Field: "password"},
		{Message: "That is not a web address.", Field: "site"},
		{Error: "busy", Message: "Try again in a minute."},
	} {
		e.caller.submitErr = &gateway.FormRefusal{Module: "notes", Status: 400, FormRefusal: r}
		w = e.do(http.MethodPost, path, map[string]any{"values": values, "action": "add"}, tok)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		want := map[string]string{"error": "form_refused", "message": r.Message}
		if r.Field != "" {
			want["field"] = r.Field
		}
		if r.Error != "" {
			want["code"] = r.Error
		}
		raw, err := json.Marshal(want)
		require.NoError(t, err)
		assert.JSONEq(t, string(raw), w.Body.String())
	}

	// The same for a refusal to open the form.
	e.caller.formErr = &gateway.FormRefusal{Module: "notes", Status: 404,
		FormRefusal: contract.FormRefusal{Error: "gone", Message: "This note no longer exists."}}
	w = e.do(http.MethodGet, path+"?section=mine&row=n9&action=edit", nil, tok)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.JSONEq(t, `{"error":"form_refused","message":"This note no longer exists.","code":"gone"}`, w.Body.String())
}

func TestPostFormValues(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.owner)
	const path = "/api/account/modules/notes/forms/site_login"
	form := func(values map[string]string) map[string]any {
		return map[string]any{"values": values, "section": "", "row": "", "action": "add"}
	}
	tests := []struct {
		name   string
		body   any
		status int
	}{
		{"every field", form(map[string]string{"site": "x", "until": "2026-12-12T09:00Z", "pin": "1234",
			"password": sealedValue}), 200},
		{"empty values", form(map[string]string{"site": "", "until": "", "pin": "", "password": ""}), 200},
		{"no values", form(nil), 200},
		{"a value of 4 KiB", form(map[string]string{"site": strings.Repeat("é", contract.FormMaxValueBytes/2)}), 200},
		{"a datetime without seconds", form(map[string]string{"until": "2026-12-12T09:00-05:00"}), 200},
		{"extra fields", map[string]any{"values": map[string]string{}, "action": "add", "x": 1}, 200},
		{"an unknown key", form(map[string]string{"nickname": "x"}), 400},
		{"a key of another form", form(map[string]string{"text": "x"}), 400},
		{"a value above 4 KiB", form(map[string]string{"site": strings.Repeat("x", contract.FormMaxValueBytes+1)}), 400},
		{"a plaintext for a sealed field", form(map[string]string{"password": "hunter2"}), 400},
		{"a sealed value with a bad kid", form(map[string]string{"password": strings.Replace(sealedValue, "k1", "k/1", 1)}), 400},
		{"a datetime without an offset", form(map[string]string{"until": "2026-12-12T09:00"}), 400},
		{"a date only", form(map[string]string{"until": "2026-12-12"}), 400},
		{"a datetime in words", form(map[string]string{"until": "tomorrow at nine"}), 400},
		{"a value that is a number", `{"values":{"site":1},"action":"add"}`, 400},
		{"values as a list", `{"values":["x"],"action":"add"}`, 400},
		{"no action", map[string]any{"values": map[string]string{}}, 400},
		{"a section without a row", map[string]any{"values": map[string]string{}, "section": "s", "action": "a"}, 400},
		{"not an object", `[]`, 400},
		{"not JSON", `{"values":`, 400},
		{"too big", `{"values":{"site":"` + strings.Repeat("a", 300<<10) + `"}}`, 413},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(e.caller.submits)
			w := e.do(http.MethodPost, path, tt.body, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.status != http.StatusOK {
				assert.Equal(t, "invalid", errOf(t, w).Error)
				assert.Len(t, e.caller.submits, before, "the module was not asked")
				assert.NotContains(t, w.Body.String(), "hunter2", "the answer never repeats a value")
				assert.NotContains(t, w.Body.String(), "tomorrow")
			}
		})
	}
	t.Run("not application/json", func(t *testing.T) {
		w := e.do(http.MethodPost, path, `{"values":{},"action":"add"}`, tok, func(r *http.Request) {
			r.Header.Set("Content-Type", "text/plain")
		})
		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	})
}

func TestPostFormNeedsCSRFChecks(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.owner)
	body := map[string]any{"values": map[string]string{"text": "x"}, "action": "add"}
	const path = "/api/account/modules/notes/forms/new_note"
	for name, opt := range map[string]reqOpt{
		"no CSRF header":    func(r *http.Request) { r.Header.Del(gatekeeper.Brand.CSRFHeader) },
		"another origin":    func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"a cross-site POST": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		t.Run(name, func(t *testing.T) {
			w := e.do(http.MethodPost, path, body, tok, opt)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		})
	}
	assert.Empty(t, e.caller.submits, "no module was asked")
	assert.Equal(t, http.StatusOK, e.do(http.MethodPost, path, body, tok).Code)
}

// TestFormLimits: a form's POST counts against the per-person write limit, like a tab action; its GET shares the
// person's tab reads.
func TestFormLimits(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	e.caller.doc = sampleDoc()
	tok := e.session(e.owner)
	body := map[string]any{"values": map[string]string{"text": "x"}, "action": "add"}
	codes := map[int]int{}
	for range 100 {
		codes[e.do(http.MethodPost, "/api/account/modules/notes/forms/new_note", body, tok).Code]++
	}
	assert.InDelta(t, 60, codes[http.StatusOK], 2, "%v", codes)
	assert.Equal(t, 100, codes[http.StatusOK]+codes[http.StatusTooManyRequests], "%v", codes)

	e.frozen = time.Unix(1_800_000_000, 0)
	for i := range 10 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code, "read %d", i)
	}
	for i := range 10 {
		require.Equal(t, http.StatusOK,
			e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, tok).Code, "form %d", i)
	}
	w := e.do(http.MethodGet, "/api/account/modules/notes/forms/new_note?action=add", nil, tok)
	require.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, "rate_limited", errOf(t, w).Error)
	assert.Equal(t, http.StatusTooManyRequests, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code,
		"the tab and its forms share one bucket")
	assert.Len(t, e.caller.forms, 10, "the refused read did not reach the module")
}

func TestFormUpstreamFailures(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.owner)
	body := map[string]any{"values": map[string]string{"text": "x"}, "action": "add"}
	const path = "/api/account/modules/notes/forms/new_note"

	e.caller.formErr = &gateway.UpstreamError{Module: "notes", Status: 500, Err: errors.New("secret detail of the module")}
	e.caller.submitErr = e.caller.formErr
	w := e.do(http.MethodGet, path+"?action=add", nil, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, errBody{Error: "upstream", Message: "the module notes did not answer", Module: "notes"}, errOf(t, w))
	assert.NotContains(t, w.Body.String(), "secret detail")
	w = e.do(http.MethodPost, path, body, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "upstream", errOf(t, w).Error)

	e.caller.formErr = fmt.Errorf("module notes: %w", core.ErrNotFound)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodGet, path+"?action=add", nil, tok).Code)
}

// TestFormValuesStayOutOfLogs: nothing the person sends in a form reaches a log line of the hub.
func TestFormValuesStayOutOfLogs(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	tok := e.session(e.owner)
	const marker = "MARKER-7f3a-value"
	e.do(http.MethodPost, "/api/account/modules/notes/forms/site_login",
		map[string]any{"values": map[string]string{"site": marker, "pin": marker}, "action": "add"}, tok)
	e.do(http.MethodPost, "/api/account/modules/notes/forms/site_login",
		map[string]any{"values": map[string]string{"password": marker}, "action": "add"}, tok)
	require.Len(t, e.caller.submits, 1)
	for _, en := range e.logs.All() {
		assert.NotContains(t, en.Message, marker)
		for k, v := range en.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), marker, "field %s", k)
		}
	}
}

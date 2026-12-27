package conformance

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// formFaults break one rule of the forms each.
type formFaults struct {
	unsigned   bool   // GET /hub/v1/forms/{form} takes any request
	tabScope   bool   // ... takes scope tab too
	formOnTab  bool   // GET /hub/v1/tab takes scope form too
	body       string // overrides the answer of GET /hub/v1/forms/{form}
	status     int
	noKey      bool // the sealed form's state carries no key
	badKey     bool // ... a key no client may seal to
	tabBody    string
	seenTarget *[]string // records the request targets of the forms
}

const formsTabJSON = `{"version":1,"actions":[{"id":"add","title":"Add","form":"new_note","icon":"plus"}],
"sections":[{"id":"s","rows":[{"id":"r:1","title":"A note","actions":[{"id":"edit","title":"Edit","form":"site_login"}]}]}]}`

func formsManifest() contract.Manifest {
	m := manifest()
	m.Tab = &contract.Tab{Title: map[string]string{"en": "Notes"}, Icon: "list"}
	m.Forms = map[string]contract.Form{
		"new_note": {Title: map[string]string{"en": "New note"}, Fields: []contract.SetupField{
			{Key: "text", Label: map[string]string{"en": "Text"}, Type: contract.FieldText, Required: true},
			{Key: "when", Label: map[string]string{"en": "When"}, Type: contract.FieldDatetime}}},
		"site_login": {Title: map[string]string{"en": "Add a login"}, Fields: []contract.SetupField{
			{Key: "site", Label: map[string]string{"en": "Site"}, Type: contract.FieldText},
			{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed}}},
	}
	return m
}

func formsModule(f formFaults) faults {
	var mu sync.Mutex
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		either := func(scopes []string, h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body) // each scope's guard reads the body again (the identity binds its hash)
				for _, s := range scopes {
					rec := &probe{ResponseWriter: w}
					again := r.Clone(r.Context())
					again.Body = io.NopCloser(bytes.NewReader(body))
					guard(s, h).ServeHTTP(rec, again)
					if rec.code != http.StatusUnauthorized {
						return
					}
				}
				w.WriteHeader(http.StatusUnauthorized)
			})
		}
		tab := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			body := formsTabJSON
			if f.tabBody != "" {
				body = f.tabBody
			}
			_, _ = io.WriteString(w, body)
		})
		tabScopes := []string{contract.ScopeTab}
		if f.formOnTab {
			tabScopes = append(tabScopes, contract.ScopeForm)
		}
		mux.Handle("GET "+contract.PathTab, either(tabScopes, tab))

		form := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if f.seenTarget != nil {
				mu.Lock()
				*f.seenTarget = append(*f.seenTarget, r.URL.RequestURI())
				mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			if f.status != 0 {
				w.WriteHeader(f.status)
			}
			if f.body != "" {
				_, _ = io.WriteString(w, f.body)
				return
			}
			st := contract.FormState{}
			if r.PathValue("form") == "site_login" && !f.noKey {
				key := sealKey.Public()
				if f.badKey {
					key.SPKI = key.SPKI[:40]
				}
				st.Key = &key
			}
			_ = json.NewEncoder(w).Encode(st)
		})
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			switch {
			case f.unsigned:
				mux.Handle(method+" "+contract.PathForm, form)
			case f.tabScope:
				mux.Handle(method+" "+contract.PathForm, either([]string{contract.ScopeForm, contract.ScopeTab}, form))
			default:
				mux.Handle(method+" "+contract.PathForm, guard(contract.ScopeForm, form))
			}
		}
	}}
}

func TestRunForms(t *testing.T) {
	var targets []string
	r := runWith(t, formsModule(formFaults{seenTarget: &targets}), formsManifest())
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 24+4+5)
	for _, name := range []string{"refuse: unsigned form", "refuse: wrong scope on form", "refuse: wrong scope on form post", "refuse: form scope on tab",
		"form: get new_note", "form: get site_login"} {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}
	assert.Contains(t, targets, "/hub/v1/forms/new_note?section=&row=&action=add", "opened by the document's action")
	assert.Contains(t, targets, "/hub/v1/forms/site_login?section=s&row=r:1&action=edit", "opened by the row's action")

	t.Run("a form no action of the tab opens", func(t *testing.T) {
		var targets []string
		r := runWith(t, formsModule(formFaults{seenTarget: &targets, tabBody: goodTabJSON}), formsManifest())
		assert.True(t, r.OK(), r.String())
		assert.Contains(t, targets, "/hub/v1/forms/new_note?section=&row=&action=conformance")
	})
	t.Run("a refusal to open the form passes", func(t *testing.T) {
		r := runWith(t, formsModule(formFaults{status: http.StatusNotFound,
			body: `{"error":"gone","message":"No such action."}`}), formsManifest())
		assert.True(t, r.OK(), r.String())
	})
	t.Run("a form sealed to the device needs no key", func(t *testing.T) {
		m := formsManifest()
		login := m.Forms["site_login"]
		login.Fields = []contract.SetupField{
			{Key: "site", Label: map[string]string{"en": "Site"}, Type: contract.FieldText},
			{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed,
				Seal: contract.SealDevice}}
		m.Forms["site_login"] = login
		r := runWith(t, formsModule(formFaults{noKey: true}), m)
		assert.True(t, r.OK(), r.String())
	})
	t.Run("a form with scan and pins passes", func(t *testing.T) {
		m := formsManifest()
		note := m.Forms["new_note"]
		note.Fields = []contract.SetupField{{Key: "text", Label: map[string]string{"en": "Code"}, Type: contract.FieldText,
			Required: true, Scan: contract.ScanQR, Pins: contract.PinsReceiver}}
		m.Forms["new_note"] = note
		r := runWith(t, formsModule(formFaults{}), m)
		assert.True(t, r.OK(), r.String())
	})
	t.Run("without forms, no form checks", func(t *testing.T) {
		m := formsManifest()
		m.Forms = nil
		r := runWith(t, formsModule(formFaults{unsigned: true, tabBody: goodTabJSON}), m)
		assert.True(t, r.OK(), r.String())
		assert.NotContains(t, r.String(), "form")
	})
}

func TestRunCatchesForms(t *testing.T) {
	tests := []struct {
		name string
		f    formFaults
		want []string
	}{
		{"form unsigned", formFaults{unsigned: true}, []string{"refuse: unsigned form", "refuse: wrong scope on form",
			"refuse: wrong scope on form post"}},
		{"form takes the tab scope", formFaults{tabScope: true}, []string{"refuse: wrong scope on form",
			"refuse: wrong scope on form post"}},
		{"tab takes the form scope", formFaults{formOnTab: true}, []string{"refuse: form scope on tab"}},
		{"a sealed form without a key", formFaults{noKey: true}, []string{"form: get site_login"}},
		{"a key no client may seal to", formFaults{badKey: true}, []string{"form: get site_login"}},
		{"a prefilled sealed field", formFaults{body: `{"values":{"password":"x"}}`},
			[]string{"form: get new_note", "form: get site_login"}}, // new_note has no such key either
		{"a state that is no JSON", formFaults{body: `nope`}, []string{"form: get new_note", "form: get site_login"}},
		{"a 500", formFaults{status: 500, body: `{}`}, []string{"form: get new_note", "form: get site_login"}},
		{"a 4xx without a message", formFaults{status: 400, body: `{"error":"x"}`},
			[]string{"form: get new_note", "form: get site_login"}},
		{"a tab action naming an undeclared form", formFaults{
			tabBody: `{"version":1,"actions":[{"id":"add","title":"Add","form":"nope"}]}`}, []string{"tab: get"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, formsModule(tt.f), formsManifest())
			assert.False(t, r.OK())
			got := failed(r)
			assert.Equal(t, tt.want, got, r.String())
			require.NotContains(t, r.String(), "sealed.v1", "a detail never quotes a sealed value")
		})
	}
	t.Run("a prefilled datetime without an offset", func(t *testing.T) {
		r := runWith(t, formsModule(formFaults{body: `{"values":{"when":"2026-12-12T09:00"}}`}), formsManifest())
		assert.Contains(t, failed(r), "form: get new_note")
		assert.True(t, strings.Contains(r.String(), "value"), r.String())
	})
	t.Run("a prefilled pins field", func(t *testing.T) {
		m := formsManifest()
		note := m.Forms["new_note"]
		note.Fields = []contract.SetupField{{Key: "text", Label: map[string]string{"en": "Code"}, Type: contract.FieldText,
			Required: true, Scan: contract.ScanQR, Pins: contract.PinsReceiver}}
		m.Forms["new_note"] = note
		r := runWith(t, formsModule(formFaults{body: `{"values":{"text":"YWKM KTLR HZN7 PWC2"}}`}), m)
		assert.Contains(t, failed(r), "form: get new_note")
		assert.Contains(t, r.String(), "a module never prefills it")
		assert.NotContains(t, r.String(), "YWKM", "a detail never quotes the value")

		// An empty value is no prefill.
		r = runWith(t, formsModule(formFaults{body: `{"values":{"text":""}}`}), m)
		assert.NotContains(t, failed(r), "form: get new_note", r.String())
	})
}

// TestRunCatchesBadBundles: a form state that offers a bundle the hub would drop (docs/CONTRACT.md, "Sealed prefill")
// fails its form check; one the hub passes on does not.
func TestRunCatchesBadBundles(t *testing.T) {
	m := formsManifest()
	login := m.Forms["site_login"]
	login.Fields = []contract.SetupField{login.Fields[0], {Key: "password", Label: map[string]string{"en": "Password"},
		Type: contract.FieldSealed, Seal: contract.SealDevice}}
	m.Forms["site_login"] = login
	agree, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	good, err := confirm.SealBundle(bundleKey, agree.PublicKey().Bytes(), confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"password": "x"}}, "https://hub.example.test", "school", "acc_1", "per_1", "site_login")
	require.NoError(t, err)
	state := func(form, value string) string {
		raw, err := json.Marshal(contract.FormState{Bundle: &contract.FormBundle{Form: form, Value: value}})
		require.NoError(t, err)
		return string(raw)
	}
	tests := []struct {
		name string
		body string
		want []string
	}{
		{"a good bundle, offered with a form without a field sealed to the device too", state("site_login", good),
			[]string{"form: get new_note"}},
		{"a bundle of a form the manifest does not declare", state("ghost", good),
			[]string{"form: get new_note", "form: get site_login"}},
		{"a bundle of a form without a field sealed to the device", state("new_note", good),
			[]string{"form: get new_note", "form: get site_login"}},
		{"no bundle string", state("site_login", good[:strings.LastIndex(good, ".")]),
			[]string{"form: get new_note", "form: get site_login"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, formsModule(formFaults{body: tt.body}), m)
			assert.Equal(t, tt.want, failed(r), r.String())
			assert.NotContains(t, r.String(), good[:40], "a detail never quotes the bundle")
		})
	}
}

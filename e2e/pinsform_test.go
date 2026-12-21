//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

// pairerModule is the fixture module of a form with a pins field that a module must never prefill.
const pairerModule = "pairer"

// pairedCode is the fingerprint the misbehaving module prefills; it must reach no client and no log.
const pairedCode = "YWKM KTLR HZN7 PWC2"

func pairerManifest(t *testing.T) contract.Manifest {
	t.Helper()
	m := cardsManifest(t)
	m.ID, m.Name, m.Description = pairerModule, "Pairer", "A module that pairs a receiver"
	m.Forms = map[string]contract.Form{"pair": {Title: map[string]string{"en": "Pair"},
		Fields: []contract.SetupField{{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText,
			Required: true, Scan: contract.ScanQR, Pins: contract.PinsReceiver}}}}
	require.Empty(t, contract.Validate(m))
	return m
}

// TestEndToEndPinsPrefill: a module that prefills its pins field is heard by the real hub and the value goes no
// further. The app and the browser read the field with its scan and pins and no value, the hub logs the module, the
// form and the field once, and never the value.
func TestEndToEndPinsPrefill(t *testing.T) {
	dep := admintest.NewDeployer()
	h := startHubWith(t, nil, fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		func(h *hub, cfg config.Config) {
			v, err := contract.NewVerifier(contract.VerifierConfig{
				JWKSFile: filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), Issuer: h.url, ModuleID: pairerModule})
			require.NoError(t, err)
			mux := http.NewServeMux()
			mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
			mux.Handle("GET "+contract.PathForm, v.Middleware(contract.ScopeForm)(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(contract.FormState{Values: map[string]string{"code": pairedCode}})
				})))
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			dep.SetInfo(deployapi.ModuleInfo{ID: pairerModule, Repo: "github.com/example/pairer", Path: "app",
				Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: srv.URL,
				Manifest: pairerManifest(t), Since: time.Now().UTC()})
		})

	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice.register(h.device(), setup, "Alice", "Example Family")
	alice.json(http.MethodPut, "/api/admin/modules/"+pairerModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
	alice.json(http.MethodPost, "/api/account/modules/"+pairerModule+"/enable", nil, http.StatusNoContent, nil)

	const path = "/api/account/modules/" + pairerModule + "/forms/pair?lang=en&section=&row=&action=add"
	for range 2 {
		var form formJSON
		status, _, body := alice.do(http.MethodGet, path, nil)
		require.Equal(t, http.StatusOK, status, "%s", body)
		require.NoError(t, json.Unmarshal(body, &form))
		require.Len(t, form.Fields, 1)
		assert.Equal(t, "code", form.Fields[0].Key)
		assert.Equal(t, "qr", form.Fields[0].Scan)
		assert.Equal(t, "receiver", form.Fields[0].Pins)
		assert.Empty(t, form.Fields[0].Value, "the module's prefill of a pins field is dropped")
		assert.NotContains(t, string(body), "YWKM")
	}

	logs := h.allLogs()
	assert.Equal(t, 1, strings.Count(logs, "prefilled a pins field"), "logged once: %s", logs)
	assert.Contains(t, logs, "module="+pairerModule)
	assert.Contains(t, logs, "form=pair")
	assert.NotContains(t, logs, "YWKM", "the value is in no log")
}

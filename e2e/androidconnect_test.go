//go:build integration

package e2e

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
)

// androidDigest is the signing digest of TestEndToEndAndroidAppConnect's Android app: the SHA-256 of "a", no real
// app's.
const androidDigest = "CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB"

// TestEndToEndAndroidAppConnect: a hub that serves an Android app (its applicationId in FH_APP_BUNDLES, its signing
// digest in FH_APP_ANDROID_CERT_DIGESTS) through the real graph: discovery adds android_key_attestation to the
// iPhone's document, the hub fetches the revocation list from its source (a fake Google here, never the real one),
// serves the Digital Asset Links and tells the web the app runs on Android. At the app connect exchange an Android
// body that proves nothing is refused like an iPhone's, and leaves the code alive: the exchange then still takes the
// iPhone app's attestation, which needs a real iPhone, so here it is refused the same way.
func TestEndToEndAndroidAppConnect(t *testing.T) {
	var fetched atomic.Int32
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write([]byte(`{"entries": {"2c8cdddfd5e03bfc": {"status": "REVOKED"}}}`))
	}))
	t.Cleanup(google.Close)

	dep := admintest.NewDeployer()
	h := startHubWith(t, map[string]string{
		"FH_APP_BUNDLES": "ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp," +
			"android:org.example.familyapp",
		"FH_APP_ANDROID_CERT_DIGESTS": strings.ToLower(strings.ReplaceAll(androidDigest, ":", "")),
	}, fx.Options(
		fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		fx.Supply(gatekeeper.AndroidStatusSource{URL: google.URL, Client: google.Client()}),
	), func(*hub, config.Config) {})
	b := h.browser()

	// Discovery: the iPhone's keys, and the Android app's.
	var doc struct {
		Gatekeeper map[string]json.RawMessage `json:"gatekeeper"`
		App        json.RawMessage            `json:"app"`
	}
	b.json(http.MethodGet, "/.well-known/family-hub", nil, http.StatusOK, &doc)
	for _, key := range []string{"app_connect", "app_attest", "android_key_attestation"} {
		assert.JSONEq(t, "true", string(doc.Gatekeeper[key]), key)
	}
	assert.JSONEq(t, `{"scheme":"familyhub","app_store_url":null}`, string(doc.App))

	// The revocation list is fetched at start, from the source the hub was given.
	require.Eventually(t, func() bool {
		return strings.Contains(h.allLogs(), "Google's attestation status list loaded")
	}, 10*time.Second, 20*time.Millisecond)
	assert.Positive(t, fetched.Load())

	// The Digital Asset Links, as Google's verifier wants them: 200 at the exact path, JSON.
	code, header, body := b.do(http.MethodGet, "/.well-known/assetlinks.json", nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Equal(t, "application/json", header.Get("Content-Type"))
	assert.JSONEq(t, `[{"relation":["delegate_permission/common.handle_all_urls"],"target":{"namespace":"android_app",
		"package_name":"org.example.familyapp","sha256_cert_fingerprints":["`+androidDigest+`"]}}]`, string(body))
	code, _, _ = b.do(http.MethodGet, "/.well-known/apple-app-site-association", nil)
	assert.Equal(t, http.StatusNotFound, code, "the AASA stays FH_APPLE_APP_IDS's")

	// The web knows the app runs on Android too.
	code, _, body = b.do(http.MethodGet, "/connect-app", nil)
	require.Equal(t, http.StatusOK, code, "the SPA is built (make web) before the e2e tests")
	assert.Contains(t, string(body), `<meta name="fh-app-scheme" content="familyhub" />`+
		`<meta name="fh-app-name" content="Family Hub AI" /><meta name="fh-app-android" content="on" /></head>`)

	// The Android app's Custom Tab gets /connect-app although Chrome marks it cross-site; another app's does not.
	for referrer, want := range map[string]int{
		"android-app://org.example.familyapp/":   http.StatusOK,
		"android-app://org.example.otherapp/":    http.StatusForbidden,
		"https://org.example.familyapp.example/": http.StatusForbidden,
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.url+"/connect-app", nil)
		require.NoError(t, err)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Referer", referrer)
		resp, err := (&http.Client{Transport: h.transport()}).Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, want, resp.StatusCode, referrer)
		assert.Equal(t, "Sec-Fetch-Site, Sec-Fetch-Mode, Sec-Fetch-Dest, Referer", resp.Header.Get("Vary"), referrer)
	}

	// Alice approves a connection on the web page.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	b.register(h.device(), setup, "Alice", "Example Family")
	verifier, challenge := pkce()
	h.secret(verifier)
	var approved struct {
		Code string `json:"code"`
	}
	b.json(http.MethodPost, "/api/me/app-connect", map[string]string{"challenge": challenge}, http.StatusCreated, &approved)
	h.secret(approved.Code)

	// An Android app's exchange that proves nothing is refused, whatever it holds.
	cert := base64.RawURLEncoding.EncodeToString([]byte("not a certificate"))
	phone := h.appClient()
	for name, body := range map[string]map[string]any{
		"no chain":           {"code": approved.Code, "verifier": verifier, "attestation_format": "android-key"},
		"garbage chain":      {"code": approved.Code, "verifier": verifier, "attestation_format": "android-key", "certificate_chain": []string{cert, cert}},
		"a one-entry chain":  {"code": approved.Code, "verifier": verifier, "attestation_format": "android-key", "certificate_chain": []string{cert}},
		"an unknown format":  {"code": approved.Code, "verifier": verifier, "attestation_format": "tpm"},
		"Apple's fields too": {"code": approved.Code, "verifier": verifier, "attestation_format": "android-key", "certificate_chain": []string{cert, cert}, "key_id": "AAAA", "attestation": "AAAA"},
	} {
		code, raw := phone.do(http.MethodPost, "/api/auth/app-connect/token", body)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", name, raw)
		assert.Contains(t, string(raw), "attestation_invalid", "%s: %s", name, raw)
	}
	assert.Contains(t, h.allLogs(), "format=android-key", "the gatekeeper's refusal names the format")

	// The iPhone's exchange is as on a hub without Android: no attestation, or garbage, is refused the same way.
	for name, body := range map[string]map[string]string{
		"no attestation": {"code": approved.Code, "verifier": verifier},
		"garbage":        {"code": approved.Code, "verifier": verifier, "key_id": "AAAA", "attestation": "AAAA"},
	} {
		code, raw := phone.do(http.MethodPost, "/api/auth/app-connect/token", body)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", name, raw)
		assert.Contains(t, string(raw), "attestation_invalid", "%s: %s", name, raw)
	}

	assert.NotContains(t, h.allLogs(), approved.Code)
}

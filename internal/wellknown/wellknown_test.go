package wellknown

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
)

var (
	appIDs = []string{"ABCDE12345.com.example.familyhub", "Z9Y8X7W6V5.com.example.familyhub"}
	links  = core.AppLinks{AppleAppIDs: appIDs, Scheme: "familyhub",
		AppStoreURL: "https://apps.apple.com/app/id1234567890"}
	gkPart = &Gatekeeper{NativeLevel: 1, PublicURL: "https://hub.example.com", RPID: "hub.example.com",
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true, AppConnect: true,
		AppAttest: true}
)

// engine is the hub's real engine (its middlewares, its JSON 404 and Gin's trailing-slash rule) with rt's routes.
func engine(t *testing.T, rt core.RouteRegistrar) *gin.Engine {
	t.Helper()
	return httpx.NewEngine([]core.RouteRegistrar{rt}, core.Site{PublicURL: "https://hub.example.com",
		RPID: "hub.example.com", ClientIP: core.ClientIPRemote}, httpx.Config{}, nil, nil)
}

func routes(t *testing.T, o Options) *gin.Engine {
	t.Helper()
	rt, err := New(o)
	require.NoError(t, err)
	return engine(t, rt)
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// notServed is the engine's JSON 404 for a route it does not have.
func notServed(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"error":"not_found","message":"no such route"}`, rec.Body.String())
}

func TestAASA(t *testing.T) {
	h := routes(t, Options{Name: "Family Hub", Links: links})
	rec := do(h, http.MethodGet, AASAPath)
	require.Equal(t, http.StatusOK, rec.Code, "the exact path answers at once: Apple's CDN follows no redirect")
	assert.Empty(t, rec.Header().Get("Location"))
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=300", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.JSONEq(t, `{
		"applinks": {"details": [{
			"appIDs": ["ABCDE12345.com.example.familyhub", "Z9Y8X7W6V5.com.example.familyhub"],
			"components": [{"/": "/join", "comment": "invites, device links and recovery links"}]
		}]},
		"webcredentials": {"apps": ["ABCDE12345.com.example.familyhub", "Z9Y8X7W6V5.com.example.familyhub"]}
	}`, rec.Body.String())

	// Exactly one component, the /join path with any fragment: no "#" or "?" key narrows it.
	var doc struct {
		AppLinks struct {
			Details []struct {
				Components []map[string]string `json:"components"`
			} `json:"details"`
		} `json:"applinks"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
	require.Len(t, doc.AppLinks.Details, 1)
	require.Len(t, doc.AppLinks.Details[0].Components, 1)
	assert.NotContains(t, doc.AppLinks.Details[0].Components[0], "#")
	assert.NotContains(t, doc.AppLinks.Details[0].Components[0], "?")

	head := do(h, http.MethodHead, AASAPath)
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, "application/json", head.Header().Get("Content-Type"))

	// Nothing but GET and HEAD.
	notServed(t, do(h, http.MethodPost, AASAPath))
}

func TestAASANotConfigured(t *testing.T) {
	for name, l := range map[string]core.AppLinks{
		"nothing set":       {},
		"links without ids": {Scheme: "familyhub", AppStoreURL: "https://apps.apple.com/app/id1234567890"},
		"an empty id list":  {AppleAppIDs: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			h := routes(t, Options{Name: "Family Hub", Links: l})
			notServed(t, do(h, http.MethodGet, AASAPath))
			notServed(t, do(h, http.MethodHead, AASAPath))
		})
	}
}

// android is the tests' Android app: a made-up applicationId and digests.
var android = core.AndroidApp{Package: "org.example.familyapp", CertDigests: []string{
	"CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB",
	"3E:23:E8:16:00:39:59:4A:33:89:4F:65:64:E1:B1:34:8B:BD:7A:00:88:D4:2C:4A:CB:73:EE:AE:D5:9C:00:9D",
}}

// TestAssetLinks: the Android app's Digital Asset Links, by the AASA's rules: GET and HEAD, application/json, the
// exact path with no redirect, the same Cache-Control; one statement for the app's links, nothing for credentials.
func TestAssetLinks(t *testing.T) {
	h := routes(t, Options{Name: "Family Hub", Links: links, Android: android})
	rec := do(h, http.MethodGet, AssetLinksPath)
	require.Equal(t, http.StatusOK, rec.Code, "Google's verifier follows no redirect")
	assert.Empty(t, rec.Header().Get("Location"))
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=300", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.JSONEq(t, `[{
		"relation": ["delegate_permission/common.handle_all_urls"],
		"target": {
			"namespace": "android_app",
			"package_name": "org.example.familyapp",
			"sha256_cert_fingerprints": [
				"CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB",
				"3E:23:E8:16:00:39:59:4A:33:89:4F:65:64:E1:B1:34:8B:BD:7A:00:88:D4:2C:4A:CB:73:EE:AE:D5:9C:00:9D"
			]
		}
	}]`, rec.Body.String())

	head := do(h, http.MethodHead, AssetLinksPath)
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, "application/json", head.Header().Get("Content-Type"))
	notServed(t, do(h, http.MethodPost, AssetLinksPath))
	notServed(t, do(h, http.MethodGet, "/.well-known/assetlinks"))

	// The AASA is the iPhone's own business: the Android app neither adds to it nor needs it.
	assert.Equal(t, do(routes(t, Options{Name: "Family Hub", Links: links}), http.MethodGet, AASAPath).Body.String(),
		do(h, http.MethodGet, AASAPath).Body.String())
	notServed(t, do(routes(t, Options{Name: "Family Hub", Android: android}), http.MethodGet, AASAPath))
}

func TestAssetLinksNotConfigured(t *testing.T) {
	for name, a := range map[string]core.AndroidApp{
		"nothing set":            {},
		"an applicationId alone": {Package: "org.example.familyapp"},
		"digests alone":          {CertDigests: android.CertDigests},
	} {
		t.Run(name, func(t *testing.T) {
			h := routes(t, Options{Name: "Family Hub", Links: links, Android: a})
			notServed(t, do(h, http.MethodGet, AssetLinksPath))
			notServed(t, do(h, http.MethodHead, AssetLinksPath))
		})
	}
}

// TestDocumentsWithoutAndroid: a hub without an Android app serves the iPhone's documents byte for byte, and one with
// it the same AASA and discovery document (discovery's Android key is the gatekeeper's part, which the gatekeeper
// writes only while Android Key Attestation is on).
func TestDocumentsWithoutAndroid(t *testing.T) {
	iphone := routes(t, Options{Name: "Family Hub", Links: links, Gatekeeper: gkPart, Push: true})
	zero := routes(t, Options{Name: "Family Hub", Links: links, Android: core.AndroidApp{}, Gatekeeper: gkPart,
		Push: true})
	both := routes(t, Options{Name: "Family Hub", Links: links, Android: android, Gatekeeper: gkPart, Push: true})
	for _, path := range []string{AASAPath, DiscoveryPath} {
		want := do(iphone, http.MethodGet, path)
		require.Equal(t, http.StatusOK, want.Code, path)
		for name, h := range map[string]*gin.Engine{"zero": zero, "android": both} {
			got := do(h, http.MethodGet, path)
			assert.Equal(t, want.Body.Bytes(), got.Body.Bytes(), "%s %s", name, path)
			assert.Equal(t, want.Header(), got.Header(), "%s %s", name, path)
		}
	}
	notServed(t, do(iphone, http.MethodGet, AssetLinksPath))
	notServed(t, do(zero, http.MethodGet, AssetLinksPath))
}

// TestDiscoveryNeedsTheGatekeeperPart: until the gatekeeper's part is there, the document is not served at all, so
// an app reads the hub as too old instead of trusting half a document.
func TestDiscoveryNeedsTheGatekeeperPart(t *testing.T) {
	h := routes(t, Options{Name: "Family Hub", Links: links})
	notServed(t, do(h, http.MethodGet, DiscoveryPath))
}

func TestDiscovery(t *testing.T) {
	h := routes(t, Options{Name: "Family Hub", Links: links, Gatekeeper: gkPart, Push: true})
	rec := do(h, http.MethodGet, DiscoveryPath)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.JSONEq(t, `{
		"name": "Family Hub",
		"version": "`+Version+`",
		"api_level": 1,
		"gatekeeper": {
			"native_level": 1,
			"public_url": "https://hub.example.com",
			"rp_id": "hub.example.com",
			"csrf_header": "X-Family-Hub",
			"session_scheme": "Session",
			"native_sessions": true,
			"device_links": true,
			"recovery": true,
			"app_connect": true,
			"app_attest": true
		},
		"app": {"scheme": "familyhub", "app_store_url": "https://apps.apple.com/app/id1234567890"},
		"push": true,
		"watch_alerts": true,
		"tab_pins": true,
		"tab_pages": true,
		"tab_etag": true,
		"tab_pages_batch": true,
		"tab_action_page": true,
		"form_fields": ["textarea", "emoji", "choice", "people"],
		"confirm": true,
		"live": true
	}`, rec.Body.String())

	// GET only.
	notServed(t, do(h, http.MethodPost, DiscoveryPath))
	notServed(t, do(h, http.MethodHead, DiscoveryPath))

	// A hub that serves an Android app says it takes an FCM token; with pushes off it does not.
	rec = do(routes(t, Options{Name: "Family Hub", Links: links, Gatekeeper: gkPart, Push: true, FCM: true}),
		http.MethodGet, DiscoveryPath)
	assert.Contains(t, rec.Body.String(), `"live":true,"fcm":true}`)
	rec = do(routes(t, Options{Name: "Family Hub", Links: links, Gatekeeper: gkPart, FCM: true}), http.MethodGet,
		DiscoveryPath)
	assert.NotContains(t, rec.Body.String(), `"fcm"`)
}

func TestDiscoveryApp(t *testing.T) {
	for name, tt := range map[string]struct {
		links core.AppLinks
		app   string
	}{
		"none":                      {core.AppLinks{}, `null`},
		"app ids alone are no link": {core.AppLinks{AppleAppIDs: appIDs}, `null`},
		"the scheme alone":          {core.AppLinks{Scheme: "familyhub"}, `{"scheme":"familyhub","app_store_url":null}`},
		"the App Store alone": {core.AppLinks{AppStoreURL: "https://apps.apple.com/app/id1"},
			`{"scheme":null,"app_store_url":"https://apps.apple.com/app/id1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(routes(t, Options{Name: "Family Hub", Links: tt.links, Gatekeeper: gkPart}), http.MethodGet,
				DiscoveryPath)
			require.Equal(t, http.StatusOK, rec.Code)
			var doc map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
			assert.JSONEq(t, tt.app, string(doc["app"]))
		})
	}
}

// TestDiscoveryAppFromSettings: the discovery answer's "app" for the settings as an operator writes them. A hub
// nobody configured names the official app's scheme (so the App Store app connects); FH_APP_SCHEME=off names none.
func TestDiscoveryAppFromSettings(t *testing.T) {
	for name, tt := range map[string]struct {
		env map[string]string
		app string
	}{
		"unset":    {nil, `{"scheme":"familyhub","app_store_url":null}`},
		"blank":    {map[string]string{"FH_APP_SCHEME": "", "FH_APP_STORE_URL": ""}, `{"scheme":"familyhub","app_store_url":null}`},
		"explicit": {map[string]string{"FH_APP_SCHEME": "com.example.hub"}, `{"scheme":"com.example.hub","app_store_url":null}`},
		"off":      {map[string]string{"FH_APP_SCHEME": "off"}, `null`},
		"off with a store page": {map[string]string{"FH_APP_SCHEME": "off",
			"FH_APP_STORE_URL": "https://apps.apple.com/app/id1"}, `{"scheme":null,"app_store_url":"https://apps.apple.com/app/id1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"FH_PUBLIC_URL": "https://hub.example.com", "FH_MONGO_URI_FILE": "/data/mongo.uri"}
			maps.Copy(env, tt.env)
			cfg, err := config.Load(env)
			require.NoError(t, err)
			rec := do(routes(t, Options{Name: "Family Hub", Links: cfg.AppLinks(), Gatekeeper: gkPart}), http.MethodGet,
				DiscoveryPath)
			require.Equal(t, http.StatusOK, rec.Code)
			var doc map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
			assert.JSONEq(t, tt.app, string(doc["app"]))
		})
	}
	_, err := config.Load(map[string]string{"FH_PUBLIC_URL": "https://hub.example.com",
		"FH_MONGO_URI_FILE": "/data/mongo.uri", "FH_APP_SCHEME": "https"})
	require.ErrorContains(t, err, "FH_APP_SCHEME", "an invalid scheme stops the start")
}

// TestModule wires the package the way cmd/hub does. Without the gatekeeper's part (an application that gives none)
// only the AASA is served; with nothing supplied, nothing is.
func TestModule(t *testing.T) {
	collect := func(opts ...fx.Option) *gin.Engine {
		var rs []core.RouteRegistrar
		app := fxtest.New(t, Module, fx.Options(opts...),
			fx.Invoke(fx.Annotate(func(got []core.RouteRegistrar) { rs = got }, fx.ParamTags(`group:"routes"`))))
		app.RequireStart()
		t.Cleanup(app.RequireStop)
		require.Len(t, rs, 1)
		return engine(t, rs[0])
	}

	h := collect(fx.Supply(links))
	assert.Equal(t, http.StatusOK, do(h, http.MethodGet, AASAPath).Code)
	notServed(t, do(h, http.MethodGet, DiscoveryPath))

	h = collect()
	notServed(t, do(h, http.MethodGet, AASAPath))
	notServed(t, do(h, http.MethodGet, DiscoveryPath))

	h = collect(fx.Supply(links, gkPart))
	rec := do(h, http.MethodGet, DiscoveryPath)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"name":"Family Hub"`, "the name is the gatekeeper brand's product")
	notServed(t, do(h, http.MethodGet, AssetLinksPath))

	h = collect(fx.Supply(links, android))
	assert.Equal(t, http.StatusOK, do(h, http.MethodGet, AssetLinksPath).Code)
}

// TestDiscoveryPush: a hub whose pushes are off says so.
func TestDiscoveryPush(t *testing.T) {
	rec := do(routes(t, Options{Name: "Family Hub", Gatekeeper: gkPart}), http.MethodGet, DiscoveryPath)
	require.Equal(t, http.StatusOK, rec.Code)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
	assert.JSONEq(t, `false`, string(doc["push"]))
	assert.JSONEq(t, `false`, string(doc["watch_alerts"]), "no pushes, no alerts to a watch either")
	assert.JSONEq(t, `false`, string(doc["confirm"]), "no pushes, no confirmations either")
}

// TestDiscoveryWatchAlerts: a hub that sends pushes says it sends a watch's alerts too, and one that does not, not.
func TestDiscoveryWatchAlerts(t *testing.T) {
	for push, want := range map[bool]string{true: `true`, false: `false`} {
		rec := do(routes(t, Options{Name: "Family Hub", Gatekeeper: gkPart, Push: push}), http.MethodGet, DiscoveryPath)
		require.Equal(t, http.StatusOK, rec.Code)
		var doc map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
		assert.JSONEq(t, want, string(doc["watch_alerts"]))
	}
}

// TestDiscoveryTabPins: the hub says it keeps the people's tab pins, whether it sends pushes or not.
func TestDiscoveryTabPins(t *testing.T) {
	for _, push := range []bool{true, false} {
		rec := do(routes(t, Options{Name: "Family Hub", Gatekeeper: gkPart, Push: push}), http.MethodGet, DiscoveryPath)
		require.Equal(t, http.StatusOK, rec.Code)
		var doc map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
		assert.JSONEq(t, `true`, string(doc["tab_pins"]))
	}
}

// TestDiscoveryTabPagesAndFormFields: the hub says it serves a row's page and which form field types it validates,
// whether it sends pushes or not.
func TestDiscoveryTabPagesAndFormFields(t *testing.T) {
	for _, push := range []bool{true, false} {
		rec := do(routes(t, Options{Name: "Family Hub", Gatekeeper: gkPart, Push: push}), http.MethodGet, DiscoveryPath)
		require.Equal(t, http.StatusOK, rec.Code)
		var doc map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
		assert.JSONEq(t, `true`, string(doc["tab_pages"]))
		assert.JSONEq(t, `true`, string(doc["live"]), "live sessions, with or without pushes")
		assert.JSONEq(t, `["textarea","emoji","choice","people"]`, string(doc["form_fields"]))
	}
}

// TestDiscoveryConfirm: a hub that sends pushes says it takes device keys and delivers confirmations, and one that
// does not, not.
func TestDiscoveryConfirm(t *testing.T) {
	for push, want := range map[bool]string{true: `true`, false: `false`} {
		rec := do(routes(t, Options{Name: "Family Hub", Gatekeeper: gkPart, Push: push}), http.MethodGet, DiscoveryPath)
		require.Equal(t, http.StatusOK, rec.Code)
		var doc map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
		assert.JSONEq(t, want, string(doc["confirm"]))
	}
}

// Package wellknown serves the hub's public documents for its iPhone and Android apps, by MCP Gatekeeper's
// docs/NATIVE.md:
//
//   - GET /.well-known/apple-app-site-association: the app ids of FH_APPLE_APP_IDS, for universal links on /join
//     (invites, device links and recovery links) and for shared web credentials (passkeys). Without app ids the path
//     is not served (the engine's JSON 404).
//   - GET /.well-known/assetlinks.json: Android's counterpart (Digital Asset Links), for the Android app the hub
//     serves (core.AndroidApp): its applicationId and signing certificate digests, for verified app links on /join.
//     Without that app the path is not served.
//   - GET /.well-known/family-hub: the discovery document an app reads before signing in: the hub's name, release,
//     API level and app-link settings, and the gatekeeper's part. Without the gatekeeper's part the path is not
//     served: a half document would tell an app the hub is ready for it.
//
// All hold nothing secret, need no session, are answered on the hub's one listener and never redirect.
package wellknown

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The paths.
const (
	AASAPath       = "/.well-known/apple-app-site-association"
	AssetLinksPath = "/.well-known/assetlinks.json"
	DiscoveryPath  = "/.well-known/family-hub"
)

// Version is the hub's release, without the "v" of its tag: the discovery document's "version", shown by an app and
// never compared. Bump it with every release tag; a build may set it with
// -ldflags "-X github.com/devXpro/family-hub/internal/wellknown.Version=…".
var Version = "1.23.0"

// FormFields are the discovery document's "form_fields": the module form field types this hub validates beyond text,
// secret, sealed and datetime.
var FormFields = []string{contract.FieldTextarea, contract.FieldEmoji, contract.FieldChoice, contract.FieldPeople}

// APILevel is the level of the hub's own API for apps: 1 at the first release with an app. It grows only on a change
// that breaks an existing app.
const APILevel = 1

// aasaCache is the AASA's Cache-Control, and the asset links': short, so a change of the settings reaches the clients
// soon. Apple's CDN and Google's verifier keep their own copies on their own schedules.
const aasaCache = "public, max-age=300"

// appLinksRelation is the one statement of the asset links: the app may open the hub's links that its own intent
// filters claim, the counterpart of the AASA's applinks (the app claims /join only). Android's credential sharing
// (delegate_permission/common.get_login_creds, the AASA's webcredentials) is left out: a passkey the platform makes
// for an app is signed for the origin android:apk-key-hash:…, which the gatekeeper does not accept, so the Android app
// signs in with its own authenticator, as the iPhone app does on a hub not built into it.
const appLinksRelation = "delegate_permission/common.handle_all_urls"

// joinComponent is the only universal-link path: invites, device links and recovery links are all /join#t=<token>.
// No "#" key: any fragment matches, and the app gets the whole URL.
var joinComponent = map[string]string{"/": "/join", "comment": "invites, device links and recovery links"}

// Discovery is the document of GET /.well-known/family-hub.
type Discovery struct {
	// Name is the gatekeeper's Brand.Product.
	Name string `json:"name"`
	// Version is the hub's release (Version).
	Version string `json:"version"`
	// APILevel is APILevel.
	APILevel int `json:"api_level"`
	// Gatekeeper is the gatekeeper's part.
	Gatekeeper *Gatekeeper `json:"gatekeeper"`
	// App is the app-link settings; null when the operator set none.
	App *App `json:"app"`
	// Push says whether the hub sends pushes (FH_PUSH_RELAY is not off): the app offers notifications and calls
	// only then (docs/PUSH.md).
	Push bool `json:"push"`
	// WatchAlerts says the hub sends alerts to an Apple Watch's own alert token too (since v1.9.0): the app sends the
	// watch's alert token only to a hub that says so. True whenever Push is; a hub that predates it has no such key,
	// which a reader takes as false.
	WatchAlerts bool `json:"watch_alerts"`
	// TabPins says the hub keeps each person's pins of the module tabs (GET /api/me/tabs, PUT /api/me/tabs/{module}, and
	// "pinned" on a tab of GET /api/account): always true. A client that reads no such key (an older
	// hub) shows every module tab.
	TabPins bool `json:"tab_pins"`
	// TabPages says the hub serves a row's own page (GET /api/account/modules/{id}/tab/page, since v1.13.0): always
	// true. An app facing a hub without the key (an older hub) opens no row's page.
	TabPages bool `json:"tab_pages"`
	// TabETag says the hub sends an ETag with a module's tab, a row's page and a form, answers 304 to an If-None-Match
	// that names it, and gives the revs of the document and the page in an action's and a form's answer
	// (docs/CONTRACT.md, "Revisions"; since v1.24.0): always true. A hub without the key reads as false.
	TabETag bool `json:"tab_etag"`
	// TabPagesBatch says the hub serves the pages of up to 20 rows in one read (GET /api/account/modules/{id}/tab/pages,
	// docs/CONTRACT.md "Batch pages"; since v1.24.0): always true. A hub without the key reads as false.
	TabPagesBatch bool `json:"tab_pages_batch"`
	// TabActionPage says a tab action or a form submission with page=1 that names a row comes back with that row's page
	// (docs/CONTRACT.md, "The page in the answer"; since v1.24.0): always true. A hub without the key reads as false.
	TabActionPage bool `json:"tab_action_page"`
	// FormFields lists the form field types beyond the setup form's own that this hub validates and passes on (since
	// v1.13.0): FormFields. An app draws a form field of another type only when it is listed; an older hub has no such
	// key, which a reader takes as none.
	FormFields []string `json:"form_fields"`
	// Confirm says the hub takes a phone's device keys (PUT /api/me/devices/{device} "keys") and delivers modules'
	// confirmations (docs/PUSH.md, "Confirmations"): true whenever Push is. A hub that predates it has no such key,
	// which a reader takes as false: the app sends its keys, and offers confirmations, only to a hub that says so.
	Confirm bool `json:"confirm"`
	// Live says the hub serves modules' live sessions (docs/CONTRACT.md, "Live sessions"; since v1.18.0): the viewer's
	// WebSocket GET /api/account/modules/{id}/live/{session} and the web page /live/{module}/{session}. Always true. An
	// app opens a push's live, a tab action's live and an answer's live only on a hub that says so, else the module's
	// tab; a hub without the key reads as false.
	Live bool `json:"live"`
	// FCM says the hub takes an Android device's fcm_token and sends it calls, alerts and confirmations through FCM
	// (docs/PUSH.md, "Android"): only with Push and an Android app in FH_APP_BUNDLES, while the relay of its pushes
	// has not said in GET /v1/info that it sends FCM to other apps or none, and left out otherwise, so the document of
	// a hub that serves no Android app is as before. A hub without it ignores an fcm_token without a word,
	// so the Android app sends one only to a hub that says so.
	FCM bool `json:"fcm,omitempty"`
}

// Gatekeeper is the gatekeeper's part of the discovery document: (*auth.Auth).Discovery (internal/gatekeeper provides
// it).
type Gatekeeper = auth.Discovery

// App is the app-link settings of the discovery document. Each is null when its setting is empty.
type App struct {
	// Scheme is FH_APP_SCHEME, without "://".
	Scheme *string `json:"scheme"`
	// AppStoreURL is FH_APP_STORE_URL.
	AppStoreURL *string `json:"app_store_url"`
}

// Options build Routes.
type Options struct {
	// Name is the discovery document's name: the gatekeeper's Brand.Product.
	Name string
	// Links are the app-link settings (config.Config.AppLinks).
	Links core.AppLinks
	// Android is the Android app (config.Config.AndroidApp); none leaves the asset links unserved.
	Android core.AndroidApp
	// Gatekeeper is the gatekeeper's part of the discovery document; nil leaves the document unserved.
	Gatekeeper *Gatekeeper
	// Push is the discovery document's push.
	Push bool
	// FCM is the discovery document's fcm.
	FCM bool
	// FCMServed, when set, is asked at each request of a document with fcm: false leaves fcm out (the relay of the
	// Android app's pushes says it does not send to it; notify.Service.FCM).
	FCMServed func() bool
}

// Routes serves the documents; it is a core.RouteRegistrar.
type Routes struct {
	aasa       []byte // nil: no app ids, the path is not served
	assetLinks []byte // nil: no Android app, the path is not served
	discovery  []byte // nil: no gatekeeper part, the path is not served
	// noFCM is the discovery document without fcm, served instead of discovery while fcmServed says false; nil when
	// discovery has no fcm or nothing is asked.
	noFCM     []byte
	fcmServed func() bool
}

// New renders the documents once: they change only with the configuration, which a restart applies.
func New(o Options) (*Routes, error) {
	rt := &Routes{}
	if ids := o.Links.AppleAppIDs; len(ids) > 0 {
		aasa := map[string]any{
			"applinks": map[string]any{"details": []any{map[string]any{
				"appIDs": ids, "components": []any{joinComponent},
			}}},
			"webcredentials": map[string]any{"apps": ids},
		}
		b, err := json.Marshal(aasa)
		if err != nil {
			return nil, fmt.Errorf("wellknown: %w", err)
		}
		rt.aasa = b
	}
	if a := o.Android; a.On() {
		b, err := json.Marshal([]any{map[string]any{
			"relation": []string{appLinksRelation},
			"target": map[string]any{"namespace": "android_app", "package_name": a.Package,
				"sha256_cert_fingerprints": a.CertDigests},
		}})
		if err != nil {
			return nil, fmt.Errorf("wellknown: %w", err)
		}
		rt.assetLinks = b
	}
	if o.Gatekeeper != nil {
		d := Discovery{Name: o.Name, Version: Version, APILevel: APILevel, Gatekeeper: o.Gatekeeper,
			App: appOf(o.Links), Push: o.Push, WatchAlerts: o.Push,
			TabPins: true, TabPages: true, TabETag: true, TabPagesBatch: true, TabActionPage: true,
			FormFields: FormFields, Confirm: o.Push, Live: true, FCM: o.Push && o.FCM}
		b, err := json.Marshal(d)
		if err != nil {
			return nil, fmt.Errorf("wellknown: %w", err)
		}
		rt.discovery = b
		if d.FCM && o.FCMServed != nil {
			d.FCM = false
			if rt.noFCM, err = json.Marshal(d); err != nil {
				return nil, fmt.Errorf("wellknown: %w", err)
			}
			rt.fcmServed = o.FCMServed
		}
	}
	return rt, nil
}

// appOf is the document's "app": nil when neither setting is set.
func appOf(l core.AppLinks) *App {
	if l.Scheme == "" && l.AppStoreURL == "" {
		return nil
	}
	app := &App{}
	if l.Scheme != "" {
		app.Scheme = &l.Scheme
	}
	if l.AppStoreURL != "" {
		app.AppStoreURL = &l.AppStoreURL
	}
	return app
}

// RegisterRoutes adds the documents that are configured. The routes have no trailing slash, so the exact paths
// answer at once, without a redirect.
func (rt *Routes) RegisterRoutes(r *gin.Engine) {
	if rt.aasa != nil {
		serve := document(rt.aasa, aasaCache)
		r.GET(AASAPath, serve)
		r.HEAD(AASAPath, serve)
	}
	if rt.assetLinks != nil {
		serve := document(rt.assetLinks, aasaCache)
		r.GET(AssetLinksPath, serve)
		r.HEAD(AssetLinksPath, serve)
	}
	switch {
	case rt.noFCM != nil:
		with, without := document(rt.discovery, "no-store"), document(rt.noFCM, "no-store")
		r.GET(DiscoveryPath, func(c *gin.Context) {
			if rt.fcmServed() {
				with(c)
			} else {
				without(c)
			}
		})
	case rt.discovery != nil:
		r.GET(DiscoveryPath, document(rt.discovery, "no-store"))
	}
}

// document answers body as application/json with the Cache-Control cache.
func document(body []byte, cache string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", cache)
		c.Data(http.StatusOK, "application/json", body)
	}
}

type params struct {
	fx.In

	Links      core.AppLinks   `optional:"true"`
	Android    core.AndroidApp `optional:"true"`
	Gatekeeper *Gatekeeper     `optional:"true"`
	Push       notify.Config   `optional:"true"`
	Notify     *notify.Service `optional:"true"`
}

// Module provides the documents' routes to the hub (group "routes"). core.AppLinks, core.AndroidApp and the
// gatekeeper's part (*Gatekeeper) are optional: without them nothing is served. With the notification service
// (*notify.Service), the discovery document's fcm follows what the Android app's relay says (notify.Service.FCM).
var Module = fx.Module("wellknown",
	fx.Provide(fx.Annotate(
		func(p params) (core.RouteRegistrar, error) {
			o := Options{Name: gatekeeper.Brand.Product, Links: p.Links, Android: p.Android,
				Gatekeeper: p.Gatekeeper, Push: p.Push.On(), FCM: p.Push.Bundles[notify.PlatformAndroid] != ""}
			if p.Notify != nil {
				o.FCMServed = p.Notify.FCM
			}
			return New(o)
		},
		fx.ResultTags(`group:"routes"`),
	)),
)

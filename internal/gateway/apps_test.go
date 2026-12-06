package gateway

// The native apps come from the hub's configuration (FH_NATIVE_APPS): only a declared app's token opens the app API,
// and at start the gateway names the apps with connections that the hub does not declare.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
)

const undeclaredAppLine = "a native app with connections is not declared in FH_NATIVE_APPS: its calls to the app " +
	"API are refused until it is"

// TestTheUpgradeLineDeclaresTheBuiltInApp: the harness's FH_NATIVE_APPS gives the hub the app it had built in, field
// for field, so every test of the app API runs as before the apps came from the configuration.
func TestTheUpgradeLineDeclaresTheBuiltInApp(t *testing.T) {
	assert.Equal(t, core.NativeApps{{ID: "memoapp", Name: "MemoApp", Ports: []int{8742},
		Schemes: []string{"com.example.memoapp"}}}, testApps)
}

// serveApps serves a gateway with h's dependencies but apps as its native apps, and returns its URL.
func serveApps(t *testing.T, h *harness, apps core.NativeApps) string {
	t.Helper()
	d := h.gw.deps
	d.Apps = apps
	gw := New(d, Options{})
	t.Cleanup(gw.Close)
	engine := gin.New()
	gw.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestTheAppAPIOpensForDeclaredAppsOnly(t *testing.T) {
	desk, err := core.ParseNativeApps("desk:Desk:8700:com.example.desk")
	require.NoError(t, err)
	tests := []struct {
		name   string
		apps   core.NativeApps
		passes map[string]string // the app each token passes as; absent: 403
	}{
		{"no app declared (the default)", nil, map[string]string{}},
		{"another app declared", desk, map[string]string{"tok-desk": "desk"}},
		{"the app declared as before", testApps, map[string]string{"tok-memo": "memoapp"}},
		{"both declared", append(slices.Clone(testApps), desk...),
			map[string]string{"tok-memo": "memoapp", "tok-desk": "desk"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			url := serveApps(t, h, tt.apps)
			var want []string
			for _, tok := range []string{"tok-memo", "tok-desk"} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/api/notes/v1/x", nil)
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+tok)
				a := h.do(t, req)
				app, passes := tt.passes[tok]
				if !passes {
					require.Equal(t, http.StatusForbidden, a.status, "%s: %s", tok, a.body)
					assert.Equal(t, codeForbidden, a.errorCode(t))
					continue
				}
				require.Equal(t, http.StatusOK, a.status, "%s: %s", tok, a.body)
				want = append(want, app)
			}
			var got []string
			for _, r := range h.notes.requests() {
				requireVerified(t, r)
				got = append(got, r.claims.App)
			}
			assert.Equal(t, want, got, "the module gets the declared apps' calls only, each with its app")
			h.requireNoSecrets(t, "tok-memo", "tok-desk")
		})
	}
}

// appGrants are the OAuth records of the start check: two clients of the app desk with three connections in two
// accounts, a client of the app memoapp, an assistant's client, a revoked connection of another app, a grant whose
// client is gone, and a client whose assistant is no app id.
func appGrants() *fakeGrants {
	f := newFakeGrants()
	revoked := time.Now()
	for _, c := range []struct {
		g core.Grant
		a core.Assistant
	}{
		{core.Grant{ID: "grt_1", AccountID: "acc_a", ClientID: "cli_desk_1", ResourceID: "hello"}, "app:desk"},
		{core.Grant{ID: "grt_2", AccountID: "acc_a", ClientID: "cli_desk_1", ResourceID: "notes"}, "app:desk"},
		{core.Grant{ID: "grt_3", AccountID: "acc_b", ClientID: "cli_desk_2", ResourceID: "notes"}, "app:desk"},
		{core.Grant{ID: "grt_4", AccountID: "acc_a", ClientID: "cli_memo", ResourceID: "notes"}, "app:memoapp"},
		{core.Grant{ID: "grt_5", AccountID: "acc_b", ClientID: "cli_gpt", ResourceID: "hello"}, core.AssistantChatGPT},
		{core.Grant{ID: "grt_6", AccountID: "acc_b", ClientID: "cli_old", ResourceID: "notes", RevokedAt: &revoked},
			"app:old"},
		{core.Grant{ID: "grt_7", AccountID: "acc_b", ClientID: "cli_gone", ResourceID: "notes"}, ""},
		{core.Grant{ID: "grt_8", AccountID: "acc_b", ClientID: "cli_odd", ResourceID: "notes"}, "app:Odd"},
	} {
		f.connect(c.g, c.a)
	}
	return f
}

// undeclared is what an error line of the start check says.
type undeclared struct {
	app                            string
	clients, connections, accounts int64
}

func undeclaredLines(logs *observer.ObservedLogs) []undeclared {
	var out []undeclared
	for _, e := range logs.FilterMessage(undeclaredAppLine).AllUntimed() {
		m := e.ContextMap()
		out = append(out, undeclared{app: m["app"].(string), clients: m["clients"].(int64),
			connections: m["connections"].(int64), accounts: m["accounts"].(int64)})
		if e.Level != zapcore.ErrorLevel {
			panic("the line of an undeclared app is not an error")
		}
	}
	return out
}

func TestTheStartCheckNamesUndeclaredApps(t *testing.T) {
	desk := core.NativeApp{ID: "desk", Name: "Desk"}
	tests := []struct {
		name     string
		apps     core.NativeApps
		declared []any
		want     []undeclared
	}{
		{"the app declared as before", testApps, []any{"memoapp"},
			[]undeclared{{"desk", 2, 3, 2}}},
		{"both declared", append(slices.Clone(testApps), desk), []any{"memoapp", "desk"}, nil},
		{"no app declared", nil, []any{},
			[]undeclared{{"desk", 2, 3, 2}, {"memoapp", 1, 1, 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observed, logs := observer.New(zapcore.DebugLevel)
			checkApps(t.Context(), fakeStore{grants: appGrants()}, tt.apps, zap.New(observed))
			info := logs.FilterMessage("native apps declared (FH_NATIVE_APPS)").AllUntimed()
			require.Len(t, info, 1)
			assert.Equal(t, tt.declared, info[0].ContextMap()["apps"])
			assert.Equal(t, tt.want, undeclaredLines(logs))
			assert.Zero(t, logs.FilterLevelExact(zapcore.WarnLevel).Len())
		})
	}
}

func TestTheStartCheckOnlyWarnsWhenTheStoreFails(t *testing.T) {
	f := appGrants()
	f.fail(errors.New("the database is down"))
	observed, logs := observer.New(zapcore.DebugLevel)
	checkApps(t.Context(), fakeStore{grants: f}, nil, zap.New(observed))
	assert.Empty(t, undeclaredLines(logs))
	warned := logs.FilterMessage("the connections of native apps the hub does not declare could not be checked")
	require.Equal(t, 1, warned.Len())
	assert.Equal(t, zapcore.WarnLevel, warned.AllUntimed()[0].Level)
}

// TestModuleChecksTheAppsAtStart: the gateway's Fx module runs the check from the start with the apps of the graph.
func TestModuleChecksTheAppsAtStart(t *testing.T) {
	keys, err := identity.Open(t.TempDir(), zap.NewNop(), nil)
	require.NoError(t, err)
	t.Cleanup(keys.Close)
	observed, logs := observer.New(zapcore.DebugLevel)
	app := fxtest.New(t,
		fx.Supply(core.Site{PublicURL: hubURL, ClientIP: core.ClientIPCloudflare}, zap.New(observed),
			identity.Config{DataDir: t.TempDir()}, testApps),
		fx.Provide(
			func() core.Signer { return keys },
			func() core.TokenValidator { return &fakeTokens{} },
			func() core.ModuleRegistry { return newFakeRegistry() },
			func() core.Store { return fakeStore{people: &fakePeople{}, grants: appGrants()} },
		),
		Module,
		fx.Invoke(func(core.ModuleCaller) {}),
	)
	app.RequireStart()
	defer app.RequireStop()
	require.Eventually(t, func() bool { return len(undeclaredLines(logs)) == 1 }, failsafe, 10*time.Millisecond)
	assert.Equal(t, []undeclared{{"desk", 2, 3, 2}}, undeclaredLines(logs))
	assert.Equal(t, "gateway", logs.FilterMessage(undeclaredAppLine).AllUntimed()[0].LoggerName)
}

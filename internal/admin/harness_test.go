package admin_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/auth"
	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/internal/slogzap"
	"github.com/devXpro/family-hub/pkg/contract"
)

const publicURL = "https://hub.test"

func init() { gin.SetMode(gin.TestMode) }

// env is the account and superadmin API as the hub serves it: the gatekeeper's people service with this package's
// extensions and the hub's eraser, and this package's module routes, over the in-memory store, the gatekeeper's real
// auth (sessions, CSRF, step-up, invites) and fakes of the deployer, the module caller and the grant revoker.
type env struct {
	t      *testing.T
	st     *admintest.Store
	dep    *admintest.Deployer
	caller *admintest.Caller
	rev    *admintest.Revoker
	auth   *auth.Auth
	mods   *modules.Service
	people *gkpeople.Service
	admin  *admin.Handler
	alerts *alerts.Watcher
	tg     *telegramFake
	engine *gin.Engine
	logs   *observer.ObservedLogs
	seq    int
}

// at returns a creation time later than the previous one, so records sort in the order a test makes them.
func (e *env) at() time.Time {
	e.seq++
	return time.Now().UTC().Add(time.Duration(e.seq) * time.Millisecond)
}

func newEnv(t *testing.T) *env { return newEnvWith(t, modules.Options{}) }

// newEnvWith is newEnv with the module service's options (tests that watch jobs end poll fast and wait on OnJobEnd).
func newEnvWith(t *testing.T, o modules.Options) *env {
	t.Helper()
	obs, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(obs)
	st := admintest.NewStore()
	site := coreSite()
	a, err := auth.New(auth.Options{Site: site, Brand: gatekeeper.Brand, Store: st, Logger: slogzap.New(log),
		NativeSessions: true, DeviceLinks: true, AppConnect: true, Apps: gatekeeper.Apps})
	require.NoError(t, err)
	dep, caller := admintest.NewDeployer(), admintest.NewCaller()
	mods := modules.New(st, dep, log, nil, o)
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	rev := &admintest.Revoker{Store: st}
	tg := newTelegramFake(t)
	watcher := alerts.New(st, caller, mods, alerts.NewTelegram(tg.srv.URL), log, nil, alerts.Options{})
	sel := bundle.New(bundle.Deps{Registry: mods, Store: st, Caller: caller, Log: log})
	h := admin.New(admin.Deps{Site: site, Sessions: a, Store: st, Modules: mods, Caller: caller, Alerts: watcher,
		Log: log, Bundle: sel})
	ppl, err := gkpeople.New(gkpeople.Options{Site: site, Brand: gatekeeper.Brand, Sessions: a, Store: st,
		Inviter: gatekeeper.Inviter(a), Recovery: gatekeeper.Recovery(a), Revoker: rev, NormalizeName: auth.NormalizeName,
		Eraser: people.New(st, caller, mods, log, nil), Fields: h, Summaries: h, SelfDelete: true,
		Log: slogzap.New(log)})
	require.NoError(t, err)
	routes, err := httpx.Mount(ppl, gatekeeper.PeopleRoutes...)
	require.NoError(t, err)
	engine := gin.New()
	routes.RegisterRoutes(engine)
	h.RegisterRoutes(engine)
	return &env{t: t, st: st, dep: dep, caller: caller, rev: rev, auth: a, mods: mods, people: ppl, admin: h,
		alerts: watcher, tg: tg, engine: engine, logs: logs}
}

func coreSite() core.Site { return core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote} }

// account makes an account with an owner (and, if superadmin, the owner is the superadmin).
func (e *env) account(name, owner string, superadmin bool) (core.Account, core.Person) {
	e.t.Helper()
	acc := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: name, CreatedAt: e.at()}
	require.NoError(e.t, e.st.Accounts().Create(e.t.Context(), acc))
	return acc, e.person(acc, owner, core.RoleOwner, superadmin)
}

func (e *env) person(acc core.Account, name string, role core.Role, superadmin bool) core.Person {
	e.t.Helper()
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name, Role: role,
		Superadmin: superadmin, CreatedAt: e.at()}
	require.NoError(e.t, e.st.People().Create(e.t.Context(), p))
	return p
}

// session signs p in and returns the cookie value; stepUp gives it a fresh step-up.
func (e *env) session(p core.Person, stepUp bool) string {
	e.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	s := core.Session{IDHash: sum[:], PersonID: p.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if stepUp {
		s.StepUpUntil = now.Add(5 * time.Minute)
	}
	require.NoError(e.t, e.st.Sessions().Create(e.t.Context(), s))
	return token
}

type reqOpt func(*http.Request)

// noCSRF drops the X-Family-Hub header.
func noCSRF(r *http.Request) { r.Header.Del(gatekeeper.Brand.CSRFHeader) }

// do sends a request with the session token (none when ""); writes carry the CSRF header and a same-site Origin.
func (e *env) do(method, path string, body any, token string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(e.t, err)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequestWithContext(e.t.Context(), method, path, rd)
	r.RemoteAddr = "198.51.100.7:4242"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		r.Header.Set(gatekeeper.Brand.CSRFHeader, "1")
		r.Header.Set("Origin", publicURL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if token != "" {
		r.AddCookie(&http.Cookie{Name: gatekeeper.Brand.SessionCookie, Value: token, Secure: true, HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, r)
	return w
}

// errCode returns the §5.2 code of an error answer.
func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Error
}

func decodeJSON[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v), w.Body.String())
	return v
}

// manifest is a module manifest with a login and a password field.
func manifest(id string) contract.Manifest {
	return contract.Manifest{
		Contract: 1, ID: id, Name: strings.ToUpper(id[:1]) + id[1:], Description: "the " + id + " module",
		Version: "1.0.0", HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_" + strings.ReplaceAll(id, "-", "_"), Title: "Read", Access: "read"}},
		Setup: []contract.SetupField{
			{Key: "login", Label: map[string]string{"en": "Login", "ru": "Login (ru)"}, Type: "text", Required: true},
			{Key: "password", Label: map[string]string{"en": "Password"}, Type: "secret", Required: true},
		},
	}
}

// module deploys a running module (in the fake deployer), syncs the registry and sets its visibility.
func (e *env) module(id string, vis core.Visibility) { e.moduleWith(id, vis, manifest(id)) }

// moduleWith is module with the manifest man.
func (e *env) moduleWith(id string, vis core.Visibility, man contract.Manifest) {
	e.t.Helper()
	e.dep.SetInfo(deployapi.ModuleInfo{ID: id, Repo: "github.com/example/" + id, Path: "app",
		Commit: strings.Repeat("a", 40), State: string(core.ModuleRunning), Upstream: "http://fh-mod-" + id + ":8080",
		Manifest: man, Since: time.Now().UTC()})
	require.NoError(e.t, e.mods.Sync(e.t.Context()))
	m, err := e.st.Modules().Get(e.t.Context(), core.ModuleID(id))
	require.NoError(e.t, err)
	m.Visibility = vis
	require.NoError(e.t, e.st.Modules().Put(e.t.Context(), m))
}

// enable switches module m on for an account directly in the store.
func (e *env) enable(a core.AccountID, m core.ModuleID, configured bool) {
	e.t.Helper()
	require.NoError(e.t, e.st.Modules().SetAccountModule(e.t.Context(), core.AccountModule{AccountID: a, ModuleID: m,
		Enabled: true, Configured: configured, UpdatedAt: time.Now().UTC()}))
}

// grant makes an active grant of p for school by a client of assistant.
func (e *env) grant(p core.Person, assistant core.Assistant) core.Grant {
	const m = core.ModuleID("school")
	e.t.Helper()
	cl := core.OAuthClient{ID: core.ClientID(core.NewID(core.PrefixClient)), Kind: core.ClientDCR, Assistant: assistant,
		Name: string(assistant) + " client", CreatedAt: time.Now().UTC()}
	require.NoError(e.t, e.st.OAuth().PutClient(e.t.Context(), cl))
	g := core.Grant{ID: core.GrantID(core.NewID(core.PrefixGrant)), PersonID: p.ID, AccountID: p.AccountID,
		ClientID: cl.ID, ResourceID: m, Scope: "mcp", CreatedAt: e.at()}
	require.NoError(e.t, e.st.OAuth().PutGrant(e.t.Context(), g))
	return g
}

// auditActions returns the actions of the audit entries of account a ("" is the system).
func (e *env) auditActions(a core.AccountID) []string {
	var out []string
	for _, en := range e.st.AuditEntries() {
		if en.AccountID == a {
			out = append(out, en.Action)
		}
	}
	return out
}

// allLogs is every captured log line with its fields, for secret checks.
func (e *env) allLogs() string {
	var b strings.Builder
	for _, en := range e.logs.All() {
		b.WriteString(en.Message)
		for k, v := range en.ContextMap() {
			b.WriteString(" " + k + "=")
			raw, _ := json.Marshal(v)
			b.Write(raw)
		}
		b.WriteString("\n")
	}
	return b.String()
}

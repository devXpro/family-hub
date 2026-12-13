//go:build integration

// Package e2e walks the whole hub end to end: the real Fx graph of cmd/hub behind a TLS
// test server, a throwaway mongo:8.0 replica set, and examples/hello as the module, built from its Dockerfile and
// run as a container, so it verifies every identity itself. A fake core.Deployer reports it as deployed.
//
// The walk: a setup link from the admin socket → a virtual passkey → the first account; DCR → authorize → consent
// → token; MCP tools/list, note_add and note_list on /mcp/hello; a second account that cannot see the first one's
// notes; and a second connector of the same person that needs only the consent click.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/fx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/adminsock"

	"github.com/devXpro/family-hub/cmd/hub/app"
	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	hubHost       = "hub.example.com" // in the httptest certificate (*.example.com)
	helloImage    = "fh-e2e-hello:test"
	chatgptReturn = "https://chatgpt.com/connector_platform_oauth_redirect"
	claudeReturn  = "https://claude.ai/api/mcp/auth_callback"
)

var mongoURI string // the shared throwaway replica set; each test gets its own database

func TestMain(m *testing.M) {
	code, err := setup(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e setup:", err)
		code = 1
	}
	os.Exit(code)
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(file))
}

func setup(m *testing.M) (int, error) {
	if out, err := exec.Command("docker", "build", "-q", "-t", helloImage, //nolint:gosec // test helper
		filepath.Join(repoRoot(), "examples", "hello")).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("docker build examples/hello: %w: %s", err, out)
	}
	name := "fh-e2e-mongo-" + randHex(4)
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "-p", "127.0.0.1::27017", //nolint:gosec // test helper
		"mongo:8.0", "--replSet", "rs0", "--bind_ip", "0.0.0.0").CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("docker run mongo: %w: %s", err, out)
	}
	defer func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }() //nolint:gosec // test helper
	addr, err := dockerPort(name, "27017/tcp")
	if err != nil {
		return 0, err
	}
	mongoURI = "mongodb://" + addr + "/?directConnection=true"
	if err := initiateReplicaSet(mongoURI); err != nil {
		return 0, err
	}
	return m.Run(), nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func dockerPort(container, port string) (string, error) {
	out, err := exec.Command("docker", "port", container, port).Output() //nolint:gosec // test helper
	if err != nil {
		return "", fmt.Errorf("docker port: %w", err)
	}
	addr := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		return "", fmt.Errorf("unexpected docker port output %q", out)
	}
	return addr, nil
}

// initiateReplicaSet waits for mongod, runs replSetInitiate and waits for the primary.
func initiateReplicaSet(uri string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(2 * time.Second))
	if err != nil {
		return err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()
	admin := client.Database("admin")
	cfg := bson.D{{Key: "replSetInitiate", Value: bson.D{
		{Key: "_id", Value: "rs0"},
		{Key: "members", Value: bson.A{bson.D{{Key: "_id", Value: 0}, {Key: "host", Value: "localhost:27017"}}}},
	}}}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		err := admin.RunCommand(ctx, cfg).Err()
		if err == nil || strings.Contains(err.Error(), "already initialized") {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("replSetInitiate: %w", err)
		case <-tick.C:
		}
	}
	for {
		var res struct {
			Primary bool `bson:"isWritablePrimary"`
		}
		if err := admin.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&res); err == nil && res.Primary {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the replica set never got a primary: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// hub is one running hub with hello deployed.
type hub struct {
	t       *testing.T
	url     string // the public URL, https://hub.example.com:<port>
	dial    string // where hub.example.com:<port> really is
	srv     *httptest.Server
	sock    string // the admin socket
	logs    *observer.ObservedLogs
	secrets []string // values that must never reach a log
	db      string   // the hub's Mongo database
	answers []string // every answer body a browser of this hub got
}

// startHub starts a hub whose fake deployer reports examples/hello, running in a container, as deployed.
func startHub(t *testing.T) *hub {
	t.Helper()
	dep := admintest.NewDeployer()
	return startHubWith(t, nil, fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		func(h *hub, cfg config.Config) {
			// The keys exist once the graph is built: start hello on them and report it deployed.
			upstream := runHello(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
			// The deployer's own read of the module: the manifest and, in it, the icon.png next to it.
			man, problems := check.Inspect(filepath.Join(repoRoot(), "examples", "hello"), "")
			require.Empty(t, problems)
			require.NotEmpty(t, man.Icon, "examples/hello ships an icon.png")
			dep.SetInfo(deployapi.ModuleInfo{ID: "hello", Repo: "github.com/devXpro/family-hub", Path: "examples/hello",
				Commit: strings.Repeat("ab", 20), State: string(core.ModuleRunning), Upstream: upstream, Manifest: man,
				Since: time.Now().UTC()})
		})
}

// startHubWith starts a hub with the extra FH_* settings env and the Fx option opt; prepare runs once the graph, and
// so the hub's keys, exists, before the hub starts.
func startHubWith(t *testing.T, env map[string]string, opt fx.Option, prepare func(h *hub, cfg config.Config)) *hub {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	h := &hub{t: t, url: fmt.Sprintf("https://%s:%d", hubHost, port), dial: ln.Addr().String()}

	// A short data directory: the admin socket path must fit in 103 bytes, and Docker Desktop shares /tmp.
	dataDir, err := os.MkdirTemp("/tmp", "fh-e2e-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
	uriFile := filepath.Join(dataDir, "mongo.uri")
	require.NoError(t, os.WriteFile(uriFile, []byte(mongoURI), 0o600))
	db := "e2e_" + randHex(6)
	h.db = db
	settings := map[string]string{
		"FH_PUBLIC_URL": h.url, "FH_DATA_DIR": dataDir, "FH_MONGO_URI_FILE": uriFile, "FH_MONGO_DATABASE": db,
		"FH_CLIENT_IP": "remote", "FH_TUNNEL_DIR": filepath.Join(dataDir, "tunnel"),
	}
	maps.Copy(settings, env)
	cfg, err := config.Load(settings)
	require.NoError(t, err)
	h.sock = cfg.AdminSock().Path

	obs, logs := observer.New(zapcore.DebugLevel)
	h.logs = logs
	log := zap.New(zapcore.NewTee(obs, zapcore.NewCore(zapcore.NewConsoleEncoder(zap.NewDevelopmentEncoderConfig()),
		zapcore.AddSync(&testWriter{t: t}), zapcore.WarnLevel)))

	synced := make(chan error, 16)
	var engine *gin.Engine
	fxApp := fx.New(
		app.Options(cfg, log,
			opt,
			fx.Supply(modules.Options{SyncEvery: time.Hour, OnSync: func(err error) {
				select {
				case synced <- err:
				default:
				}
			}}),
		),
		fx.Populate(&engine),
	)
	require.NoError(t, fxApp.Err())
	prepare(h, cfg)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	require.NoError(t, fxApp.Start(ctx))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		assert.NoError(t, fxApp.Stop(ctx))
		dropDatabase(db)
	})
	select {
	case err := <-synced:
		require.NoError(t, err, "the first registry sync")
	case <-ctx.Done():
		t.Fatal("the registry never synced")
	}

	h.srv = &httptest.Server{Listener: ln, Config: &http.Server{Handler: engine, ReadHeaderTimeout: 10 * time.Second}}
	h.srv.StartTLS()
	t.Cleanup(h.srv.Close)
	return h
}

func dropDatabase(db string) {
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	if err != nil {
		return
	}
	_ = client.Database(db).Drop(context.Background())
	_ = client.Disconnect(context.Background())
}

type testWriter struct{ t *testing.T }

func (w *testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// runHello starts examples/hello with the module profile's basics and returns its URL once it is healthy.
func runHello(t *testing.T, jwks, issuer string) string {
	t.Helper()
	name := "fh-e2e-hello-" + randHex(4)
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "-p", "127.0.0.1::8080", //nolint:gosec // test helper
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-e", contract.EnvIssuer+"="+issuer, "-e", contract.EnvModuleID+"=hello",
		"-e", contract.EnvJWKSFile+"=/run/hub/identity.jwks", "-v", jwks+":/run/hub/identity.jwks:ro",
		helloImage).CombinedOutput()
	require.NoError(t, err, "%s", out)
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", name).CombinedOutput() //nolint:gosec // test helper
			t.Logf("hello logs:\n%s", logs)
		}
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run() //nolint:gosec // test helper
	})
	addr, err := dockerPort(name, "8080/tcp")
	require.NoError(t, err)
	base := "http://" + addr
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return base
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("hello never got healthy")
		case <-tick.C:
		}
	}
}

func (h *hub) secret(s string) {
	if s != "" {
		h.secrets = append(h.secrets, s)
	}
}

// transport reaches the TLS test server for the hub's host name.
func (h *hub) transport() *http.Transport {
	tr := h.srv.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, h.dial)
	}
	return tr
}

// adminRun runs `hub admin <name>` over the real socket.
func (h *hub) adminRun(name string, args ...string) string {
	h.t.Helper()
	var out bytes.Buffer
	require.NoError(h.t, adminsock.NewClient(h.sock).Run(h.t.Context(), name, args, nil, &out))
	return out.String()
}

// browser is one browser profile: a cookie jar and the headers the SPA sends.
type browser struct {
	h  *hub
	hc *http.Client
}

func (h *hub) browser() *browser {
	jar, err := cookiejar.New(nil)
	require.NoError(h.t, err)
	return &browser{h: h, hc: &http.Client{Transport: h.transport(), Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// do sends a request; body is JSON unless it is url.Values. It returns the status and the body.
func (b *browser) do(method, path string, body any) (int, http.Header, []byte) {
	b.h.t.Helper()
	var rd io.Reader
	ctype := ""
	switch v := body.(type) {
	case nil:
	case url.Values:
		rd, ctype = strings.NewReader(v.Encode()), "application/x-www-form-urlencoded"
	default:
		raw, err := json.Marshal(v)
		require.NoError(b.h.t, err)
		rd, ctype = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequestWithContext(b.h.t.Context(), method, b.h.url+path, rd)
	require.NoError(b.h.t, err)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if method != http.MethodGet && strings.HasPrefix(path, "/api/") {
		req.Header.Set("X-Family-Hub", "1")
		req.Header.Set("Origin", b.h.url)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	resp, err := b.hc.Do(req)
	require.NoError(b.h.t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(b.h.t, err)
	b.h.answers = append(b.h.answers, string(raw))
	for _, c := range resp.Cookies() {
		b.h.secret(c.Value)
	}
	return resp.StatusCode, resp.Header, raw
}

// json sends a request, requires status, and decodes the answer into out unless it is nil.
func (b *browser) json(method, path string, body any, status int, out any) {
	b.h.t.Helper()
	got, _, raw := b.do(method, path, body)
	require.Equal(b.h.t, status, got, "%s %s: %s", method, path, raw)
	if out != nil {
		require.NoError(b.h.t, json.Unmarshal(raw, out), "%s", raw)
	}
}

// device is a phone with one synced passkey.
type device struct {
	rp   virtualwebauthn.RelyingParty
	auth virtualwebauthn.Authenticator
	cred virtualwebauthn.Credential
}

func (h *hub) device() *device {
	u, err := url.Parse(h.url)
	require.NoError(h.t, err)
	return &device{
		rp: virtualwebauthn.RelyingParty{ID: u.Hostname(), Name: "Family Hub", Origin: h.url},
		auth: virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
			BackupEligible: true, BackupState: true,
		}),
		cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

type signedIn struct {
	Person struct {
		ID   core.PersonID `json:"id"`
		Name string        `json:"name"`
	} `json:"person"`
	Account struct {
		ID   core.AccountID `json:"id"`
		Name string         `json:"name"`
	} `json:"account"`
}

// register makes a passkey on d with an invite or setup token and signs the browser in.
func (b *browser) register(d *device, token, name, accountName string) signedIn {
	b.h.t.Helper()
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	b.json(http.MethodPost, "/api/auth/register/begin",
		map[string]string{"token": token, "name": name, "account_name": accountName}, http.StatusOK, &begun)
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	require.NoError(b.h.t, err)
	d.auth.Options.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	var out signedIn
	b.json(http.MethodPost, "/api/auth/register/finish", map[string]any{"credential": json.RawMessage(cred)},
		http.StatusOK, &out)
	return out
}

// connector is one assistant's connection: its client and its tokens for one module.
type connector struct {
	clientID string
	access   string
	refresh  string
}

func pkce() (verifier, challenge string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// connect runs DCR, authorize, the consent screen (as b, who is signed in) and the code exchange, like an
// assistant's backend and the SPA. It returns the connector and whether the consent screen said "already granted".
func (b *browser) connect(module, redirect, clientName string) connector {
	t := b.h.t
	t.Helper()
	backend := &browser{h: b.h, hc: &http.Client{Transport: b.h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}

	// The 401 names the protected-resource metadata, which names the issuer.
	status, hdr, _ := backend.do(http.MethodPost, "/mcp/"+module, map[string]any{})
	require.Equal(t, http.StatusUnauthorized, status)
	assert.Contains(t, hdr.Get("WWW-Authenticate"),
		`resource_metadata="`+b.h.url+"/.well-known/oauth-protected-resource/mcp/"+module+`"`)
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	backend.json(http.MethodGet, "/.well-known/oauth-protected-resource/mcp/"+module, nil, http.StatusOK, &prm)
	require.Equal(t, b.h.url+"/mcp/"+module, prm.Resource)
	require.Equal(t, []string{b.h.url}, prm.AuthorizationServers)

	var reg struct {
		ClientID string `json:"client_id"`
	}
	backend.json(http.MethodPost, "/oauth/register", map[string]any{
		"redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none", "client_name": clientName,
	}, http.StatusCreated, &reg)

	verifier, challenge := pkce()
	b.h.secret(verifier)
	state := "st-" + randHex(4)
	q := url.Values{"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {state},
		"resource": {prm.Resource}, "scope": {"mcp"}}
	status, hdr, raw := b.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	require.Equal(t, http.StatusFound, status, "%s", raw)
	assert.Empty(t, hdr.Get("Cross-Origin-Opener-Policy"), "the connector window keeps its opener")
	txn, ok := strings.CutPrefix(hdr.Get("Location"), "/consent?txn=")
	require.True(t, ok, hdr.Get("Location"))
	b.h.secret(txn)

	// The SPA's consent page: it is the signed-in person's, no login.
	status, hdr, _ = b.do(http.MethodGet, "/consent?txn="+txn, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Empty(t, hdr.Get("Cross-Origin-Opener-Policy"))
	var view struct {
		Resource struct {
			ID string `json:"id"`
		} `json:"resource"`
		Assistant string `json:"assistant"`
	}
	b.json(http.MethodGet, "/api/oauth/txn/"+txn, nil, http.StatusOK, &view)
	require.Equal(t, module, view.Resource.ID)
	var approved struct {
		RedirectURL string `json:"redirect_url"`
	}
	b.json(http.MethodPost, "/api/oauth/txn/"+txn+"/approve", nil, http.StatusOK, &approved)
	back, err := url.Parse(approved.RedirectURL)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(approved.RedirectURL, redirect+"?"), approved.RedirectURL)
	require.Equal(t, state, back.Query().Get("state"))
	require.Equal(t, b.h.url, back.Query().Get("iss"))
	code := back.Query().Get("code")
	b.h.secret(code)

	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
	}
	backend.json(http.MethodPost, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {redirect}, "client_id": {reg.ClientID}, "code_verifier": {verifier},
		"resource": {prm.Resource}}, http.StatusOK, &tok)
	require.NotEmpty(t, tok.AccessToken)
	b.h.secret(tok.AccessToken)
	b.h.secret(tok.RefreshToken)
	return connector{clientID: reg.ClientID, access: tok.AccessToken, refresh: tok.RefreshToken}
}

// bearer adds the connector's token to every request, as the assistant does.
type bearer struct {
	base  http.RoundTripper
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

// mcpSession opens an MCP session on /mcp/<module> with the connector's token.
func (h *hub) mcpSession(module string, c connector) *mcp.ClientSession {
	h.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil)
	s, err := client.Connect(h.t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   h.url + "/mcp/" + module,
		HTTPClient: &http.Client{Transport: bearer{base: h.transport(), token: c.access}},
		MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	require.NoError(h.t, err)
	h.t.Cleanup(func() { _ = s.Close() })
	return s
}

func callText(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestEndToEnd(t *testing.T) {
	h := startHub(t)

	// Health over TLS.
	alice := h.browser()
	alice.json(http.MethodGet, "/healthz", nil, http.StatusOK, nil)

	// 1. The setup link from the server CLI → Alice's passkey → the first account.
	status := h.adminRun("status")
	assert.Contains(t, status, "none yet")
	assert.Contains(t, status, "hello running abababababab")
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	token := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(token)
	alicePhone := h.device()
	me := alice.register(alicePhone, token, "Alice", "Our family")
	assert.Equal(t, "Our family", me.Account.Name)

	// The superadmin shows hello to every account; Alice's family switches it on.
	alice.json(http.MethodPut, "/api/admin/modules/hello/visibility", map[string]any{"all": true, "accounts": []string{}},
		http.StatusOK, nil)
	alice.json(http.MethodPost, "/api/account/modules/hello/enable", nil, http.StatusNoContent, nil)
	var acc struct {
		Modules []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
			MCPURL  string `json:"mcp_url"`
		} `json:"modules"`
	}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
	require.Len(t, acc.Modules, 1)
	assert.True(t, acc.Modules[0].Enabled)
	assert.Equal(t, h.url+"/mcp/hello", acc.Modules[0].MCPURL)

	// hello's icon.png came through the deployer's read, the registry sync and the store to its tile.
	var icons map[string]string
	alice.json(http.MethodGet, "/api/account/icons", nil, http.StatusOK, &icons)
	require.Contains(t, icons, "hello")
	code, header, body := alice.do(http.MethodGet, "/api/account/icons/hello?v="+icons["hello"], nil)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "image/png", header.Get("Content-Type"))
	assert.Contains(t, header.Get("Cache-Control"), "immutable")
	icon, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", contract.IconFile))
	require.NoError(t, err)
	assert.Equal(t, icon, body)

	// 2. ChatGPT connects: DCR → authorize → consent → token.
	chatgpt := alice.connect("hello", chatgptReturn, "ChatGPT")

	// 3. MCP through the gateway; hello checks the identity of every call.
	s := h.mcpSession("hello", chatgpt)
	tools, err := s.ListTools(t.Context(), nil)
	require.NoError(t, err)
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	assert.ElementsMatch(t, []string{"note_add", "note_list", "note_send"}, names)
	assert.Contains(t, callText(t, s, "note_add", map[string]any{"text": "buy milk"}), "1 notes")
	assert.Contains(t, callText(t, s, "note_list", nil), "buy milk")

	// 4. A second account, made by the superadmin, with its own owner.
	var created struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
		Invite struct {
			URL string `json:"url"`
		} `json:"invite"`
	}
	alice.json(http.MethodPost, "/api/admin/accounts", map[string]string{"name": "Friends", "owner_name": "Dave"},
		http.StatusOK, &created)
	inviteToken, ok := strings.CutPrefix(created.Invite.URL, h.url+"/join#t=")
	require.True(t, ok, created.Invite.URL)
	h.secret(inviteToken)
	dave := h.browser()
	daveMe := dave.register(h.device(), inviteToken, "Dave", "")
	require.Equal(t, created.Account.ID, string(daveMe.Account.ID))
	require.NotEqual(t, me.Account.ID, daveMe.Account.ID)
	dave.json(http.MethodPost, "/api/account/modules/hello/enable", nil, http.StatusNoContent, nil)

	daveConn := dave.connect("hello", claudeReturn, "Claude")
	es := h.mcpSession("hello", daveConn)
	list := callText(t, es, "note_list", nil)
	assert.NotContains(t, list, "buy milk", "the second account must not see the first one's notes")
	assert.Contains(t, list, "No notes yet.")
	callText(t, es, "note_add", map[string]any{"text": "pick up the kids"})
	assert.NotContains(t, callText(t, s, "note_list", nil), "pick up the kids")

	// Dave's token cannot be used as Alice's: the account comes from the grant, not from the client.
	var grants []struct {
		Person struct {
			ID string `json:"id"`
		} `json:"person"`
	}
	dave.json(http.MethodGet, "/api/account/connections", nil, http.StatusOK, &grants)
	require.Len(t, grants, 1)
	assert.Equal(t, string(daveMe.Person.ID), grants[0].Person.ID)

	// 5. Alice's second connector (Claude) in the same browser: the session is there, only the consent click.
	claude := alice.connect("hello", claudeReturn, "Claude")
	cs := h.mcpSession("hello", claude)
	assert.Contains(t, callText(t, cs, "note_list", nil), "buy milk")
	alice.json(http.MethodGet, "/api/account/connections", nil, http.StatusOK, &grants)
	assert.Len(t, grants, 2, "two connectors, two grants")

	// A token of hello is refused on another module path.
	status2, _, _ := (&browser{h: h, hc: &http.Client{Transport: bearer{base: h.transport(), token: chatgpt.access}}}).
		do(http.MethodPost, "/mcp/school", map[string]any{})
	assert.Equal(t, http.StatusNotFound, status2, "no such module")

	// 6. No secret reached a log line.
	var seen strings.Builder
	for _, e := range h.logs.All() {
		seen.WriteString(e.Message)
		for k, v := range e.ContextMap() {
			fmt.Fprintf(&seen, " %s=%v", k, v)
		}
		seen.WriteString("\n")
	}
	for _, sec := range h.secrets {
		assert.NotContains(t, seen.String(), sec)
	}
	assert.NotEmpty(t, h.logs.FilterMessage("request").All(), "the request log runs")
}

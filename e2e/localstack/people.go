//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/descope/virtualwebauthn"

	"github.com/devXpro/family-hub/internal/live/livetest"
)

// person is one test person's file, people/<name>.json (0600): the passkey, the app session and the phone's keys.
type person struct {
	Name    string          `json:"name"`
	ID      string          `json:"id"`
	Account string          `json:"account"`
	Owner   bool            `json:"owner"`
	Passkey livetest.Person `json:"passkey"`
	Session string          `json:"session"`
	Device  *device         `json:"device,omitempty"`
	file    string
}

var reName = regexp.MustCompile(`^[A-Z][a-z]{1,15}$`)

func (s *state) loadPerson(name string) (*person, error) {
	if !reName.MatchString(name) {
		return nil, fmt.Errorf("%q is no test person's name (Alice, Bob, …)", name)
	}
	p := &person{file: s.path("people", strings.ToLower(name)+".json")}
	if err := readJSON(p.file, p); err != nil {
		return nil, fmt.Errorf("person %s: %w", name, err)
	}
	return p, nil
}

func (p *person) save() error { return writeJSON(p.file, p) }

type signedIn struct {
	Session struct {
		Token string `json:"token"`
	} `json:"session"`
	Person struct {
		ID string `json:"id"`
	} `json:"person"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
}

// call is one request of the hub's API as a native app makes it: the session in the header, the CSRF header on
// writes. It signs the person in again once when the session has ended.
func (s *state) call(ctx context.Context, hc *http.Client, p *person, method, path string, body []byte) (int, []byte, error) {
	status, raw, err := s.callOnce(ctx, hc, p, method, path, body)
	if err == nil && status == http.StatusUnauthorized && p != nil {
		p.Passkey.Credential.Counter = signCount()
		tok, lerr := livetest.Login(ctx, hc, p.Passkey)
		if lerr != nil {
			return status, raw, fmt.Errorf("signing %s in again: %w", p.Name, lerr)
		}
		p.Session = tok
		if err := p.save(); err != nil {
			return 0, nil, err
		}
		return s.callOnce(ctx, hc, p, method, path, body)
	}
	return status, raw, err
}

func (s *state) callOnce(ctx context.Context, hc *http.Client, p *person, method, path string, body []byte) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Hub+path, rd) //nolint:gosec // G704: the test hub's own URL
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", livetest.UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-Family-Hub", "1")
	}
	if p != nil && p.Session != "" {
		req.Header.Set("Authorization", "Session "+p.Session)
	}
	resp, err := hc.Do(req) //nolint:gosec // G704: the test hub's own URL
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, raw, err
}

// stepUp makes a fresh passkey assertion in the person's session, as the app's confirmation sheet does.
func (s *state) stepUp(ctx context.Context, hc *http.Client, p *person) error {
	status, raw, err := s.call(ctx, hc, p, http.MethodPost, "/api/auth/stepup/begin", []byte(`{}`))
	if err != nil || status != http.StatusOK {
		return failed("step-up begin", status, raw, err)
	}
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(raw, &begun); err != nil {
		return err
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(string(begun.Options))
	if err != nil {
		return err
	}
	p.Passkey.Credential.Counter = signCount()
	resp := virtualwebauthn.CreateAssertionResponse(relyingParty(s.Hub), authenticator(p.Passkey), p.Passkey.Credential, *opts)
	b, _ := json.Marshal(map[string]any{"credential": json.RawMessage(resp)})
	status, raw, err = s.call(ctx, hc, p, http.MethodPost, "/api/auth/stepup/finish", b)
	if err != nil || status != http.StatusOK {
		return failed("step-up finish", status, raw, err)
	}
	return nil
}

func relyingParty(hub string) virtualwebauthn.RelyingParty {
	u, _ := url.Parse(hub)
	return virtualwebauthn.RelyingParty{ID: u.Hostname(), Name: "Family Hub", Origin: hub}
}

func authenticator(p livetest.Person) virtualwebauthn.Authenticator {
	a := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{BackupEligible: true,
		BackupState: true, UserHandle: p.UserHandle})
	a.AddCredential(p.Credential)
	return a
}

// errCode is the hub's error code in an answer, never more of the body.
func errCode(raw []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Error
}

func cmdPerson(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("person", flag.ContinueOnError)
	dir := dirFlag(fs)
	name := fs.String("name", "", "the person's first name (Alice, Bob, …)")
	family := fs.String("family", "Example family", "the family's name, for the first person")
	by := fs.String("by", "", "the family owner who invites the person (none: the first person, by a setup link)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !reName.MatchString(*name) {
		return errors.New("person needs -name Alice (a capitalised first name)")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	hc, err := s.client(30 * time.Second)
	if err != nil {
		return err
	}
	var token, accountName string
	owner := false
	if *by == "" {
		out, err := s.adminCmd(ctx, "setup-link")
		if err != nil {
			return err
		}
		prefix := s.Hub + "/setup#t="
		i := strings.Index(out, prefix)
		if i < 0 {
			return errors.New("hub admin setup-link printed no link (is there a superadmin already?)")
		}
		token, accountName, owner = strings.Fields(out[i+len(prefix):])[0], *family, true
	} else {
		inviter, err := s.loadPerson(*by)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(map[string]string{"name": *name})
		status, raw, err := s.call(ctx, hc, inviter, http.MethodPost, "/api/account/invites", b)
		if err != nil || status != http.StatusOK {
			return failed("invite", status, raw, err)
		}
		var inv struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(raw, &inv); err != nil {
			return err
		}
		t, ok := strings.CutPrefix(inv.URL, s.Hub+"/join#t=")
		if !ok {
			return errors.New("the invite's link is not the hub's join page")
		}
		token = t
	}
	p, err := signUp(ctx, hc, s.Hub, token, *name, accountName)
	if err != nil {
		return err
	}
	p.Owner, p.file = owner, s.path("people", strings.ToLower(*name)+".json")
	if err := p.save(); err != nil {
		return err
	}
	s.People[*name] = personInfo{ID: p.ID, Account: p.Account, Owner: owner}
	if err := s.save(); err != nil {
		return err
	}
	fmt.Printf("%s: person %s, family %s%s\n", *name, p.ID, p.Account, map[bool]string{true: " (owner, superadmin)"}[owner])
	return nil
}

// signUp makes a person with a passkey of its own from a setup link's or an invite's token, as the app does (the
// session in the header).
func signUp(ctx context.Context, hc *http.Client, hub, token, name, accountName string) (*person, error) {
	p := &person{Name: name, Passkey: livetest.Person{Hub: hub, Credential: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}}
	s := &state{Hub: hub}
	b, _ := json.Marshal(map[string]string{"token": token, "name": name, "account_name": accountName})
	status, raw, err := s.callOnce(ctx, hc, nil, http.MethodPost, "/api/auth/register/begin", b)
	if err != nil || status != http.StatusOK {
		return nil, failed("register begin", status, raw, err)
	}
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(raw, &begun); err != nil {
		return nil, err
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	if err != nil {
		return nil, err
	}
	p.Passkey.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(relyingParty(hub), authenticator(p.Passkey), p.Passkey.Credential, *opts)
	b, _ = json.Marshal(map[string]any{"credential": json.RawMessage(cred), "session_transport": "header"})
	status, raw, err = s.callOnce(ctx, hc, nil, http.MethodPost, "/api/auth/register/finish", b)
	if err != nil || status != http.StatusOK {
		return nil, failed("register finish", status, raw, err)
	}
	var in signedIn
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.Session.Token == "" || in.Person.ID == "" {
		return nil, errors.New("the hub gave no session or person")
	}
	p.Session, p.ID, p.Account = in.Session.Token, in.Person.ID, in.Account.ID
	return p, nil
}

func cmdAPI(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("api", flag.ContinueOnError)
	dir := dirFlag(fs)
	as := fs.String("as", "", "the person")
	step := fs.Bool("stepup", false, "make a fresh passkey assertion first")
	quiet := fs.Bool("q", false, "print the status only on a failure (exit 1 unless 2xx)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 2 || fs.NArg() > 3 {
		return errors.New("api needs METHOD PATH [JSON|@file]")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	hc, err := s.client(2 * time.Minute)
	if err != nil {
		return err
	}
	var p *person
	if *as != "" {
		if p, err = s.loadPerson(*as); err != nil {
			return err
		}
	}
	var body []byte
	if fs.NArg() == 3 {
		arg := fs.Arg(2)
		if f, ok := strings.CutPrefix(arg, "@"); ok {
			if body, err = os.ReadFile(f); err != nil { //nolint:gosec // G304: the caller's own file
				return err
			}
		} else {
			body = []byte(arg)
		}
	}
	if *step {
		if p == nil {
			return errors.New("-stepup needs -as")
		}
		if err := s.stepUp(ctx, hc, p); err != nil {
			return err
		}
	}
	status, raw, err := s.call(ctx, hc, p, strings.ToUpper(fs.Arg(0)), fs.Arg(1), body)
	if err != nil {
		return err
	}
	ok := status >= 200 && status < 300
	if !*quiet || !ok {
		fmt.Println(status)
		if len(raw) > 0 {
			fmt.Println(string(raw))
		}
	}
	if !ok {
		os.Exit(1)
	}
	return nil
}

// connection is an assistant's OAuth connection to one module, tokens/<name>-<module>.json (0600).
type connection struct {
	Module   string    `json:"module"`
	Endpoint string    `json:"endpoint"`
	ClientID string    `json:"client_id"`
	Resource string    `json:"resource"`
	Access   string    `json:"access_token"`
	Refresh  string    `json:"refresh_token"`
	Expires  time.Time `json:"expires"`
}

const claudeReturn = "https://claude.ai/api/mcp/auth_callback"

func cmdConnect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	dir := dirFlag(fs)
	as := fs.String("as", "", "the person")
	module := fs.String("module", "", "the module id")
	clientName := fs.String("client", "Claude", "the assistant's client name")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	p, err := s.loadPerson(*as)
	if err != nil {
		return err
	}
	hc, err := s.client(time.Minute)
	if err != nil {
		return err
	}
	// One browser from authorize to the consent: the hub binds the consent transaction to it with a cookie.
	if hc.Jar, err = cookiejar.New(nil); err != nil {
		return err
	}
	c, err := s.connect(ctx, hc, p, *module, *clientName)
	if err != nil {
		return err
	}
	if err := writeJSON(s.path("tokens", strings.ToLower(p.Name)+"-"+*module+".json"), c); err != nil {
		return err
	}
	fmt.Printf("%s connected %s to %s (client %s); tokens in tokens/%s-%s.json\n", p.Name, *clientName, c.Endpoint,
		c.ClientID, strings.ToLower(p.Name), *module)
	return nil
}

// connect runs what an assistant's backend and the hub's consent page do: the 401 and its metadata, DCR, authorize
// with PKCE, the consent in the person's session (after a fresh step-up) and the code exchange.
func (s *state) connect(ctx context.Context, hc *http.Client, p *person, module, clientName string) (connection, error) {
	endpoint := s.Hub + "/mcp/" + module
	status, _, err := s.callOnce(ctx, hc, nil, http.MethodPost, "/mcp/"+module, []byte(`{}`))
	if err != nil || status != http.StatusUnauthorized {
		return connection{}, fmt.Errorf("the MCP door without a token answered %d, want 401 (%w)", status, err)
	}
	status, raw, err := s.callOnce(ctx, hc, nil, http.MethodGet, "/.well-known/oauth-protected-resource/mcp/"+module, nil)
	if err != nil || status != http.StatusOK {
		return connection{}, failed("protected-resource metadata", status, nil, err)
	}
	var prm struct {
		Resource string `json:"resource"`
	}
	if err := json.Unmarshal(raw, &prm); err != nil {
		return connection{}, err
	}
	b, _ := json.Marshal(map[string]any{"redirect_uris": []string{claudeReturn}, "token_endpoint_auth_method": "none",
		"client_name": clientName})
	status, raw, err = s.callOnce(ctx, hc, nil, http.MethodPost, "/oauth/register", b)
	if err != nil || status != http.StatusCreated {
		return connection{}, failed("register", status, raw, err)
	}
	var reg struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil {
		return connection{}, err
	}
	vb := make([]byte, 32)
	_, _ = rand.Read(vb)
	verifier := base64.RawURLEncoding.EncodeToString(vb)
	sum := sha256.Sum256([]byte(verifier))
	state := "st-" + base64.RawURLEncoding.EncodeToString(vb[:6])
	q := url.Values{"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {claudeReturn},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {state}, "resource": {prm.Resource}, "scope": {"mcp"}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.Hub+"/oauth/authorize?"+q.Encode(), nil)
	req.Header.Set("User-Agent", livetest.UserAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return connection{}, err
	}
	_ = resp.Body.Close()
	txn, ok := strings.CutPrefix(resp.Header.Get("Location"), "/consent?txn=")
	if resp.StatusCode != http.StatusFound || !ok {
		return connection{}, fmt.Errorf("authorize answered %d, no consent transaction", resp.StatusCode)
	}
	if err := s.stepUp(ctx, hc, p); err != nil {
		return connection{}, err
	}
	status, raw, err = s.call(ctx, hc, p, http.MethodGet, "/api/oauth/txn/"+txn, nil)
	if err != nil || status != http.StatusOK {
		return connection{}, failed("consent view", status, raw, err)
	}
	status, raw, err = s.call(ctx, hc, p, http.MethodPost, "/api/oauth/txn/"+txn+"/approve", []byte(`{}`))
	if err != nil || status != http.StatusOK {
		return connection{}, failed("consent approve", status, raw, err)
	}
	var approved struct {
		RedirectURL string `json:"redirect_url"`
	}
	if err := json.Unmarshal(raw, &approved); err != nil {
		return connection{}, err
	}
	back, err := url.Parse(approved.RedirectURL)
	if err != nil || back.Query().Get("state") != state || back.Query().Get("code") == "" {
		return connection{}, errors.New("the consent's redirect has no code for this state")
	}
	c := connection{Module: module, Endpoint: endpoint, ClientID: reg.ClientID, Resource: prm.Resource}
	err = s.tokens(ctx, hc, &c, url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")},
		"redirect_uri": {claudeReturn}, "client_id": {reg.ClientID}, "code_verifier": {verifier},
		"resource": {prm.Resource}})
	return c, err
}

// tokens posts to the token endpoint and keeps the answer in c.
func (s *state) tokens(ctx context.Context, hc *http.Client, c *connection, form url.Values) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.Hub+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("token endpoint: %d %s", resp.StatusCode, errCode(raw))
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil {
		return err
	}
	if tok.AccessToken == "" {
		return errors.New("the token endpoint gave no access token")
	}
	c.Access, c.Expires = tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second)
	if tok.RefreshToken != "" {
		c.Refresh = tok.RefreshToken
	}
	return nil
}

func cmdToken(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("token", flag.ContinueOnError)
	dir := dirFlag(fs)
	as := fs.String("as", "", "the person")
	module := fs.String("module", "", "the module id")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	if !reName.MatchString(*as) {
		return errors.New("token needs -as <Name>")
	}
	file := s.path("tokens", strings.ToLower(*as)+"-"+*module+".json")
	var c connection
	if err := readJSON(file, &c); err != nil {
		return err
	}
	hc, err := s.client(time.Minute)
	if err != nil {
		return err
	}
	if err := s.tokens(ctx, hc, &c, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.Refresh},
		"client_id": {c.ClientID}, "resource": {c.Resource}}); err != nil {
		return err
	}
	if err := writeJSON(file, c); err != nil {
		return err
	}
	fmt.Printf("refreshed; valid until %s\n", c.Expires.UTC().Format(time.RFC3339))
	return nil
}

// failed is a refused or failed call: the hub's status and error code, or the transport's error.
func failed(what string, status int, raw []byte, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s: %d %s", what, status, errCode(raw))
}

// signCount is the passkey's signature counter for the next assertion: tenths of a second since 2026-01-01, so it
// only grows, across this tool's runs and next to another authenticator of the same passkey that starts from the same
// clock (a headless browser's virtual one, which counts up by one), and the hub never takes an assertion for a clone.
func signCount() uint32 {
	return uint32(time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) / (100 * time.Millisecond)) //nolint:gosec // G115: fits until 2039
}

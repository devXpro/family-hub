package livetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/descope/virtualwebauthn"
)

// Person is a test person's passkey, made by SignUp: what Login needs to sign in again. Keep its file private (0600):
// it holds the passkey's private key.
type Person struct {
	Hub        string                     `json:"hub"`
	Credential virtualwebauthn.Credential `json:"credential"`
	UserHandle []byte                     `json:"user_handle"`
}

// SignUp makes a test person with a passkey of its own, from a setup link's token (the hub's first person, with
// accountName) or an invite's (accountName ""), as the iPhone app does, and returns the person and a session token
// for the session header. hc nil is http.DefaultClient.
func SignUp(ctx context.Context, hc *http.Client, hub, token, name, accountName string) (Person, string, error) {
	p := Person{Hub: strings.TrimSuffix(hub, "/"), Credential: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
	rp, err := relyingParty(p.Hub)
	if err != nil {
		return Person{}, "", err
	}
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	if err := post(ctx, hc, p.Hub+"/api/auth/register/begin", map[string]string{"token": token, "name": name,
		"account_name": accountName}, &begun); err != nil {
		return Person{}, "", err
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	if err != nil {
		return Person{}, "", fmt.Errorf("livetest: the registration options: %w", err)
	}
	p.UserHandle = []byte(opts.UserID)
	auth := authenticator(p)
	cred := virtualwebauthn.CreateAttestationResponse(rp, auth, p.Credential, *opts)
	session, err := finish(ctx, hc, p.Hub+"/api/auth/register/finish", cred)
	if err != nil {
		return Person{}, "", err
	}
	return p, session, nil
}

// Login signs person p in again and returns a new session token for the session header. hc nil is
// http.DefaultClient.
func Login(ctx context.Context, hc *http.Client, p Person) (string, error) {
	rp, err := relyingParty(p.Hub)
	if err != nil {
		return "", err
	}
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	if err := post(ctx, hc, p.Hub+"/api/auth/login/begin", map[string]any{}, &begun); err != nil {
		return "", err
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(string(begun.Options))
	if err != nil {
		return "", fmt.Errorf("livetest: the sign-in options: %w", err)
	}
	resp := virtualwebauthn.CreateAssertionResponse(rp, authenticator(p), p.Credential, *opts)
	return finish(ctx, hc, p.Hub+"/api/auth/login/finish", resp)
}

// SavePerson writes p to path, readable by its owner only.
func SavePerson(path string, p Person) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// LoadPerson reads a Person that SavePerson wrote.
func LoadPerson(path string) (Person, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the caller's own file
	if err != nil {
		return Person{}, err
	}
	var p Person
	if err := json.Unmarshal(b, &p); err != nil || p.Hub == "" || p.Credential.Key == nil {
		return Person{}, errors.New("livetest: the file holds no person")
	}
	return p, nil
}

func relyingParty(hub string) (virtualwebauthn.RelyingParty, error) {
	u, err := url.Parse(hub)
	if err != nil || u.Hostname() == "" {
		return virtualwebauthn.RelyingParty{}, fmt.Errorf("livetest: %q is no hub URL", hub)
	}
	return virtualwebauthn.RelyingParty{ID: u.Hostname(), Name: "Family Hub", Origin: hub}, nil
}

func authenticator(p Person) virtualwebauthn.Authenticator {
	a := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{BackupEligible: true,
		BackupState: true, UserHandle: p.UserHandle})
	a.AddCredential(p.Credential)
	return a
}

// finish posts a passkey ceremony's answer with the session header transport and returns the session's token.
func finish(ctx context.Context, hc *http.Client, target, credential string) (string, error) {
	var signed struct {
		Session struct {
			Token string `json:"token"`
		} `json:"session"`
	}
	if err := post(ctx, hc, target, map[string]any{"credential": json.RawMessage(credential),
		"session_transport": "header"}, &signed); err != nil {
		return "", err
	}
	if signed.Session.Token == "" {
		return "", errors.New("livetest: the hub gave no session token (are native sessions on?)")
	}
	return signed.Session.Token, nil
}

// post sends body as JSON the way the app does (its User-Agent and the CSRF header, no browser headers) and decodes
// a 200 answer into out. An error names the status and the hub's error code, never a token.
func post(ctx context.Context, hc *http.Client, target string, body, out any) error {
	if hc == nil {
		hc = http.DefaultClient
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("X-Family-Hub", "1")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("livetest: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("livetest: %s answered %d %s", req.URL.Path, resp.StatusCode, e.Error)
	}
	return json.Unmarshal(b, out)
}

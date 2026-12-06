package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// subject is who a module call is for, and the native app it comes through (app API calls only).
type subject struct {
	person  core.PersonID
	account core.AccountID
	name    string
	role    core.Role
	app     string
}

func subjectOf(p core.Person) subject {
	return subject{person: p.ID, account: p.AccountID, name: p.Name, role: p.Role}
}

// minter makes the identity token of one module request (§5.4).
type minter struct {
	signer core.Signer
	issuer string
	now    core.Clock
}

func newMinter(d Deps) minter { return minter{signer: d.Signer, issuer: d.Site.PublicURL, now: d.Now} }

// token signs who's identity for req, a request to module aud exactly as the HTTP client will send it. htu and bh
// come from pkg/contract, the code the modules' verifier checks them with: htu is the request target of req's URL,
// the very bytes of the request line, and bh hashes body.
func (m minter) token(who subject, aud core.ModuleID, client, scope string, req *http.Request, body []byte) (string,
	error) {
	now := m.now().Unix()
	return m.signer.Sign(contract.IdentityClaims{
		Issuer:    m.issuer,
		Audience:  string(aud),
		Subject:   string(who.person),
		Account:   string(who.account),
		Name:      who.name,
		Role:      string(who.role),
		Client:    client,
		Scope:     scope,
		IssuedAt:  now,
		ExpiresAt: now + contract.IdentityTTLSeconds,
		ID:        newJTI(),
		Method:    req.Method,
		Target:    contract.RequestTarget(req),
		BodyHash:  contract.BodyHash(body),
		App:       who.app,
	})
}

// public signs the X-Hub-Public token of req, a request to the public sub-path of module aud's app API: the hub's,
// with scope public and nobody in it, bound to req and body like an identity.
func (m minter) public(aud core.ModuleID, req *http.Request, body []byte) (string, error) {
	now := m.now().Unix()
	return m.signer.Sign(contract.IdentityClaims{
		Issuer:    m.issuer,
		Audience:  string(aud),
		Client:    contract.ClientHub,
		Scope:     contract.ScopePublic,
		IssuedAt:  now,
		ExpiresAt: now + contract.IdentityTTLSeconds,
		ID:        newJTI(),
		Method:    req.Method,
		Target:    contract.RequestTarget(req),
		BodyHash:  contract.BodyHash(body),
	})
}

// newJTI returns 16 random bytes in base64url.
func newJTI() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return base64.RawURLEncoding.EncodeToString(b)
}

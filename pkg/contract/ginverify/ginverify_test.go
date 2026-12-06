package ginverify

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: "https://hub.test", ModuleID: "hello"})
	require.NoError(t, err)

	e := gin.New()
	e.GET(contract.PathStatus, Middleware(v, contract.ScopeStatus), func(c *gin.Context) {
		claims, ok := Claims(c)
		require.True(t, ok)
		c.String(http.StatusOK, claims.Account)
	})

	now := time.Now().Unix()
	tok, err := signer.Sign(contract.IdentityClaims{
		Issuer: "https://hub.test", Audience: "hello", Subject: "per_1", Account: "acc_1", Client: contract.ClientHub,
		Scope: contract.ScopeStatus, IssuedAt: now, ExpiresAt: now + 60, ID: "j1", Method: http.MethodGet,
		Target: contract.PathStatus, BodyHash: contract.BodyHash(nil),
	})
	require.NoError(t, err)

	r := httptest.NewRequest(http.MethodGet, contract.PathStatus, nil)
	r.Header.Set(contract.IdentityHeader, tok)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "acc_1", w.Body.String())

	w = httptest.NewRecorder()
	e.ServeHTTP(w, r) // the same token again: a replay
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Body.String())
}

func TestPublic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: "https://hub.test", ModuleID: "hello"})
	require.NoError(t, err)

	const target = "/api/public/v1/calls/c1"
	e := gin.New()
	e.GET(target, Public(v), func(c *gin.Context) {
		claims, ok := PublicClaims(c)
		require.True(t, ok)
		_, named := Claims(c)
		assert.False(t, named, "nobody is named")
		c.String(http.StatusOK, claims.Scope)
	})

	now := time.Now().Unix()
	tok, err := signer.Sign(contract.IdentityClaims{
		Issuer: "https://hub.test", Audience: "hello", Client: contract.ClientHub, Scope: contract.ScopePublic,
		IssuedAt: now, ExpiresAt: now + 60, ID: "j1", Method: http.MethodGet, Target: target,
		BodyHash: contract.BodyHash(nil),
	})
	require.NoError(t, err)

	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.Header.Set(contract.PublicHeader, tok)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, contract.ScopePublic, w.Body.String())

	r = httptest.NewRequest(http.MethodGet, target, nil)
	r.Header.Set(contract.IdentityHeader, tok)
	w = httptest.NewRecorder()
	e.ServeHTTP(w, r)
	assert.Equal(t, http.StatusUnauthorized, w.Code, "only X-Hub-Public counts")
	assert.Empty(t, w.Body.String())
}

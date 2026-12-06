// Package ginverify adapts the identity verifier of package contract to Gin. It lives apart from package
// contract so that modules without Gin do not pull it in.
package ginverify

import (
	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/pkg/contract"
)

// Middleware lets a request through only with a valid hub identity for scope. It aborts refusals with an empty
// 401 (413 for an oversized body), restores the body and puts the claims in the request context.
func Middleware(v *contract.Verifier, scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		r, _, err := v.Authenticate(c.Request, scope)
		if err != nil {
			c.AbortWithStatus(contract.RefusalStatus(err))
			return
		}
		c.Request = r
		c.Next()
	}
}

// Claims returns the identity Middleware verified for this request.
func Claims(c *gin.Context) (contract.IdentityClaims, bool) {
	return contract.ClaimsFromContext(c.Request.Context())
}

// Public is Middleware for the public sub-path of the app API: it lets a request through only with a valid
// X-Hub-Public token (contract.Verifier.AuthenticatePublic), aborting refusals with an empty 401 (413 for a body
// above contract.MaxPublicBodyBytes). The handler authorizes the request itself; nobody is named.
func Public(v *contract.Verifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		r, _, err := v.AuthenticatePublic(c.Request)
		if err != nil {
			c.AbortWithStatus(contract.RefusalStatus(err))
			return
		}
		c.Request = r
		c.Next()
	}
}

// PublicClaims returns the X-Hub-Public token Public verified for this request.
func PublicClaims(c *gin.Context) (contract.IdentityClaims, bool) {
	return contract.PublicClaimsFromContext(c.Request.Context())
}

// Package ginauth authenticates gin requests with an authkit.Verifier.
package ginauth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ReilEgor/Vaca/authkit"
)

const claimsKey = "authkit.claims"

// Authenticate rejects requests without a valid bearer token and stores the claims in the context.
func Authenticate(verifier authkit.Verifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		token = strings.TrimSpace(token)
		if !ok || token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing bearer token"})
			return
		}
		claims, err := verifier.Verify(c.Request.Context(), token)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
			return
		}
		c.Set(claimsKey, claims)
		c.Next()
	}
}

// RequireRole lets through only accounts of at least the given role; use it after Authenticate.
func RequireRole(minRole authkit.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		if Claims(c).Role.Rank() < minRole.Rank() {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "insufficient permissions"})
			return
		}
		c.Next()
	}
}

// Claims returns the claims of an authenticated request, or the zero value.
func Claims(c *gin.Context) authkit.Claims {
	v, ok := c.Get(claimsKey)
	if !ok {
		return authkit.Claims{}
	}
	claims, ok := v.(authkit.Claims)
	if !ok {
		return authkit.Claims{}
	}
	return claims
}

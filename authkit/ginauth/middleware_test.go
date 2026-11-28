package ginauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/mocks"
)

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name   string
		header string
		role   authkit.Role
		err    error
		want   int
	}{
		{name: "no token", want: http.StatusUnauthorized},
		{name: "bad token", header: "Bearer t", err: authkit.ErrInvalidToken, want: http.StatusUnauthorized},
		{name: "role too low", header: "Bearer t", role: authkit.RoleUser, want: http.StatusForbidden},
		{name: "role enough", header: "Bearer t", role: authkit.RoleAdmin, want: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := mocks.NewVerifier(t)
			if tt.header != "" {
				v.On("Verify", mock.Anything, "t").Return(authkit.Claims{Subject: "u", Role: tt.role}, tt.err)
			}
			r := gin.New()
			r.GET("/", Authenticate(v), RequireRole(authkit.RoleManager), func(c *gin.Context) {
				assert.Equal(t, "u", Claims(c).Subject)
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			req.Header.Set("Authorization", tt.header)
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			assert.Equal(t, tt.want, rec.Code)
		})
	}
}

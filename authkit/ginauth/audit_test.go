package ginauth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/authkit"
)

func TestAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorded := make(chan StaffAction, 10)
	router := func(role authkit.Role) *gin.Engine {
		r := gin.New()
		r.Use(Audit(func(_ context.Context, a StaffAction) error {
			recorded <- a
			return nil
		}))
		g := r.Group("", func(c *gin.Context) { c.Set(claimsKey, authkit.Claims{Subject: "m1", Role: role}) })
		g.GET("/things/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
		g.POST("/things/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		g.POST("/broken", func(c *gin.Context) { c.Status(http.StatusBadRequest) })
		return r
	}
	call := func(role authkit.Role, method, path string) {
		req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
		router(role).ServeHTTP(httptest.NewRecorder(), req)
	}

	call(authkit.RoleUser, http.MethodPost, "/things/1")
	call(authkit.RoleManager, http.MethodGet, "/things/1")
	call(authkit.RoleManager, http.MethodPost, "/broken")
	call(authkit.RoleAdmin, http.MethodPost, "/things/7")

	select {
	case got := <-recorded:
		assert.Equal(t, StaffAction{
			ActorID: "m1", Action: "POST /things/:id", Meta: map[string]string{"id": "7"},
		}, got, "only a successful change of the staff is recorded")
	case <-time.After(time.Second):
		t.Fatal("nothing was recorded")
	}
	assert.Empty(t, recorded)
}

func TestUserServiceRecorder(t *testing.T) {
	assert.Nil(t, UserServiceRecorder("", "t"))

	status := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/internal/activity", r.URL.Path)
		assert.Equal(t, "secret", r.Header.Get("X-Internal-Token"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"actor_id":"m","action":"POST /x"}`, string(body))
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	record := UserServiceRecorder(server.URL, "secret")

	require.NoError(t, record(context.Background(), StaffAction{ActorID: "m", Action: "POST /x"}))
	status = http.StatusUnauthorized
	require.Error(t, record(context.Background(), StaffAction{ActorID: "m", Action: "POST /x"}))
}

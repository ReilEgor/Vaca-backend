package keycloak

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/UserService/internal/domain"
)

// realm imitates the admin API; the answers of creating a user and of assigning a role are set by the test.
func realm(t *testing.T, createStatus, roleStatus int) (*Admin, *[]string) {
	t.Helper()
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			assert.Contains(t, string(body), "client_credentials")
			_, err = w.Write([]byte(`{"access_token":"admin-token"}`))
			assert.NoError(t, err)
			return
		case r.URL.Path == "/admin/realms/r/users":
			assert.Equal(t, "Bearer admin-token", r.Header.Get("Authorization"))
			assert.Contains(t, string(body), `"temporary":true`)
			w.Header().Set("Location", "http://x/admin/realms/r/users/new-id")
			w.WriteHeader(createStatus)
			_, err = w.Write([]byte(`{"errorMessage":"password too short"}`))
			assert.NoError(t, err)
		case r.URL.Path == "/admin/realms/r/roles/manager":
			_, err = w.Write([]byte(`{"id":"role-id","name":"manager"}`))
			assert.NoError(t, err)
		case strings.HasSuffix(r.URL.Path, "/role-mappings/realm"):
			w.WriteHeader(roleStatus)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/gone"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	return New(Config{BaseURL: server.URL, Realm: "r", ClientID: "c", ClientSecret: "s"}), &calls
}

var manager = domain.NewManager{Email: "m@x.io", FirstName: "M", LastName: "N", Password: "Secret-12"}

func TestCreateManager(t *testing.T) {
	admin, calls := realm(t, http.StatusCreated, http.StatusNoContent)

	id, err := admin.CreateManager(context.Background(), manager)

	require.NoError(t, err)
	assert.Equal(t, "new-id", id)
	assert.Contains(t, *calls, "POST /admin/realms/r/users/new-id/role-mappings/realm")
}

func TestCreateManagerFailures(t *testing.T) {
	ctx := context.Background()

	admin, _ := realm(t, http.StatusConflict, 0)
	_, err := admin.CreateManager(ctx, manager)
	require.ErrorIs(t, err, domain.ErrEmailTaken)

	admin, _ = realm(t, http.StatusBadRequest, 0)
	_, err = admin.CreateManager(ctx, manager)
	require.ErrorIs(t, err, domain.ErrInvalidInput)
	require.ErrorContains(t, err, "password too short")

	admin, calls := realm(t, http.StatusCreated, http.StatusForbidden)
	_, err = admin.CreateManager(ctx, manager)
	require.Error(t, err)
	assert.Contains(t, *calls, "DELETE /admin/realms/r/users/new-id", "no account is left without the role")
}

func TestDelete(t *testing.T) {
	admin, _ := realm(t, 0, 0)

	require.NoError(t, admin.Delete(context.Background(), "u1"))
	require.NoError(t, admin.Delete(context.Background(), "gone"))
}

func TestNotConfigured(t *testing.T) {
	admin := New(Config{})

	require.ErrorIs(t, admin.Delete(context.Background(), "u1"), domain.ErrIdentityUnavailable)
	_, err := admin.CreateManager(context.Background(), manager)
	require.ErrorIs(t, err, domain.ErrIdentityUnavailable)
}

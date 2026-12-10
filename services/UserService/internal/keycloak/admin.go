// Package keycloak manages the accounts of the realm through the Keycloak Admin API.
package keycloak

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/services/UserService/internal/domain"
)

const userPath = "/users/"

const (
	requestTimeout = 10 * time.Second
	maxAnswer      = 1 << 20
)

// Config points at the realm and the service account allowed to manage its users.
type Config struct {
	BaseURL      string
	Realm        string
	ClientID     string
	ClientSecret string
}

// Admin implements domain.IdentityProvider.
type Admin struct {
	config Config
	http   *http.Client
}

// New builds the client. Without a secret every call reports that identity management is not configured.
func New(config Config) *Admin {
	return &Admin{config: config, http: &http.Client{Timeout: requestTimeout}}
}

type answer struct {
	status   int
	location string
	body     []byte
}

func (a *Admin) send(ctx context.Context, method, link, token, contentType string, body []byte) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, method, link, bytes.NewReader(body))
	if err != nil {
		return answer{}, fmt.Errorf("build request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := a.http.Do(req)
	if err != nil {
		return answer{}, fmt.Errorf("keycloak request: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if closeErr := res.Body.Close(); readErr == nil {
		readErr = closeErr
	}
	if readErr != nil {
		return answer{}, fmt.Errorf("read keycloak answer: %w", readErr)
	}
	return answer{status: res.StatusCode, location: res.Header.Get("Location"), body: data}, nil
}

func (a *Admin) token(ctx context.Context) (string, error) {
	if a.config.BaseURL == "" || a.config.ClientSecret == "" {
		return "", domain.ErrIdentityUnavailable
	}
	form := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {a.config.ClientID},
		"client_secret": {a.config.ClientSecret},
	}
	link := a.config.BaseURL + "/realms/" + url.PathEscape(a.config.Realm) + "/protocol/openid-connect/token"
	res, err := a.send(ctx, http.MethodPost, link, "", "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return "", err
	}
	var out struct {
		Token string `json:"access_token"`
	}
	if res.status != http.StatusOK || json.Unmarshal(res.body, &out) != nil || out.Token == "" {
		return "", fmt.Errorf("%w: token request got status %d", domain.ErrIdentityUnavailable, res.status)
	}
	return out.Token, nil
}

// call sends a JSON request to the admin API of the realm.
func (a *Admin) call(ctx context.Context, token, method, resource string, payload any) (answer, error) {
	var body []byte
	contentType := ""
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return answer{}, fmt.Errorf("marshal payload: %w", err)
		}
		contentType = "application/json"
	}
	link := a.config.BaseURL + "/admin/realms/" + url.PathEscape(a.config.Realm) + resource
	return a.send(ctx, method, link, token, contentType, body)
}

// CreateManager creates an account with the manager role. The password has to be changed at the first login.
func (a *Admin) CreateManager(ctx context.Context, m domain.NewManager) (string, error) {
	token, err := a.token(ctx)
	if err != nil {
		return "", err
	}
	res, err := a.call(ctx, token, http.MethodPost, "/users", map[string]any{
		"username": m.Email, "email": m.Email, "firstName": m.FirstName, "lastName": m.LastName,
		"enabled": true, "emailVerified": true,
		"credentials": []map[string]any{{"type": "password", "value": m.Password, "temporary": true}},
	})
	if err != nil {
		return "", err
	}
	switch res.status {
	case http.StatusCreated:
	case http.StatusConflict:
		return "", domain.ErrEmailTaken
	case http.StatusBadRequest:
		return "", fmt.Errorf("%w: %s", domain.ErrInvalidInput, reason(res.body))
	default:
		return "", fmt.Errorf("create user got status %d", res.status)
	}
	id := path.Base(res.location)
	if err = a.assignRole(ctx, token, id, string(domain.RoleManager)); err != nil {
		// An account without the role would be an ordinary user nobody asked for.
		if _, delErr := a.call(ctx, token, http.MethodDelete, userPath+url.PathEscape(id), nil); delErr != nil {
			return "", fmt.Errorf("%w; removing the half-made account: %w", err, delErr)
		}
		return "", err
	}
	return id, nil
}

// reason extracts the message of a refused request, such as a broken password policy.
func reason(body []byte) string {
	var out struct {
		Message     string `json:"errorMessage"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &out) == nil {
		if text := strings.TrimSpace(out.Message + " " + out.Description); text != "" {
			return text
		}
	}
	return "the identity provider refused the account"
}

func (a *Admin) assignRole(ctx context.Context, token, userID, name string) error {
	res, err := a.call(ctx, token, http.MethodGet, "/roles/"+url.PathEscape(name), nil)
	if err != nil {
		return err
	}
	var role map[string]any
	if res.status != http.StatusOK || json.Unmarshal(res.body, &role) != nil {
		return fmt.Errorf("read role %s got status %d", name, res.status)
	}
	res, err = a.call(ctx, token, http.MethodPost, userPath+url.PathEscape(userID)+"/role-mappings/realm",
		[]map[string]any{role})
	if err != nil {
		return err
	}
	if res.status != http.StatusNoContent {
		return fmt.Errorf("assign role %s got status %d", name, res.status)
	}
	return nil
}

// Delete removes the account from the realm; an account that is already gone is not an error.
func (a *Admin) Delete(ctx context.Context, userID string) error {
	token, err := a.token(ctx)
	if err != nil {
		return err
	}
	res, err := a.call(ctx, token, http.MethodDelete, userPath+url.PathEscape(userID), nil)
	if err != nil {
		return err
	}
	if res.status != http.StatusNoContent && res.status != http.StatusNotFound {
		return fmt.Errorf("delete user got status %d", res.status)
	}
	return nil
}

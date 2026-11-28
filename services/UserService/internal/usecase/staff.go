package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/ReilEgor/Vaca/services/UserService/internal/domain"
)

const maxAction = 200

// CreateManager creates the account of a manager (admin only, ТЗ 4.1.2.3).
func (u *UserInteractor) CreateManager(
	ctx context.Context, actor domain.Claims, m domain.NewManager,
) (*domain.Profile, error) {
	if actor.Role.Rank() < domain.RoleAdmin.Rank() {
		return nil, domain.ErrForbidden
	}
	m.Email = strings.ToLower(strings.TrimSpace(m.Email))
	m.FirstName, m.LastName = strings.TrimSpace(m.FirstName), strings.TrimSpace(m.LastName)
	if address, err := mail.ParseAddress(m.Email); err != nil || address.Address != m.Email {
		return nil, fmt.Errorf("%w: a valid e-mail is required", domain.ErrInvalidInput)
	}
	if m.FirstName == "" || m.LastName == "" || m.Password == "" {
		return nil, fmt.Errorf("%w: first name, last name and password are required", domain.ErrInvalidInput)
	}
	if utf8.RuneCountInString(m.FirstName+m.LastName) > maxKeyword {
		return nil, fmt.Errorf("%w: the name is too long", domain.ErrInvalidInput)
	}

	id, err := u.Identity.CreateManager(ctx, m)
	if err != nil {
		return nil, fmt.Errorf("create manager account: %w", err)
	}
	// The profile appears in the lists at once, not only after the first login.
	profile, _, err := u.Profiles.Upsert(ctx, domain.Claims{
		Subject: id, Email: m.Email, Username: m.FirstName + " " + m.LastName, Role: domain.RoleManager,
	})
	if err != nil {
		return nil, fmt.Errorf("create manager profile: %w", err)
	}
	u.audit(ctx, id, actor.Subject, domain.ActionManagerCreated, nil)
	return profile, nil
}

// RecordStaffAction notes what a manager or an administrator did in another service.
func (u *UserInteractor) RecordStaffAction(ctx context.Context, actorID, action string, meta map[string]any) error {
	if actorID == "" || action == "" || len(action) > maxAction {
		return fmt.Errorf("%w: actor and action are required", domain.ErrInvalidInput)
	}
	err := u.Activity.Add(ctx, domain.Activity{UserID: actorID, ActorID: actorID, Action: action, Meta: meta})
	if err != nil {
		return fmt.Errorf("record staff action: %w", err)
	}
	return nil
}

// removeIdentity deletes the login of an account. Without identity management only the data can be removed,
// which is logged so that an administrator can finish the job in Keycloak.
func (u *UserInteractor) removeIdentity(ctx context.Context, userID string) error {
	err := u.Identity.Delete(ctx, userID)
	if errors.Is(err, domain.ErrIdentityUnavailable) {
		u.logger.Warn("identity management is unavailable, the login is kept in Keycloak: " + err.Error())
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete login: %w", err)
	}
	return nil
}

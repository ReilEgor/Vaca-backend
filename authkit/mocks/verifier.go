// Package mocks holds test doubles of authkit.
package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/ReilEgor/Vaca/authkit"
)

// Verifier is a testify mock of authkit.Verifier.
type Verifier struct{ mock.Mock }

// NewVerifier builds a mock that asserts its expectations at the end of the test.
func NewVerifier(t interface {
	mock.TestingT
	Cleanup(f func())
},
) *Verifier {
	m := &Verifier{}
	m.Test(t)
	t.Cleanup(func() { m.AssertExpectations(t) })
	return m
}

// Verify implements authkit.Verifier.
func (m *Verifier) Verify(ctx context.Context, token string) (authkit.Claims, error) {
	args := m.Called(ctx, token)
	claims, ok := args.Get(0).(authkit.Claims)
	if !ok {
		claims = authkit.Claims{}
	}
	return claims, args.Error(1) //nolint:wrapcheck // a mock returns what the test configured.
}

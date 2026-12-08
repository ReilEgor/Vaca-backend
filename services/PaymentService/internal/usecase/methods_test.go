package usecase

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

func TestEditMethod(t *testing.T) {
	ctx := context.Background()
	w := newWorld()
	w.repo.methods = []domain.PaymentMethod{
		{ID: 1, Token: "tok_1", ExpMonth: 1, ExpYear: 2030},
		{ID: 2, Token: domain.LiqPayTokenPrefix + "x", Hosted: true},
	}
	label, month, year := "  Work card ", 12, 2031

	m, err := w.EditMethod(ctx, "u", 1, domain.MethodEdit{Label: &label, ExpMonth: &month, ExpYear: &year})
	require.NoError(t, err)
	assert.Equal(t, "Work card", m.Label)
	assert.Equal(t, 12, m.ExpMonth)
	assert.Equal(t, 2031, m.ExpYear)

	_, err = w.EditMethod(ctx, "u", 2, domain.MethodEdit{Label: &label})
	require.NoError(t, err, "a card of the provider can be renamed")
	_, err = w.EditMethod(ctx, "u", 2, domain.MethodEdit{ExpMonth: &month, ExpYear: &year})
	require.ErrorIs(t, err, domain.ErrInvalidInput)

	number, long, past := "4242 4242 4242 4242", "a name that is far too long to be a name of a card", 2000
	for _, bad := range []domain.MethodEdit{
		{Label: &number}, {Label: &long}, {ExpMonth: &month}, {ExpMonth: &month, ExpYear: &past},
	} {
		_, err = w.EditMethod(ctx, "u", 1, bad)
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	}
	_, err = w.EditMethod(ctx, "u", 9, domain.MethodEdit{})
	require.ErrorIs(t, err, domain.ErrNotFound)
}

package usecase

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const maxLabel = 40

// cardNumber finds twelve or more digits written together or in groups.
var cardNumber = regexp.MustCompile(`\d(?:[\s.-]*\d){11,}`)

// EditMethod renames a card or corrects its expiry date (ТЗ 4.1.6.1).
func (b *Billing) EditMethod(
	ctx context.Context, userID string, id int64, edit domain.MethodEdit,
) (*domain.PaymentMethod, error) {
	methods, err := b.repo.ListMethods(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list methods: %w", err)
	}
	i := slices.IndexFunc(methods, func(m domain.PaymentMethod) bool { return m.ID == id })
	if i < 0 {
		return nil, domain.ErrNotFound
	}
	m := methods[i]
	m.UserID = userID
	if edit.Label != nil {
		m.Label = strings.TrimSpace(*edit.Label)
		switch {
		case utf8.RuneCountInString(m.Label) > maxLabel:
			return nil, fmt.Errorf("%w: the name is too long", domain.ErrInvalidInput)
		case cardNumber.MatchString(m.Label):
			// full card details must never be stored (ТЗ 4.1.6.4)
			return nil, fmt.Errorf("%w: the name must not contain a card number", domain.ErrInvalidInput)
		}
	}
	if edit.ExpMonth != nil || edit.ExpYear != nil {
		switch {
		case m.Hosted:
			return nil, fmt.Errorf("%w: the provider keeps the date of this card", domain.ErrInvalidInput)
		case edit.ExpMonth == nil || edit.ExpYear == nil:
			return nil, fmt.Errorf("%w: both the month and the year are required", domain.ErrInvalidInput)
		case !b.validExpiry(*edit.ExpMonth, *edit.ExpYear):
			return nil, fmt.Errorf("%w: the card is expired or the date is wrong", domain.ErrInvalidInput)
		}
		m.ExpMonth, m.ExpYear = *edit.ExpMonth, *edit.ExpYear
	}
	stored, err := b.repo.UpdateMethod(ctx, m)
	if err != nil {
		return nil, fmt.Errorf("edit method: %w", err)
	}
	return stored, nil
}

// validExpiry reports whether a card with this date still works.
func (b *Billing) validExpiry(month, year int) bool {
	now := b.now()
	return month >= 1 && month <= 12 && (year > now.Year() || (year == now.Year() && month >= int(now.Month())))
}

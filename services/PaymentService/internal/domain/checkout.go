package domain

import (
	"context"
	"time"
)

// Providers of payments.
const (
	ProviderSandbox = "sandbox"
	ProviderLiqPay  = "liqpay"
)

// LiqPayTokenPrefix marks the stored cards of LiqPay; only the provider creates them.
const LiqPayTokenPrefix = "tok_lp_"

// CheckoutStatus is the outcome of a visit to the payment page.
type CheckoutStatus string

// Checkout states.
const (
	CheckoutPending CheckoutStatus = "pending"
	CheckoutPaid    CheckoutStatus = "paid"
	CheckoutFailed  CheckoutStatus = "failed"
)

// Checkout is an order the user pays on the page of the provider. An empty plan only adds a card.
type Checkout struct {
	OrderID     string         `json:"order_id"`
	UserID      string         `json:"-"`
	PlanCode    string         `json:"plan"`
	Trial       bool           `json:"trial"`
	AmountCents int64          `json:"amount_cents"`
	Currency    string         `json:"currency"`
	Status      CheckoutStatus `json:"status"`
	CreatedAt   time.Time      `json:"created_at"`
}

// Hold reports whether the money is only blocked to verify the card and released right after.
func (c Checkout) Hold() bool { return c.Trial || c.PlanCode == "" }

// CheckoutForm is posted by the browser to the page of the provider.
type CheckoutForm struct {
	OrderID   string `json:"order_id"`
	URL       string `json:"url"`
	Data      string `json:"data"`
	Signature string `json:"signature"`
}

// PaymentState is what the provider says about the money of an order.
type PaymentState string

// Payment states.
const (
	PaymentPending  PaymentState = "pending"
	PaymentPaid     PaymentState = "paid"
	PaymentFailed   PaymentState = "failed"
	PaymentReversed PaymentState = "reversed"
)

// PaymentResult is a verified answer of the provider.
type PaymentResult struct {
	OrderID     string
	State       PaymentState
	AmountCents int64
	Currency    string
	Reference   string
	Reason      string
	// Card is the token of the card used, when the provider returned one.
	Card *PaymentMethod
}

// Checkouts is a provider with its own payment page.
type Checkouts interface {
	// Mode reports whether this provider is selected and whether payments are accepted.
	Mode(ctx context.Context) (selected, enabled bool, err error)
	Form(ctx context.Context, order Checkout) (*CheckoutForm, error)
	// Verify authenticates a callback.
	Verify(ctx context.Context, data, signature string) (*PaymentResult, error)
	// Status asks the provider about an order.
	Status(ctx context.Context, orderID string) (*PaymentResult, error)
}

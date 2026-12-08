// Package domain holds the entities, errors and ports of the PaymentService.
package domain

import (
	"context"
	"errors"
	"time"
)

// Errors of the service.
var (
	ErrNotFound        = errors.New("not found")
	ErrInvalidInput    = errors.New("invalid input")
	ErrConflict        = errors.New("conflict")
	ErrNoPaymentMethod = errors.New("a payment method is required")
	ErrPaymentDeclined = errors.New("payment declined")
	// ErrRefundRefused is a definite "no" of the provider: no money moved.
	ErrRefundRefused    = errors.New("the refund was refused")
	ErrGatewayUnhandled = errors.New("payment gateway is unavailable")
)

// Tiers of access known to the UserService; every plan grants one of them.
const (
	TierDefault = "default"
	TierPro     = "pro"
)

// Plan is a tariff plan.
type Plan struct {
	Code       string   `json:"code"`
	Name       string   `json:"name"`
	Tier       string   `json:"tier"`
	PriceCents int64    `json:"price_cents"`
	Currency   string   `json:"currency"`
	PeriodDays int      `json:"period_days"`
	TrialDays  int      `json:"trial_days"`
	Features   []string `json:"features"`
	Active     bool     `json:"active"`
}

// PaymentMethod is a card reference. Full card data is never accepted or stored (ТЗ 4.1.6.4):
// the client tokenizes the card at the gateway and sends only the token and display data.
type PaymentMethod struct {
	ID        int64  `json:"id"`
	UserID    string `json:"-"`
	Token     string `json:"-"`
	Brand     string `json:"brand"`
	Last4     string `json:"last4"`
	ExpMonth  int    `json:"exp_month"`
	ExpYear   int    `json:"exp_year"`
	IsDefault bool   `json:"is_default"`
	// Label is the name the owner gave to the card.
	Label string `json:"label"`
	// Hosted reports a card saved on the page of the provider.
	Hosted bool `json:"hosted"`
}

// MethodEdit changes a stored card; nil fields stay. The number is never stored, so another card is
// added instead of editing it.
type MethodEdit struct {
	Label    *string
	ExpMonth *int
	ExpYear  *int
}

// SubscriptionStatus is the billing state of a subscription.
type SubscriptionStatus string

// Subscription states.
const (
	StatusTrialing SubscriptionStatus = "trialing"
	StatusActive   SubscriptionStatus = "active"
	StatusPastDue  SubscriptionStatus = "past_due"
	StatusExpired  SubscriptionStatus = "expired"
)

// Subscription is the single subscription of a user.
type Subscription struct {
	UserID    string             `json:"user_id"`
	PlanCode  string             `json:"plan"`
	Tier      string             `json:"tier"`
	Status    SubscriptionStatus `json:"status"`
	PeriodEnd time.Time          `json:"period_end"`
	AutoRenew bool               `json:"auto_renew"`
	TrialUsed bool               `json:"trial_used"`
	// FailedAttempts counts the declined renewals of the current period.
	FailedAttempts int `json:"-"`
	// NextAttempt delays the next renewal attempt after a decline.
	NextAttempt time.Time `json:"-"`
	// RemindedFor is the period end the "charge in 3 days" reminder was sent for.
	RemindedFor *time.Time `json:"-"`
	// Synced reports whether the UserService knows the current tier.
	Synced bool `json:"-"`
}

// Live reports whether the subscription still grants its tier.
func (s Subscription) Live() bool { return s.Status != StatusExpired }

// TransactionKind separates charges from refunds.
type TransactionKind string

// Transaction kinds.
const (
	KindCharge TransactionKind = "charge"
	KindRefund TransactionKind = "refund"
)

// TransactionStatus is the outcome of a money movement.
type TransactionStatus string

// Transaction states.
const (
	TxPending   TransactionStatus = "pending"
	TxSucceeded TransactionStatus = "succeeded"
	TxFailed    TransactionStatus = "failed"
)

// Transaction is a charge or a refund.
type Transaction struct {
	ID             int64             `json:"id"`
	UserID         string            `json:"user_id"`
	PlanCode       string            `json:"plan"`
	AmountCents    int64             `json:"amount_cents"`
	Currency       string            `json:"currency"`
	Kind           TransactionKind   `json:"kind"`
	Status         TransactionStatus `json:"status"`
	GatewayRef     string            `json:"gateway_ref,omitempty"`
	IdempotencyKey string            `json:"-"`
	RefundOf       *int64            `json:"refund_of,omitempty"`
	Error          string            `json:"error,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	// RefundedCents is how much of a charge was returned; filled in the history only.
	RefundedCents int64 `json:"refunded_cents,omitempty"`
}

// Stats is the financial summary of the platform.
type Stats struct {
	ChargedCents  int64            `json:"charged_cents"`
	RefundedCents int64            `json:"refunded_cents"`
	FailedCharges int64            `json:"failed_charges"`
	ByPlan        map[string]int64 `json:"live_subscriptions_by_plan"`
}

// Repository stores billing data.
type Repository interface {
	ListPlans(ctx context.Context, includeInactive bool) ([]Plan, error)
	GetPlan(ctx context.Context, code string) (*Plan, error)
	SavePlan(ctx context.Context, p Plan) error
	DeactivatePlan(ctx context.Context, code string) error

	ListMethods(ctx context.Context, userID string) ([]PaymentMethod, error)
	// AddMethod stores a method; the first one, or one marked default, becomes the default.
	AddMethod(ctx context.Context, m PaymentMethod) (*PaymentMethod, error)
	SetDefaultMethod(ctx context.Context, userID string, id int64) error
	// UpdateMethod stores the label and the expiry date of the card.
	UpdateMethod(ctx context.Context, m PaymentMethod) (*PaymentMethod, error)
	DeleteMethod(ctx context.Context, userID string, id int64) error

	// WithUserLock serializes billing operations of one user across replicas.
	WithUserLock(ctx context.Context, userID string, fn func(context.Context) error) error

	GetSubscription(ctx context.Context, userID string) (*Subscription, error)
	SaveSubscription(ctx context.Context, s Subscription) error
	// Due lists live subscriptions whose period is over and whose next attempt time has come.
	Due(ctx context.Context, now time.Time, limit int) ([]Subscription, error)
	// Renewing lists auto-renewing subscriptions ending before the moment that were not reminded yet.
	Renewing(ctx context.Context, before time.Time, limit int) ([]Subscription, error)
	Unsynced(ctx context.Context, limit int) ([]Subscription, error)

	// BeginTransaction inserts a pending transaction. When the idempotency key exists, the stored
	// transaction is returned with created=false.
	BeginTransaction(ctx context.Context, t Transaction) (stored *Transaction, created bool, err error)
	// Refunds lists the refunds of a charge, in every state.
	Refunds(ctx context.Context, chargeID int64) ([]Transaction, error)
	// FinishTransaction stores the outcome and, in the same database transaction, the new subscription.
	FinishTransaction(ctx context.Context, t Transaction, s *Subscription) error
	GetTransaction(ctx context.Context, id int64) (*Transaction, error)
	ListTransactions(ctx context.Context, userID string, limit, offset int) ([]Transaction, int64, error)
	Stats(ctx context.Context) (Stats, error)

	SaveCheckout(ctx context.Context, c Checkout) error
	GetCheckout(ctx context.Context, orderID string) (*Checkout, error)
	PendingCheckouts(ctx context.Context, since time.Time, limit int) ([]Checkout, error)
}

// Gateway is the payment provider.
type Gateway interface {
	// Charge returns the provider reference; it wraps ErrPaymentDeclined for a refused card.
	// The same idempotency key must never move money twice.
	Charge(ctx context.Context, token string, amountCents int64, currency, idempotencyKey string) (string, error)
	Refund(ctx context.Context, ref string, amountCents int64, idempotencyKey string) (string, error)
}

// Accounts propagates the tier to the UserService.
type Accounts interface {
	SetPlan(ctx context.Context, userID, tier string, expiresAt *time.Time) error
}

// Reminders sends billing messages.
type Reminders interface {
	Notify(ctx context.Context, userID, dedupKey, title, body string) error
}

// Billing is the application logic seen by the transport.
type Billing interface {
	Plans(ctx context.Context, includeInactive bool) ([]Plan, error)
	SavePlan(ctx context.Context, p Plan) error
	DeletePlan(ctx context.Context, code string) error

	Methods(ctx context.Context, userID string) ([]PaymentMethod, error)
	AddMethod(ctx context.Context, m PaymentMethod) (*PaymentMethod, error)
	SetDefaultMethod(ctx context.Context, userID string, id int64) error
	EditMethod(ctx context.Context, userID string, id int64, edit MethodEdit) (*PaymentMethod, error)
	DeleteMethod(ctx context.Context, userID string, id int64) error

	Subscription(ctx context.Context, userID string) (*Subscription, error)
	Subscribe(ctx context.Context, userID, planCode string, trial bool) (*Subscription, error)
	CancelAutoRenew(ctx context.Context, userID string) (*Subscription, error)

	Provider(ctx context.Context) (string, error)
	StartCheckout(ctx context.Context, userID, planCode string, trial bool) (*CheckoutForm, error)
	ConfirmCheckout(ctx context.Context, userID, orderID string) (*Checkout, error)
	Callback(ctx context.Context, data, signature string) error

	Transactions(ctx context.Context, userID string, limit, offset int) ([]Transaction, int64, error)
	// Receipt returns the transaction if it belongs to the user.
	Receipt(ctx context.Context, userID string, id int64) (*Transaction, error)

	GrantPremium(ctx context.Context, userID string, days int) (*Subscription, error)
	// Refund returns the amount of a charge; zero returns everything that is left of it.
	Refund(ctx context.Context, txID, amountCents int64) (*Transaction, error)
	Stats(ctx context.Context) (Stats, error)
}

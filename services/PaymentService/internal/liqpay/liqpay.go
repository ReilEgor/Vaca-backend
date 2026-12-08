// Package liqpay speaks the LiqPay API: the hosted checkout page, its signed callbacks and the
// server requests (https://www.liqpay.ua/doc).
//
// The card is entered on the LiqPay page only. The service receives a card token, which later renews
// the subscription without the customer.
package liqpay

import (
	"context"
	"crypto/sha1" //nolint:gosec // the signature algorithm is set by LiqPay.
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

// DefaultURL is the LiqPay host.
const DefaultURL = "https://www.liqpay.ua"

const (
	version        = 3
	requestTimeout = 15 * time.Second
	maxResponse    = 1 << 20
	centsPerUnit   = 100

	// refPrefix marks the gateway references of LiqPay; the rest is the order id.
	refPrefix = "lp_"
	// tokenPrefix marks the stored cards of LiqPay: tok_lp_<payer ip>|<card token>.
	tokenPrefix = domain.LiqPayTokenPrefix
	fallbackIP  = "127.0.0.1"

	notFound = "payment_not_found"
)

// Keys gives the current merchant keys, which the administrator can change at any time.
type Keys interface {
	// Credentials returns the public and the private key.
	Credentials(ctx context.Context) (string, string, error)
	// Mode reports whether LiqPay is the selected provider and whether payments are accepted.
	Mode(ctx context.Context) (selected, enabled bool, err error)
}

// Client implements domain.Gateway and domain.Checkouts.
type Client struct {
	keys Keys

	base      string
	serverURL string
	resultURL string
	http      *http.Client
}

// NewClient builds the client. serverURL receives the callbacks and may be empty when the service
// has no public address; resultURL is the page the customer returns to.
func NewClient(keys Keys, base, serverURL, resultURL string) *Client {
	return &Client{
		keys: keys, base: strings.TrimRight(base, "/"), serverURL: serverURL, resultURL: resultURL,
		http: &http.Client{Timeout: requestTimeout},
	}
}

// Sign returns base64(sha1(private_key + data + private_key)).
func Sign(privateKey, data string) string {
	sum := sha1.Sum([]byte(privateKey + data + privateKey)) //nolint:gosec // set by LiqPay.
	return base64.StdEncoding.EncodeToString(sum[:])
}

// payment is the part of a callback or of a request answer the service uses.
type payment struct {
	Result         string      `json:"result"`
	Status         string      `json:"status"`
	Action         string      `json:"action"`
	OrderID        string      `json:"order_id"`
	PublicKey      string      `json:"public_key"`
	Amount         json.Number `json:"amount"`
	Currency       string      `json:"currency"`
	CardToken      string      `json:"card_token"`
	CardMask       string      `json:"sender_card_mask2"`
	CardType       string      `json:"sender_card_type"`
	IP             string      `json:"ip"`
	ErrCode        string      `json:"err_code"`
	ErrDescription string      `json:"err_description"`
}

func (p payment) reason() string {
	return strings.TrimSpace(p.Status + " " + p.ErrCode + " " + p.ErrDescription)
}

// state classifies the status of a payment.
func (p payment) state(publicKey string) domain.PaymentState {
	switch p.Status {
	case "success", "wait_compensation", "wait_accept":
		return domain.PaymentPaid
	case "sandbox": // older test merchants report successful test payments this way
		if strings.HasPrefix(publicKey, "sandbox_") {
			return domain.PaymentPaid
		}
	case "hold_wait": // a pre-authorization holds the money until it is completed or released
		if p.Action == "auth" {
			return domain.PaymentPaid
		}
	case "failure", "error":
		return domain.PaymentFailed
	case "reversed":
		return domain.PaymentReversed
	}
	return domain.PaymentPending
}

func (p payment) result(publicKey string) *domain.PaymentResult {
	out := &domain.PaymentResult{
		OrderID: p.OrderID, State: p.state(publicKey), Currency: p.Currency, Reason: p.reason(),
		Reference: refPrefix + p.OrderID,
	}
	if amount, err := p.Amount.Float64(); err == nil {
		out.AmountCents = int64(math.Round(amount * centsPerUnit))
	}
	if p.CardToken != "" {
		ip := p.IP
		if ip == "" {
			ip = fallbackIP
		}
		// The mask looks like 424242*42: only the last two digits are known.
		digits := p.CardMask[max(len(p.CardMask)-2, 0):]
		brand := p.CardType
		if brand == "" {
			brand = "card"
		}
		out.Card = &domain.PaymentMethod{
			Token: tokenPrefix + ip + "|" + p.CardToken, Brand: brand,
			Last4: ("****" + digits)[len(digits):], IsDefault: true,
		}
	}
	return out
}

// encode adds the common fields and signs the parameters.
func encode(publicKey, privateKey string, params map[string]any) (string, string, error) {
	params["version"] = version
	params["public_key"] = publicKey
	raw, err := json.Marshal(params)
	if err != nil {
		return "", "", fmt.Errorf("marshal: %w", err)
	}
	data := base64.StdEncoding.EncodeToString(raw)
	return data, Sign(privateKey, data), nil
}

func decimal(cents int64) float64 { return float64(cents) / centsPerUnit }

// Mode implements domain.Checkouts.
func (c *Client) Mode(ctx context.Context) (bool, bool, error) {
	selected, enabled, err := c.keys.Mode(ctx)
	if err != nil {
		return false, false, fmt.Errorf("gateway mode: %w", err)
	}
	return selected, enabled, nil
}

// Form implements domain.Checkouts: the fields the browser posts to the LiqPay page.
func (c *Client) Form(ctx context.Context, order domain.Checkout) (*domain.CheckoutForm, error) {
	public, private, err := c.keys.Credentials(ctx)
	if err != nil {
		return nil, fmt.Errorf("credentials: %w", err)
	}
	action, description := "pay", "Vaca "+order.PlanCode+" subscription"
	if order.Hold() {
		action, description = "auth", "Vaca card verification, the amount is released"
	}
	params := map[string]any{
		"action": action, "amount": decimal(order.AmountCents), "currency": order.Currency,
		"description": description, "order_id": order.OrderID, "language": "en",
		"recurringbytoken": "1", "result_url": c.resultURL + "?order=" + url.QueryEscape(order.OrderID),
	}
	if c.serverURL != "" {
		params["server_url"] = c.serverURL
	}
	data, signature, err := encode(public, private, params)
	if err != nil {
		return nil, err
	}
	return &domain.CheckoutForm{
		OrderID: order.OrderID, URL: c.base + "/api/3/checkout", Data: data, Signature: signature,
	}, nil
}

// Verify implements domain.Checkouts: it accepts only a callback signed with the private key.
func (c *Client) Verify(ctx context.Context, data, signature string) (*domain.PaymentResult, error) {
	public, private, err := c.keys.Credentials(ctx)
	if err != nil {
		return nil, fmt.Errorf("credentials: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(Sign(private, data)), []byte(signature)) != 1 {
		return nil, fmt.Errorf("%w: wrong signature", domain.ErrInvalidInput)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("%w: bad data", domain.ErrInvalidInput)
	}
	var p payment
	if err = json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: bad data", domain.ErrInvalidInput)
	}
	if p.OrderID == "" || p.PublicKey != public {
		return nil, fmt.Errorf("%w: the callback is for another merchant", domain.ErrInvalidInput)
	}
	return p.result(public), nil
}

func (c *Client) request(ctx context.Context, params map[string]any) (payment, string, error) {
	var p payment
	public, private, err := c.keys.Credentials(ctx)
	if err != nil {
		return p, "", fmt.Errorf("credentials: %w", err)
	}
	data, signature, err := encode(public, private, params)
	if err != nil {
		return p, public, err
	}
	form := url.Values{"data": {data}, "signature": {signature}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/request",
		strings.NewReader(form.Encode()))
	if err != nil {
		return p, public, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return p, public, fmt.Errorf("call liqpay: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			slog.Debug("closing response body failed", slog.Any("error", closeErr))
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return p, public, fmt.Errorf("liqpay answered %d", resp.StatusCode)
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&p); err != nil {
		return p, public, fmt.Errorf("decode the answer: %w", err)
	}
	return p, public, nil
}

// lookup asks for the state of an order. An unknown order, or a refused request, is pending: neither
// says anything about the money.
func (c *Client) lookup(ctx context.Context, orderID string) (*domain.PaymentResult, error) {
	p, public, err := c.request(ctx, map[string]any{"action": "status", "order_id": orderID})
	if err != nil {
		return nil, err
	}
	p.OrderID = orderID
	out := p.result(public)
	if p.ErrCode == notFound || (p.Result == "error" && p.Action == "") {
		out.State = domain.PaymentPending
		if p.ErrCode != notFound {
			slog.Warn("liqpay refused the status request", slog.String("reason", p.reason()))
		}
	}
	return out, nil
}

// Status implements domain.Checkouts.
func (c *Client) Status(ctx context.Context, orderID string) (*domain.PaymentResult, error) {
	return c.lookup(ctx, orderID)
}

// Charge implements domain.Gateway with a stored card. The idempotency key is the order id, so a
// repeated call finds the earlier payment instead of taking the money again.
func (c *Client) Charge(
	ctx context.Context, token string, amountCents int64, currency, key string,
) (string, error) {
	ip, card, ok := strings.Cut(strings.TrimPrefix(token, tokenPrefix), "|")
	if !strings.HasPrefix(token, tokenPrefix) || !ok {
		return "", fmt.Errorf("%w: not a LiqPay card", domain.ErrPaymentDeclined)
	}
	earlier, err := c.lookup(ctx, key)
	if err != nil {
		return "", err
	}
	switch earlier.State {
	case domain.PaymentPaid, domain.PaymentReversed:
		return earlier.Reference, nil
	case domain.PaymentFailed:
		return "", fmt.Errorf("%w: %s", domain.ErrPaymentDeclined, earlier.Reason)
	case domain.PaymentPending:
	}
	p, public, err := c.request(ctx, map[string]any{
		"action": "paytoken", "amount": decimal(amountCents), "currency": currency, "card_token": card,
		"ip": ip, "order_id": key, "description": "Vaca subscription renewal", "is_recurring": true,
	})
	if err != nil {
		return "", err
	}
	switch p.state(public) {
	case domain.PaymentPaid:
		return refPrefix + key, nil
	case domain.PaymentFailed:
		slog.Warn("liqpay declined a renewal", slog.String("reason", p.reason()))
		return "", fmt.Errorf("%w: %s", domain.ErrPaymentDeclined, p.reason())
	case domain.PaymentPending, domain.PaymentReversed:
	}
	return "", errors.New("the payment is not finished: " + p.reason())
}

// Refund implements domain.Gateway; ref names the order of the original payment.
func (c *Client) Refund(ctx context.Context, ref string, amountCents int64, _ string) (string, error) {
	orderID := strings.TrimPrefix(ref, refPrefix)
	earlier, err := c.lookup(ctx, orderID)
	if err != nil {
		return "", err
	}
	// Only a request for the whole payment can be taken for done already: a part has to be asked for.
	if earlier.State == domain.PaymentReversed && earlier.AmountCents > 0 && amountCents >= earlier.AmountCents {
		return "lp_refund_" + orderID, nil
	}
	p, _, err := c.request(ctx, map[string]any{
		"action": "refund", "amount": decimal(amountCents), "order_id": orderID,
	})
	if err != nil {
		return "", err
	}
	if p.Result != "ok" && p.Status != "reversed" {
		return "", fmt.Errorf("%w by liqpay: %s", domain.ErrRefundRefused, p.reason())
	}
	return "lp_refund_" + orderID, nil
}

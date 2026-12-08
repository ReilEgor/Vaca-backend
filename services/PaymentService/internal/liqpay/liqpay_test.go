package liqpay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

type keys struct{}

func (keys) Credentials(context.Context) (string, string, error) { return "sandbox_pub", "priv", nil }
func (keys) Mode(context.Context) (bool, bool, error)            { return true, true, nil }

func decode(t *testing.T, data string) map[string]any {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(data)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

// api answers /api/request by the action and remembers the calls.
func api(t *testing.T, answers map[string]string) (*Client, *[]map[string]any) {
	t.Helper()
	calls := &[]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := r.PostFormValue("data")
		assert.Equal(t, Sign("priv", data), r.PostFormValue("signature"))
		params := decode(t, data)
		*calls = append(*calls, params)
		action, ok := params["action"].(string)
		assert.True(t, ok)
		_, err := w.Write([]byte(answers[action]))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	return NewClient(keys{}, server.URL, "", "http://site/profile/billing"), calls
}

const unknown = `{"result":"error","status":"error","err_code":"payment_not_found"}`

func TestSign(t *testing.T) {
	// base64(sha1("key" + "data" + "key"))
	assert.Equal(t, "/bJF19N2dzj0CLaRP1h853MAvK0=", Sign("key", "data"))
}

func TestForm(t *testing.T) {
	c := NewClient(keys{}, DefaultURL, "https://api/callback", "http://site/profile/billing")

	form, err := c.Form(context.Background(), domain.Checkout{
		OrderID: "vaca-1", PlanCode: "pro", AmountCents: 999, Currency: "USD",
	})

	require.NoError(t, err)
	assert.Equal(t, "https://www.liqpay.ua/api/3/checkout", form.URL)
	assert.Equal(t, Sign("priv", form.Data), form.Signature)
	params := decode(t, form.Data)
	assert.Equal(t, "pay", params["action"])
	assert.InEpsilon(t, 9.99, params["amount"], 1e-9)
	assert.Equal(t, "1", params["recurringbytoken"])
	assert.Equal(t, "https://api/callback", params["server_url"])
	assert.Equal(t, "http://site/profile/billing?order=vaca-1", params["result_url"])

	form, err = c.Form(context.Background(), domain.Checkout{OrderID: "vaca-2", AmountCents: 100, Currency: "USD"})
	require.NoError(t, err)
	assert.Equal(t, "auth", decode(t, form.Data)["action"], "adding a card only blocks the money")
}

func TestVerify(t *testing.T) {
	c := NewClient(keys{}, DefaultURL, "", "")
	ctx := context.Background()
	signed := func(body string) (string, string) {
		data := base64.StdEncoding.EncodeToString([]byte(body))
		return data, Sign("priv", data)
	}

	data, signature := signed(`{"public_key":"sandbox_pub","order_id":"vaca-1","status":"success",
		"action":"pay","amount":9.99,"currency":"USD","card_token":"CT","sender_card_mask2":"424242*42",
		"sender_card_type":"visa","ip":"1.2.3.4"}`)
	result, err := c.Verify(ctx, data, signature)
	require.NoError(t, err)
	assert.Equal(t, domain.PaymentPaid, result.State)
	assert.EqualValues(t, 999, result.AmountCents)
	assert.Equal(t, "lp_vaca-1", result.Reference)
	assert.Equal(t, "tok_lp_1.2.3.4|CT", result.Card.Token)
	assert.Equal(t, "**42", result.Card.Last4)

	_, err = c.Verify(ctx, data, Sign("other", data))
	require.ErrorIs(t, err, domain.ErrInvalidInput)

	data, signature = signed(`{"public_key":"someone","order_id":"vaca-1","status":"success"}`)
	_, err = c.Verify(ctx, data, signature)
	require.ErrorIs(t, err, domain.ErrInvalidInput)

	for body, state := range map[string]domain.PaymentState{
		`"status":"failure"`:                   domain.PaymentFailed,
		`"status":"reversed"`:                  domain.PaymentReversed,
		`"status":"3ds_verify"`:                domain.PaymentPending,
		`"status":"sandbox"`:                   domain.PaymentPaid,
		`"status":"hold_wait","action":"auth"`: domain.PaymentPaid,
		`"status":"hold_wait","action":"hold"`: domain.PaymentPending,
	} {
		data, signature = signed(`{"public_key":"sandbox_pub","order_id":"o",` + body + `}`)
		result, err = c.Verify(ctx, data, signature)
		require.NoError(t, err)
		assert.Equal(t, state, result.State, body)
		assert.Nil(t, result.Card)
	}
}

func TestCharge(t *testing.T) {
	ctx := context.Background()
	const token = "tok_lp_1.2.3.4|CT"

	t.Run("charges the stored card", func(t *testing.T) {
		c, calls := api(t, map[string]string{
			"status": unknown, "paytoken": `{"result":"ok","status":"success","action":"paytoken"}`,
		})

		ref, err := c.Charge(ctx, token, 999, "USD", "renew:u:1:0")

		require.NoError(t, err)
		assert.Equal(t, "lp_renew:u:1:0", ref)
		require.Len(t, *calls, 2)
		assert.Equal(t, "CT", (*calls)[1]["card_token"])
		assert.Equal(t, "1.2.3.4", (*calls)[1]["ip"])
	})

	t.Run("never charges an order twice", func(t *testing.T) {
		c, calls := api(t, map[string]string{"status": `{"result":"ok","status":"success","action":"paytoken"}`})

		_, err := c.Charge(ctx, token, 999, "USD", "k")

		require.NoError(t, err)
		assert.Len(t, *calls, 1)
	})

	t.Run("tells a decline from an unfinished payment", func(t *testing.T) {
		c, _ := api(t, map[string]string{
			"status":   unknown,
			"paytoken": `{"result":"error","status":"failure","action":"paytoken","err_code":"limit"}`,
		})
		_, err := c.Charge(ctx, token, 999, "USD", "k")
		require.ErrorIs(t, err, domain.ErrPaymentDeclined)

		c, _ = api(t, map[string]string{"status": unknown, "paytoken": `{"result":"ok","status":"processing"}`})
		_, err = c.Charge(ctx, token, 999, "USD", "k")
		require.Error(t, err)
		require.NotErrorIs(t, err, domain.ErrPaymentDeclined)

		_, err = c.Charge(ctx, "tok_sandbox", 999, "USD", "k")
		require.ErrorIs(t, err, domain.ErrPaymentDeclined)
	})
}

func TestRefundAndStatus(t *testing.T) {
	ctx := context.Background()

	c, calls := api(t, map[string]string{
		"status": `{"result":"ok","status":"success","action":"pay"}`,
		"refund": `{"result":"ok","status":"reversed"}`,
	})
	_, err := c.Refund(ctx, "lp_vaca-1", 999, "refund:1")
	require.NoError(t, err)
	assert.Equal(t, "vaca-1", (*calls)[1]["order_id"])

	reversed := `{"result":"ok","status":"reversed","action":"pay","amount":9.99}`
	c, calls = api(t, map[string]string{"status": reversed})
	_, err = c.Refund(ctx, "lp_vaca-1", 999, "refund:1")
	require.NoError(t, err)
	assert.Len(t, *calls, 1, "already returned")

	// a part is not taken for done: the provider has to answer, and its refusal is definite
	c, calls = api(t, map[string]string{"status": reversed, "refund": `{"result":"error","err_code":"x"}`})
	_, err = c.Refund(ctx, "lp_vaca-1", 300, "refund:1:300")
	require.ErrorIs(t, err, domain.ErrRefundRefused)
	assert.Len(t, *calls, 2)

	c, _ = api(t, map[string]string{"status": unknown, "refund": `{"result":"error","err_code":"x"}`})
	_, err = c.Refund(ctx, "lp_vaca-1", 999, "refund:1")
	require.Error(t, err)

	// an order the customer never paid, or a refused request, says nothing about the money
	for _, body := range []string{unknown, `{"result":"error","status":"error","err_code":"invalid_signature"}`} {
		c, _ = api(t, map[string]string{"status": body})
		result, statusErr := c.Status(ctx, "vaca-1")
		require.NoError(t, statusErr)
		assert.Equal(t, domain.PaymentPending, result.State)
		assert.Equal(t, "vaca-1", result.OrderID)
	}
}

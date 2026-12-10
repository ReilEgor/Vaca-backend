package rest

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/mocks"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestBotName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	v := mocks.NewVerifier(t)
	v.On("Verify", mock.Anything, "tok").Return(authkit.Claims{Subject: "u1"}, nil).Maybe()
	var failure error
	s := NewServer(&fakeNotifier{}, v, &fakeBot{}, &fakeSender{}, Config{
		BotName: func(context.Context) (string, error) { return "vaca_bot", failure },
	})
	const path = "/api/v1/notifications/bot"

	got := serve(s, http.MethodGet, path, "", bearer)
	assert.Equal(t, http.StatusOK, got.Code)
	assert.JSONEq(t, `{"username":"vaca_bot"}`, got.Body.String())

	assert.Equal(t, http.StatusUnauthorized, serve(s, http.MethodGet, path, "", nil).Code)

	failure = errors.New("telegram is down")
	assert.Equal(t, http.StatusBadGateway, serve(s, http.MethodGet, path, "", bearer).Code)
}

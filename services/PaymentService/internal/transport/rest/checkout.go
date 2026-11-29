package rest

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// maxCallback bounds the body of a provider callback.
const maxCallback = 64 << 10

func (s *Server) provider(c *gin.Context) {
	name, err := s.uc.Provider(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"provider": name}, err)
}

func (s *Server) startCheckout(c *gin.Context) {
	var req struct {
		Plan  string `json:"plan"`
		Trial bool   `json:"trial"`
	}
	if !bind(c, &req) {
		return
	}
	form, err := s.uc.StartCheckout(c.Request.Context(), userID(c), req.Plan, req.Trial)
	respond(c, http.StatusCreated, form, err)
}

func (s *Server) confirmCheckout(c *gin.Context) {
	order, err := s.uc.ConfirmCheckout(c.Request.Context(), userID(c), c.Param("order"))
	respond(c, http.StatusOK, order, err)
}

// callback is called by LiqPay itself: there is no user token, the signature authenticates it.
func (s *Server) callback(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCallback)
	data, signature := c.PostForm("data"), c.PostForm("signature")
	if data == "" || signature == "" {
		fail(c, http.StatusBadRequest, "data and signature are required")
		return
	}
	respond(c, http.StatusNoContent, nil, s.uc.Callback(c.Request.Context(), data, signature))
}

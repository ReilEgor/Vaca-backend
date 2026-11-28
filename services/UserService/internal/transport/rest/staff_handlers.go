package rest

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ReilEgor/Vaca/services/UserService/internal/domain"
)

func (s *Server) createManager(c *gin.Context) {
	var req domain.NewManager
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "invalid request body")
		return
	}
	profile, err := s.uc.CreateManager(c.Request.Context(), claimsOf(c), req)
	if err != nil {
		s.respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, profile)
}

type staffActionRequest struct {
	ActorID string         `json:"actor_id"`
	Action  string         `json:"action"`
	Meta    map[string]any `json:"meta"`
}

func (s *Server) recordStaffAction(c *gin.Context) {
	var req staffActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "invalid request body")
		return
	}
	if err := s.uc.RecordStaffAction(c.Request.Context(), req.ActorID, req.Action, req.Meta); err != nil {
		s.respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

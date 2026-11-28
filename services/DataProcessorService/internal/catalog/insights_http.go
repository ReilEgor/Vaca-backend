package catalog

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"
)

const maxSkillIDs = 500

// Statistics is what the handlers of the extended analytics need from the store.
type Statistics interface {
	Insights(ctx context.Context, f AnalyticsFilter) (*Insights, error)
	SkillsOf(ctx context.Context, ids []int64) ([]SkillCount, error)
	Rules(ctx context.Context) (*Rules, error)
	SaveRules(ctx context.Context, r Rules) error
	Refresh(ctx context.Context) error
}

// insightRoutes serves the dashboard cards to everyone and the aggregation rules to administrators.
func (a *api) insightRoutes(analytics *gin.RouterGroup, verifier authkit.Verifier) {
	analytics.GET("/insights", a.insights)
	analytics.GET("/skills", a.skillsOf)

	admin := analytics.Group("", ginauth.Authenticate(verifier), ginauth.RequireRole(authkit.RoleAdmin))
	admin.GET("/rules", a.rules)
	admin.PUT("/rules", a.saveRules)
	admin.POST("/refresh", a.refresh)
}

func (a *api) insights(c *gin.Context) {
	if f, ok := a.filter(c); ok {
		result, err := a.repo.Insights(c.Request.Context(), f)
		respond(c, http.StatusOK, result, err)
	}
}

// skillsOf ranks the technologies of the vacancies listed in "ids=1,2,3".
func (a *api) skillsOf(c *gin.Context) {
	parts := strings.Split(c.Query("ids"), ",")
	if len(parts) > maxSkillIDs {
		fail(c, http.StatusBadRequest, "too many ids")
		return
	}
	ids := make([]int64, 0, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			fail(c, http.StatusBadRequest, "ids must be a comma separated list of numbers")
			return
		}
		ids = append(ids, id)
	}
	items, err := a.repo.SkillsOf(c.Request.Context(), ids)
	respond(c, http.StatusOK, gin.H{"items": items}, err)
}

func (a *api) rules(c *gin.Context) {
	rules, err := a.repo.Rules(c.Request.Context())
	respond(c, http.StatusOK, rules, err)
}

func (a *api) saveRules(c *gin.Context) {
	var rules Rules
	if err := c.ShouldBindJSON(&rules); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := rules.Validate(); err != nil {
		respond(c, http.StatusNoContent, nil, err)
		return
	}
	respond(c, http.StatusNoContent, nil, a.repo.SaveRules(c.Request.Context(), rules))
}

func (a *api) refresh(c *gin.Context) {
	respond(c, http.StatusNoContent, nil, a.repo.Refresh(c.Request.Context()))
}

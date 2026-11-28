package ginauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ReilEgor/Vaca/authkit"
)

const auditTimeout = 5 * time.Second

// StaffAction is a change made by a manager or an administrator.
type StaffAction struct {
	ActorID string            `json:"actor_id"`
	Action  string            `json:"action"`
	Meta    map[string]string `json:"meta,omitempty"`
}

// Recorder stores a staff action.
type Recorder func(ctx context.Context, action StaffAction) error

// Audit records every successful change a manager or an administrator makes (ТЗ 4.1.2.3). Register it before
// the routes; it reads the claims Authenticate leaves. Recording runs in the background and never fails the
// request. A nil recorder turns it off.
func Audit(record Recorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		claims := Claims(c)
		if record == nil || c.Request.Method == http.MethodGet || c.Writer.Status() >= http.StatusBadRequest ||
			claims.Role.Rank() < authkit.RoleManager.Rank() {
			return
		}
		action := StaffAction{ActorID: claims.Subject, Action: c.Request.Method + " " + c.FullPath()}
		if len(c.Params) > 0 {
			action.Meta = make(map[string]string, len(c.Params))
			for _, p := range c.Params {
				action.Meta[p.Key] = p.Value
			}
		}
		ctx := context.WithoutCancel(c.Request.Context())
		go func() {
			bounded, cancel := context.WithTimeout(ctx, auditTimeout)
			defer cancel()
			if err := record(bounded, action); err != nil {
				slog.Warn("cannot record a staff action", slog.String("action", action.Action), slog.Any("error", err))
			}
		}()
	}
}

// UserServiceRecorder sends the actions to the UserService. An empty address turns recording off.
func UserServiceRecorder(baseURL, internalToken string) Recorder {
	if baseURL == "" {
		return nil
	}
	return func(ctx context.Context, action StaffAction) (err error) {
		body, err := json.Marshal(action)
		if err != nil {
			return fmt.Errorf("marshal action: %w", err)
		}
		req, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			baseURL+"/internal/activity",
			bytes.NewReader(body),
		)
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Token", internalToken)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("send action: %w", err)
		}
		defer func() {
			if closeErr := res.Body.Close(); closeErr != nil && err == nil {
				err = fmt.Errorf("close answer: %w", closeErr)
			}
		}()
		if res.StatusCode != http.StatusNoContent {
			return fmt.Errorf("the user service answered %d", res.StatusCode)
		}
		return nil
	}
}

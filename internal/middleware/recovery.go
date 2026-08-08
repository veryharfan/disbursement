package middleware

import (
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/response"
)

func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			slog.ErrorContext(c.Request.Context(), "panic recovered",
				"panic", fmt.Sprint(recovered),
				"stack", string(debug.Stack()),
			)
			response.Fail(c, apperr.Internal(fmt.Errorf("panic: %v", recovered)))
		}()
		c.Next()
	}
}

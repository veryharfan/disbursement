package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/reqctx"
)

const RequestIDHeader = "X-Request-ID"

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := incomingRequestID(c)
		c.Header(RequestIDHeader, requestID)
		c.Request = c.Request.WithContext(reqctx.WithRequestID(c.Request.Context(), requestID))
		c.Next()
	}
}

func incomingRequestID(c *gin.Context) string {
	incoming := c.GetHeader(RequestIDHeader)
	if _, err := uuid.Parse(incoming); err != nil {
		return uuid.NewString()
	}
	return incoming
}

package middleware

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/financial-planning/internal/ratelimit"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

// RateLimit rejects a client IP that sends more than limit requests per
// window with 429 and Retry-After. c.ClientIP only reflects the real client
// if the engine's trusted proxies are configured (see main.go); otherwise any
// client could name its own IP in X-Forwarded-For.
func RateLimit(limit int, window time.Duration) gin.HandlerFunc {
	return limitBy(limit, window, func(c *gin.Context) string { return c.ClientIP() })
}

// UserRateLimit limits each authenticated user, wherever they connect from.
// It must run after AuthRequired, which puts the user in the context.
func UserRateLimit(limit int, window time.Duration) gin.HandlerFunc {
	return limitBy(limit, window, func(c *gin.Context) string {
		return strconv.Itoa(utils.ClaimId(c))
	})
}

func limitBy(limit int, window time.Duration, key func(*gin.Context) string) gin.HandlerFunc {
	w := ratelimit.New(limit, window)
	return func(c *gin.Context) {
		k := key(c)
		if c.IsAborted() {
			return // key could not be resolved and already answered
		}
		if ok, wait := w.Hit(k); !ok {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error":  "too many requests, try again later",
				"reason": "rate_limited",
			})
			return
		}
		c.Next()
	}
}

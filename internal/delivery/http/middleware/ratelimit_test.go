package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

func TestRateLimitRejectsPerIPWithRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if err := r.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	r.POST("/login", RateLimit(3, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })

	send := func(remoteAddr, forwardedFor string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = remoteAddr
		if forwardedFor != "" {
			req.Header.Set("X-Forwarded-For", forwardedFor)
		}
		r.ServeHTTP(w, req)
		return w
	}

	for i := 1; i <= 3; i++ {
		if w := send("10.0.0.1:5000", ""); w.Code != http.StatusOK {
			t.Fatalf("request %d: %d, limit is 3", i, w.Code)
		}
	}
	w := send("10.0.0.1:5001", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th request: %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Error("429 must carry Retry-After")
	}

	// With no trusted proxies a spoofed X-Forwarded-For does not buy a new
	// budget: the TCP peer is still the client.
	if w := send("10.0.0.1:5002", "203.0.113.9"); w.Code != http.StatusTooManyRequests {
		t.Errorf("spoofed X-Forwarded-For got %d, want 429", w.Code)
	}

	// Another client is unaffected.
	if w := send("10.0.0.2:5000", ""); w.Code != http.StatusOK {
		t.Errorf("other IP: %d, want 200", w.Code)
	}
}

func TestUserRateLimitCountsPerUserNotPerIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	asUser := func(c *gin.Context) {
		id, _ := strconv.Atoi(c.GetHeader("X-Test-User"))
		c.Set("claims", utils.MyCustomClaims{Id: id})
	}
	r.POST("/chat", asUser, UserRateLimit(2, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })

	send := func(user, remoteAddr string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/chat", nil)
		req.Header.Set("X-Test-User", user)
		req.RemoteAddr = remoteAddr
		r.ServeHTTP(w, req)
		return w.Code
	}

	// Same user from two IPs shares one budget.
	if send("1", "10.0.0.1:1") != 200 || send("1", "10.0.0.2:1") != 200 {
		t.Fatal("first two requests should pass")
	}
	if code := send("1", "10.0.0.3:1"); code != http.StatusTooManyRequests {
		t.Errorf("3rd request from user 1: %d, want 429", code)
	}
	// Another user on the same IP is unaffected.
	if code := send("2", "10.0.0.1:1"); code != http.StatusOK {
		t.Errorf("user 2: %d, want 200", code)
	}
}

package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMaxBodySize(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(MaxBodySize(16))
	r.POST("/x", func(c *gin.Context) {
		var v map[string]any
		if err := c.ShouldBindJSON(&v); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusOK)
	})

	send := func(body string, chunked bool) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		if chunked {
			req.ContentLength = -1 // unknown length, as with chunked encoding
		}
		r.ServeHTTP(w, req)
		return w.Code
	}

	if code := send(`{"a":1}`, false); code != http.StatusOK {
		t.Errorf("small body: %d, want 200", code)
	}
	if code := send(`{"a":"`+strings.Repeat("x", 64)+`"}`, false); code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared oversize body: %d, want 413", code)
	}
	// Without a usable Content-Length the cap still stops the read.
	if code := send(`{"a":"`+strings.Repeat("x", 64)+`"}`, true); code != http.StatusBadRequest {
		t.Errorf("undeclared oversize body: %d, want 400 (read cut off)", code)
	}
}

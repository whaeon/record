package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCORSMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origins := ParseCORSOrigins("https://h5.example.com")
	foundProd := false
	for _, o := range origins {
		if o == "https://ceyan.ccwu.cc" {
			foundProd = true
		}
	}
	if !foundProd {
		t.Fatalf("default origins missing production domain: %v", origins)
	}
	r := gin.New()
	r.Use(CORSMiddleware(origins))
	r.OPTIONS("/*path", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/api/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	req := httptest.NewRequest(http.MethodOptions, "/api/contact/messages", nil)
	req.Header.Set("Origin", "https://ceyan.ccwu.cc")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("preflight status=%d, want 204", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://ceyan.ccwu.cc" {
		t.Fatalf("allowed origin header=%q", got)
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Authorization") ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("unexpected preflight headers: %v", w.Header())
	}
	if w.Header().Get("Vary") != "Origin" {
		t.Fatalf("Vary header=%q", w.Header().Get("Vary"))
	}

	// Extra configured origin is allowed.
	req = httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	req.Header.Set("Origin", "https://h5.example.com")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "https://h5.example.com" {
		t.Fatalf("extra origin status=%d headers=%v", w.Code, w.Header())
	}

	// Unknown origins do not receive allow-origin headers.
	req = httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unknown origin should not be allowed: status=%d headers=%v", w.Code, w.Header())
	}

	// Native mini-program / non-browser requests without Origin work normally.
	req = httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("no-origin request status=%d headers=%v", w.Code, w.Header())
	}
}

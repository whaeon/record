package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// DefaultCORSOrigins covers the production web/H5 origin and local web/H5
// development origins. Additional origins can be configured through
// CORS_ALLOWED_ORIGINS (comma separated).
var DefaultCORSOrigins = []string{
	"https://ceyan.ccwu.cc",
	"http://ceyan.ccwu.cc",
	"http://localhost",
	"http://127.0.0.1",
	"http://localhost:5173",
	"http://127.0.0.1:5173",
	"http://localhost:10086",
	"http://127.0.0.1:10086",
}

func ParseCORSOrigins(raw string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	add := func(origin string) {
		origin = strings.TrimRight(strings.TrimSpace(origin), "/")
		if origin == "" || seen[origin] {
			return
		}
		seen[origin] = true
		out = append(out, origin)
	}
	for _, origin := range DefaultCORSOrigins {
		add(origin)
	}
	for _, origin := range strings.Split(raw, ",") {
		add(origin)
	}
	return out
}

// CORSMiddleware answers browser preflights and adds CORS headers for
// configured origins. Native mini-program requests have no Origin header and
// are unaffected; H5 builds served from another origin can call the API with
// Bearer/cookie credentials.
func CORSMiddleware(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[strings.TrimRight(strings.TrimSpace(origin), "/")] = true
	}
	return func(c *gin.Context) {
		origin := strings.TrimRight(strings.TrimSpace(c.GetHeader("Origin")), "/")
		if origin != "" {
			c.Writer.Header().Add("Vary", "Origin")
			if allowed[origin] {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Credentials", "true")
				c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
				c.Header("Access-Control-Max-Age", "600")
			}
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

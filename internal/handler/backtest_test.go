package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStarBacktestValidatesPathAndBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{}

	// Invalid path id fails before touching the service.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "bad"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/backtests/bad/star", strings.NewReader(`{"starred":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	h.StarBacktest(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d body=%s", w.Code, w.Body.String())
	}

	// A valid id with missing/invalid starred is rejected as invalid_params.
	for _, body := range []string{`{}`, `{`, `{"starred":null}`} {
		w = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Request = httptest.NewRequest(http.MethodPost, "/api/backtests/1/star", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		h.StarBacktest(c)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"invalid_params"`) {
			t.Fatalf("body %q status=%d body=%s, want 400 invalid_params", body, w.Code, w.Body.String())
		}
	}
}

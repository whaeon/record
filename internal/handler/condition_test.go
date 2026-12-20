package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/condition"
)

func TestIRSchemaHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/ir/schema", nil)

	h := &Handler{}
	h.IRSchema(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var got condition.ContractSchema
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Version != condition.SchemaVersion || len(got.Fields) == 0 || len(got.Boards) != 4 {
		t.Fatalf("unexpected schema payload: version=%d fields=%d boards=%d", got.Version, len(got.Fields), len(got.Boards))
	}
	seen := map[string]bool{}
	for _, f := range got.Fields {
		seen[f.ID] = true
	}
	for _, id := range []string{"pct_chg", "holding_days", "window_amplitude_pct", "prev_consecutive_count", "sealed", "board", "prev_day_status", "had_limit_up"} {
		if !seen[id] {
			t.Fatalf("schema missing field %q", id)
		}
	}
}

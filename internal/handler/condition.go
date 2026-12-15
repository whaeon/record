package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/condition"
)

// IRSchema returns the canonical condition metadata used by selection and
// backtest rule editors (GET /api/ir/schema).
func (h *Handler) IRSchema(c *gin.Context) {
	c.JSON(http.StatusOK, condition.Schema())
}

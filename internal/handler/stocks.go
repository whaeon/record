package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

func (h *Handler) registerStocks(api *gin.RouterGroup) {
	api.GET("/stocks/search", h.SearchStocks)
	api.GET("/stocks/:code/bars", h.StockBars)
	api.GET("/stocks/:code", h.GetStock)
}

// StockBars returns daily candles for one code between optional from/to dates.
func (h *Handler) StockBars(c *gin.Context) {
	code := c.Param("code")
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "code is required", "code": "invalid_params"})
		return
	}
	from := c.Query("from")
	to := c.Query("to")
	for _, v := range []string{from, to} {
		if v == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", v); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "from/to must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	if from != "" && to != "" && from > to {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be <= to", "code": "invalid_params"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "1000"))
	bars, err := h.svc.Datasource().StockBars(c.Request.Context(), code, from, to, limit)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": code, "from": from, "to": to, "bars": bars})
}

func (h *Handler) SearchStocks(c *gin.Context) {
	date := c.Query("date")
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "200"))
	result, err := h.svc.Datasource().SearchStocks(c.Request.Context(), date, c.Query("q"), limit)
	if err != nil {
		writeDatasourceError(c, err)
		return
	}
	if result.Date == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "no daily bars available", "code": "no_data"})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) GetStock(c *gin.Context) {
	code := c.Param("code")
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "code is required", "code": "invalid_params"})
		return
	}
	date := c.Query("date")
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "date must be YYYY-MM-DD", "code": "invalid_params"})
			return
		}
	}
	detail, err := h.svc.Datasource().GetStock(c.Request.Context(), code, date)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "no data for this code", "code": "no_data"})
			return
		}
		writeDatasourceError(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

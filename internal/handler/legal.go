package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/legal"
)

// ListLegalDocuments returns the public document index used by the user
// center and login agreement links.
func (h *Handler) ListLegalDocuments(c *gin.Context) {
	c.JSON(http.StatusOK, legal.List())
}

// GetLegalDocument returns one structured legal/disclosure document.
func (h *Handler) GetLegalDocument(c *gin.Context) {
	doc, ok := legal.Get(c.Param("key"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "legal document not found", "code": "not_found"})
		return
	}
	c.JSON(http.StatusOK, doc)
}

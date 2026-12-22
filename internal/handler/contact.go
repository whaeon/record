package handler

import (
	"errors"
	"github.com/whaeon/record/internal/auth"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) contactReady(c *gin.Context) (*service.ContactService, bool) {
	if h.contact == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contact service unavailable", "code": "internal"})
		return nil, false
	}
	return h.contact, true
}

type createContactRequest struct {
	Name     string `json:"name"`
	Contact  string `json:"contact"`
	Category string `json:"category"`
	Content  string `json:"content"`
}

// CreateContactMessage accepts feedback from logged-in users and guests. When
// a valid session is present, the authenticated user is attached automatically.
func (h *Handler) CreateContactMessage(c *gin.Context) {
	svc, ok := h.contactReady(c)
	if !ok {
		return
	}
	var req createContactRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	input := service.ContactInput{
		Name:     req.Name,
		Contact:  req.Contact,
		Category: req.Category,
		Content:  req.Content,
	}
	if h.authn != nil {
		if u, err := h.authn.CurrentUser(c); err == nil && u != nil {
			input.UserID = u.ID
			input.Username = u.Username
			if strings.TrimSpace(input.Name) == "" {
				input.Name = u.Name
			}
		}
	}
	msg, err := svc.Create(c.Request.Context(), input)
	if err != nil {
		if errors.Is(err, service.ErrInvalidContact) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
			return
		}
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, msg)
}

func (h *Handler) registerContact(api *gin.RouterGroup) {
	admin := api.Group("/admin", auth.AdminOnly())
	admin.GET("/contact/messages", h.ListContactMessages)
	admin.PUT("/contact/messages/:id", h.UpdateContactMessage)
	admin.DELETE("/contact/messages/:id", h.DeleteContactMessage)
}

func (h *Handler) ListContactMessages(c *gin.Context) {
	svc, ok := h.contactReady(c)
	if !ok {
		return
	}
	limit := 100
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be 1..500", "code": "invalid_params"})
			return
		}
		limit = parsed
	}
	list, err := svc.List(c.Request.Context(), service.ContactFilter{
		Status: c.Query("status"),
		Query:  c.Query("q"),
		Limit:  limit,
	})
	if err != nil {
		if errors.Is(err, service.ErrInvalidContact) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
			return
		}
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type updateContactRequest struct {
	Status    *string `json:"status"`
	AdminNote *string `json:"admin_note"`
}

func (h *Handler) UpdateContactMessage(c *gin.Context) {
	svc, ok := h.contactReady(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid contact message id", "code": "invalid_params"})
		return
	}
	var req updateContactRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	msg, err := svc.Update(c.Request.Context(), id, req.Status, req.AdminNote)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrContactNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		case errors.Is(err, service.ErrInvalidContact):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, msg)
}

func (h *Handler) DeleteContactMessage(c *gin.Context) {
	svc, ok := h.contactReady(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid contact message id", "code": "invalid_params"})
		return
	}
	if err := svc.Delete(c.Request.Context(), id); err != nil {
		switch {
		case errors.Is(err, service.ErrContactNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
		case errors.Is(err, service.ErrInvalidContact):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		default:
			writeError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

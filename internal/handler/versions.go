package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

func (h *Handler) registerVersions(api *gin.RouterGroup) {
	admin := api.Group("/admin/versions", auth.AdminOnly())
	admin.GET("", h.ListVersions)
	admin.POST("", h.CreateVersion)
	admin.PUT("/:id", h.UpdateVersion)
	admin.POST("/:id/publish", h.PublishVersion)
	admin.POST("/:id/archive", h.ArchiveVersion)
}

func (h *Handler) versionServiceReady(c *gin.Context) (*service.VersionService, bool) {
	if h.versions == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "version service unavailable", "code": "internal"})
		return nil, false
	}
	return h.versions, true
}

// CheckVersion is public so clients can check for compatible releases before
// login. Query: app=web|miniprogram&platform=web|wechat&current_version=X.Y.Z
func (h *Handler) CheckVersion(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	current := c.Query("current_version")
	if current == "" {
		current = c.Query("version")
	}
	res, err := versions.Check(c.Request.Context(), c.Query("app"), c.Query("platform"), current)
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *Handler) ListVersions(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	list, err := versions.List(c.Request.Context(), c.Query("app"), c.Query("platform"), c.Query("status"))
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

type createVersionRequest struct {
	App                 string `json:"app"`
	Platform            string `json:"platform"`
	Version             string `json:"version"`
	Build               int    `json:"build"`
	MinSupportedVersion string `json:"min_supported_version"`
	APICompatVersion    int    `json:"api_compat_version"`
	ForceUpdate         bool   `json:"force_update"`
	ReleaseNotes        string `json:"release_notes"`
}

func (h *Handler) CreateVersion(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	var req createVersionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	actorID, _ := auth.UserIDFromContext(c.Request.Context())
	v, err := versions.CreateDraft(c.Request.Context(), actorID, service.CreateVersionInput{
		App:                 req.App,
		Platform:            req.Platform,
		Version:             req.Version,
		Build:               req.Build,
		MinSupportedVersion: req.MinSupportedVersion,
		APICompatVersion:    req.APICompatVersion,
		ForceUpdate:         req.ForceUpdate,
		ReleaseNotes:        req.ReleaseNotes,
	})
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, v)
}

type updateVersionRequest struct {
	Build               *int    `json:"build"`
	MinSupportedVersion *string `json:"min_supported_version"`
	APICompatVersion    *int    `json:"api_compat_version"`
	ForceUpdate         *bool   `json:"force_update"`
	ReleaseNotes        *string `json:"release_notes"`
}

func (h *Handler) UpdateVersion(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req updateVersionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
		return
	}
	v, err := versions.Update(c.Request.Context(), id, service.UpdateVersionInput{
		Build:               req.Build,
		MinSupportedVersion: req.MinSupportedVersion,
		APICompatVersion:    req.APICompatVersion,
		ForceUpdate:         req.ForceUpdate,
		ReleaseNotes:        req.ReleaseNotes,
	})
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func (h *Handler) PublishVersion(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	v, err := versions.Publish(c.Request.Context(), id)
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func (h *Handler) ArchiveVersion(c *gin.Context) {
	versions, ok := h.versionServiceReady(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	v, err := versions.Archive(c.Request.Context(), id)
	if err != nil {
		writeVersionError(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func writeVersionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidVersion):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_params"})
	case errors.Is(err, service.ErrVersionExists):
		c.JSON(http.StatusConflict, gin.H{"error": "version already exists", "code": "version_conflict"})
	case errors.Is(err, service.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "version not found", "code": "not_found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
	}
}

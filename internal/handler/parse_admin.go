package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/condition"
	"github.com/whaeon/record/internal/service"
)

// registerParseAdmin exposes the parser admin API through the main app's
// authenticated /api group. Parser itself has no user auth; this proxy is the
// only exposure path. Field contract checks always use the main app's current
// condition schema rather than trusting a client-supplied contract.
func (h *Handler) registerParseAdmin(api *gin.RouterGroup) {
	group := api.Group("/admin/parse", auth.AdminOnly())
	group.GET("/corpus", h.ParseAdminCorpus)

	group.GET("/grammars", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodGet, "/grammars", false)
	})
	group.POST("/grammars", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/grammars", false)
	})
	group.GET("/grammars/:id", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodGet, "/grammars/"+url.PathEscape(c.Param("id")), false)
	})
	group.PUT("/grammars/:id", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPut, "/grammars/"+url.PathEscape(c.Param("id")), false)
	})
	group.DELETE("/grammars/:id", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodDelete, "/grammars/"+url.PathEscape(c.Param("id")), false)
	})
	group.POST("/grammars/:id/validate", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/grammars/"+url.PathEscape(c.Param("id"))+"/validate", true)
	})
	group.POST("/grammars/:id/test", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/grammars/"+url.PathEscape(c.Param("id"))+"/test", false)
	})
	group.POST("/grammars/:id/publish", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/grammars/"+url.PathEscape(c.Param("id"))+"/publish", true)
	})
	group.POST("/grammars/:id/activate", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/grammars/"+url.PathEscape(c.Param("id"))+"/activate", true)
	})

	group.GET("/unknowns", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodGet, "/unknowns", false)
	})
	group.POST("/unknowns/recheck", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/unknowns/recheck", false)
	})
	group.GET("/unknowns/:normalized/samples", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodGet, "/unknowns/"+url.PathEscape(c.Param("normalized"))+"/samples", false)
	})
	group.POST("/unknowns/:normalized/status", func(c *gin.Context) {
		h.proxyParserAdmin(c, http.MethodPost, "/unknowns/"+url.PathEscape(c.Param("normalized"))+"/status", false)
	})
}

func (h *Handler) proxyParserAdmin(c *gin.Context, method, path string, withContract bool) {
	var body []byte
	if method == http.MethodPost || method == http.MethodPut {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body", "code": "invalid_params"})
			return
		}
		body = raw
		if withContract {
			payload := map[string]any{}
			if len(bytes.TrimSpace(raw)) > 0 {
				if err := json.Unmarshal(raw, &payload); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body", "code": "invalid_params"})
					return
				}
			}
			payload["field_contract"] = condition.Schema()
			encoded, err := json.Marshal(payload)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
				return
			}
			body = encoded
		}
	}
	resp, err := h.svc.ParserAdmin(
		c.Request.Context(), method, path, c.Request.URL.RawQuery, body,
	)
	if err != nil {
		if errors.Is(err, service.ErrParserUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "parser service unavailable",
				"code":  "parser_unavailable",
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "code": "internal"})
		return
	}
	contentType := resp.ContentType
	if contentType == "" {
		contentType = "application/json"
	}
	c.Data(resp.StatusCode, contentType, resp.Body)
}

type parseCorpusStrategy struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Detail    string `json:"detail"`
	IsActive  bool   `json:"is_active"`
	UpdatedAt string `json:"updated_at"`
}

type parseCorpusRevision struct {
	StrategyID   int64  `json:"strategy_id"`
	StrategyName string `json:"strategy_name"`
	RevisionID   int64  `json:"revision_id"`
	Detail       string `json:"detail"`
	Note         string `json:"note"`
	ChangedAt    string `json:"changed_at"`
}

type parseCorpusResponse struct {
	Strategies []parseCorpusStrategy `json:"strategies"`
	Revisions  []parseCorpusRevision `json:"revisions"`
}

// ParseAdminCorpus aggregates strategy prose samples for the maintenance UI's
// batch regression. It only reads strategies/revisions from the current user
// schema; unknown samples stay in the parser admin API.
func (h *Handler) ParseAdminCorpus(c *gin.Context) {
	list, err := h.svc.ListStrategies(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	out := parseCorpusResponse{
		Strategies: make([]parseCorpusStrategy, 0, len(list)),
		Revisions:  []parseCorpusRevision{},
	}
	for _, st := range list {
		if st.CurrentDetail != "" {
			out.Strategies = append(out.Strategies, parseCorpusStrategy{
				ID:        st.ID,
				Name:      st.Name,
				Detail:    st.CurrentDetail,
				IsActive:  st.IsActive,
				UpdatedAt: st.UpdatedAt,
			})
		}
		revisions, rerr := h.svc.ListRevisions(c.Request.Context(), st.ID)
		if rerr != nil {
			writeError(c, rerr)
			return
		}
		for _, rev := range revisions {
			if rev.Detail == "" {
				continue
			}
			out.Revisions = append(out.Revisions, parseCorpusRevision{
				StrategyID:   st.ID,
				StrategyName: st.Name,
				RevisionID:   rev.ID,
				Detail:       rev.Detail,
				Note:         rev.Note,
				ChangedAt:    rev.ChangedAt,
			})
		}
	}
	c.JSON(http.StatusOK, out)
}

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPublicLegalDocuments(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &Handler{}
	r.GET("/api/legal/docs", h.ListLegalDocuments)
	r.GET("/api/legal/docs/:key", h.GetLegalDocument)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/legal/docs", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list legal status=%d body=%s", w.Code, w.Body.String())
	}
	var list []struct {
		Key   string `json:"key"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode legal list: %v", err)
	}
	wanted := map[string]bool{
		"about": false, "user_agreement": false, "privacy": false,
		"securities_disclosure": false, "calculation_methods": false,
	}
	for _, item := range list {
		if _, ok := wanted[item.Key]; ok {
			wanted[item.Key] = true
		}
		if item.Title == "" {
			t.Fatalf("legal list item missing title: %+v", item)
		}
	}
	for key, found := range wanted {
		if !found {
			t.Fatalf("legal list missing %q", key)
		}
	}

	for _, key := range []string{"about", "user_agreement", "privacy", "securities_disclosure", "calculation_methods"} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/legal/docs/"+key, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("get legal %s status=%d body=%s", key, w.Code, w.Body.String())
		}
		var doc struct {
			Key      string `json:"key"`
			Title    string `json:"title"`
			Version  string `json:"version"`
			Sections []struct {
				Heading string `json:"heading"`
			} `json:"sections"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode legal %s: %v", key, err)
		}
		if doc.Key != key || doc.Title == "" || doc.Version == "" || len(doc.Sections) == 0 {
			t.Fatalf("legal %s invalid payload: %+v", key, doc)
		}
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/legal/docs/missing", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing legal status=%d, want 404", w.Code)
	}
}

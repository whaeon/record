package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/service"
)

type capturedParserRequest struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

func newParserAdminTestRouter(parserURL string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	svc := service.New(nil, nil, nil, nil, nil, nil, nil, service.NewParserClient(parserURL))
	h := New(svc)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := auth.ContextWithUser(c.Request.Context(), &auth.User{
			ID: 1, Username: "admin", Name: "admin", Role: auth.RoleAdmin, Status: auth.StatusActive,
		})
		ctx = auth.ContextWithUserID(ctx, 1)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	h.Register(r)
	return r
}

func TestParseAdminProxyInjectsContractAndPassesThrough(t *testing.T) {
	var mu sync.Mutex
	var captured []capturedParserRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &body)
			}
		}
		mu.Lock()
		captured = append(captured, capturedParserRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body,
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/admin/grammars/2":
			_, _ = w.Write([]byte(`{"deleted":true,"id":2,"version":2}`))
		case r.URL.Path == "/admin/grammars/99":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))
		case r.URL.Path == "/admin/unknowns":
			_, _ = w.Write([]byte(`{"items":[],"total":0}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	router := newParserAdminTestRouter(srv.URL)

	// validate forwards the client payload plus the main app's field contract.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/parse/grammars/2/validate", strings.NewReader(`{"keep":"yes"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("validate status = %d body=%s", w.Code, w.Body.String())
	}
	if len(captured) != 1 || captured[0].Path != "/admin/grammars/2/validate" || captured[0].Method != http.MethodPost {
		t.Fatalf("captured = %+v", captured)
	}
	if captured[0].Body["keep"] != "yes" {
		t.Fatalf("payload not preserved: %+v", captured[0].Body)
	}
	contract, ok := captured[0].Body["field_contract"].(map[string]any)
	if !ok {
		t.Fatalf("field_contract missing: %+v", captured[0].Body)
	}
	fields, ok := contract["fields"].([]any)
	if !ok || len(fields) == 0 {
		t.Fatalf("field_contract.fields = %+v", contract["fields"])
	}

	// publish/activate with an empty body still send the current contract.
	for _, path := range []string{"/api/admin/parse/grammars/2/publish", "/api/admin/parse/grammars/2/activate"} {
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, path, nil)
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, w.Code, w.Body.String())
		}
	}
	last := captured[len(captured)-1]
	if last.Path != "/admin/grammars/2/activate" {
		t.Fatalf("last path = %s", last.Path)
	}
	if contract, ok := last.Body["field_contract"].(map[string]any); !ok || contract["version"] == nil {
		t.Fatalf("activate contract = %+v", last.Body)
	}

	// Query and encoded path parameters are forwarded.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/parse/unknowns?status=open&limit=10", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatalf("unknowns status=%d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	last = captured[len(captured)-1]
	mu.Unlock()
	if last.Path != "/admin/unknowns" || last.Query != "status=open&limit=10" {
		t.Fatalf("unknowns captured = %+v", last)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/parse/unknowns/%E9%A6%96%E6%9D%BF/samples?limit=5", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("samples status = %d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	last = captured[len(captured)-1]
	mu.Unlock()
	if last.Path != "/admin/unknowns/首板/samples" || last.Query != "limit=5" {
		t.Fatalf("samples captured = %+v", last)
	}

	// DELETE draft proxy forwards method/path and passes through the result.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/admin/parse/grammars/2", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("delete grammar status = %d body=%s", w.Code, w.Body.String())
	}
	mu.Lock()
	last = captured[len(captured)-1]
	mu.Unlock()
	if last.Method != http.MethodDelete || last.Path != "/admin/grammars/2" {
		t.Fatalf("delete captured = %+v", last)
	}

	// Upstream 4xx status and body are passed through unchanged.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/parse/grammars/99", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("get grammar status = %d", w.Code)
	}
	if strings.TrimSpace(w.Body.String()) != `{"error":"not found","code":"not_found"}` {
		t.Fatalf("get grammar body = %s", w.Body.String())
	}

	// Invalid JSON on contract-injecting routes is rejected locally.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/admin/parse/grammars/2/validate", strings.NewReader("{"))
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"invalid_params"`) {
		t.Fatalf("invalid json status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestParseAdminProxyParserUnavailableAndRetiredUserRoutes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := srv.URL
	srv.Close()
	router := newParserAdminTestRouter(closedURL)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/parse/grammars", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"code":"parser_unavailable"`) {
		t.Fatalf("unavailable status=%d body=%s", w.Code, w.Body.String())
	}

	// Retired user-facing lexicon/unknown endpoints must no longer exist.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/parse/lexicon"},
		{http.MethodPost, "/api/parse/lexicon"},
		{http.MethodPut, "/api/parse/lexicon/1/enabled"},
		{http.MethodDelete, "/api/parse/lexicon/1"},
		{http.MethodGet, "/api/parse/unknowns"},
		{http.MethodPost, "/api/parse/unknowns/status"},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, nil)
		router.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404", tc.method, tc.path, w.Code)
		}
	}

	// Parse preview when the parser is unavailable returns 503 parser_unavailable.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/strategies/parse", strings.NewReader(`{"detail":"非ST"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"code":"parser_unavailable"`) {
		t.Fatalf("preview unavailable status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestParseStrategyPreviewUsesRecordFalse(t *testing.T) {
	var gotRecord bool
	var gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text   string `json:"text"`
			Record bool   `json:"record"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotText = body.Text
		gotRecord = body.Record
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"grammar_version": 1,
			"ir": {"version": 1, "logic": "and", "conditions": []},
			"explanation": [],
			"clauses": [{"raw":"首板","normalized":"首板","status":"unrecognized","rule_id":null,"matched_text":"","conditions":[],"reason":"no_template"}],
			"warnings": ["未识别：首板"]
		}`))
	}))
	defer srv.Close()
	router := newParserAdminTestRouter(srv.URL)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/strategies/parse", strings.NewReader(`{"detail":"首板","date":"2026-12-15"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", w.Code, w.Body.String())
	}
	if gotText != "首板" || gotRecord {
		t.Fatalf("parser request text=%q record=%v, want record=false", gotText, gotRecord)
	}
	var out struct {
		Parser         string   `json:"parser"`
		GrammarVersion int      `json:"grammar_version"`
		Warnings       []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Parser != "parser" || out.GrammarVersion != 1 || len(out.Warnings) != 1 {
		t.Fatalf("response = %+v", out)
	}
}

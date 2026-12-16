package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestParserClientParseSendsTextAndRecordAndDecodes(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody struct {
		Text   string `json:"text"`
		Record bool   `json:"record"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"grammar_version": 3,
			"ir": {
				"version": 1,
				"logic": "and",
				"conditions": [
					{"field": "window_amplitude_pct", "op": "gt", "window": 10, "value": 15},
					{"field": "is_st", "op": "eq", "value": false}
				]
			},
			"explanation": ["近10日区间振幅(%) > 15", "非ST"],
			"clauses": [
				{
					"raw": "非ST",
					"normalized": "非ST",
					"status": "recognized",
					"rule_id": "exclude_st",
					"matched_text": "非ST",
					"conditions": [{"field": "is_st", "op": "eq", "value": false}],
					"reason": ""
				},
				{
					"raw": "首板",
					"normalized": "首板",
					"status": "unrecognized",
					"rule_id": null,
					"matched_text": "",
					"conditions": [],
					"reason": "no_template"
				}
			],
			"warnings": ["未识别：首板"]
		}`))
	}))
	defer srv.Close()

	client := NewParserClient(srv.URL + "/")
	res, err := client.Parse(context.Background(), "非ST,首板", true)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/parse" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotBody.Text != "非ST,首板" || !gotBody.Record {
		t.Fatalf("request body = %+v", gotBody)
	}
	if res.GrammarVersion != 3 {
		t.Fatalf("grammar_version = %d", res.GrammarVersion)
	}
	if len(res.IR.Conditions) != 2 || res.IR.Conditions[0].Window != 10 {
		t.Fatalf("ir = %+v", res.IR)
	}
	if len(res.Clauses) != 2 || res.Clauses[0].RuleID == nil || *res.Clauses[0].RuleID != "exclude_st" {
		t.Fatalf("clauses = %+v", res.Clauses)
	}
	if res.Clauses[1].Status != "unrecognized" || res.Clauses[1].RuleID != nil {
		t.Fatalf("unrecognized clause = %+v", res.Clauses[1])
	}
	if len(res.Warnings) != 1 || res.Warnings[0] != "未识别：首板" {
		t.Fatalf("warnings = %v", res.Warnings)
	}
}

func TestParserClientParseErrorMapping(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"no active grammar version","code":"no_active_grammar"}`))
		}))
		defer srv.Close()
		_, err := NewParserClient(srv.URL).Parse(context.Background(), "非ST", false)
		if !errors.Is(err, ErrParserUnavailable) {
			t.Fatalf("err = %v, want ErrParserUnavailable", err)
		}
	})
	t.Run("invalid-json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		defer srv.Close()
		_, err := NewParserClient(srv.URL).Parse(context.Background(), "非ST", false)
		if !errors.Is(err, ErrParserUnavailable) {
			t.Fatalf("err = %v, want ErrParserUnavailable", err)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()
		_, err := NewParserClient(url).Parse(context.Background(), "非ST", false)
		if !errors.Is(err, ErrParserUnavailable) {
			t.Fatalf("err = %v, want ErrParserUnavailable", err)
		}
	})
}

func TestParseWithClientValidatesIRAgainstConditionCore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"grammar_version": 1,
			"ir": {"version": 1, "logic": "and", "conditions": [
				{"field": "no_such_field", "op": "gt", "value": 1}
			]},
			"explanation": [],
			"clauses": [],
			"warnings": []
		}`))
	}))
	defer srv.Close()

	_, err := parseWithClient(context.Background(), NewParserClient(srv.URL), "测试", false)
	if !errors.Is(err, ErrParserUnavailable) {
		t.Fatalf("err = %v, want ErrParserUnavailable", err)
	}
}

func TestParserClientNormalizesEmptyResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"grammar_version": 1,
			"ir": {"version": 1, "logic": "and", "conditions": []},
			"explanation": [],
			"clauses": [],
			"warnings": []
		}`))
	}))
	defer srv.Close()

	res, err := parseWithClient(context.Background(), NewParserClient(srv.URL), "有资金流入", false)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if res.IR.Conditions == nil {
		t.Fatal("conditions should be a non-nil slice")
	}
	if len(res.IR.Conditions) != 0 {
		t.Fatalf("conditions = %v", res.IR.Conditions)
	}
	var _ model.StrategyIR = res.IR
}

func TestParserClientAdminForwardsStatusQueryAndBody(t *testing.T) {
	var gotMethod, gotPath, gotQuery string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grammar","code":"invalid_grammar"}`))
	}))
	defer srv.Close()

	client := NewParserClient(srv.URL)
	resp, err := client.Admin(
		context.Background(), http.MethodPost, "/grammars/2/validate", "force=1",
		[]byte(`{"field_contract":{"version":1,"fields":[]}}`),
	)
	if err != nil {
		t.Fatalf("admin: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/admin/grammars/2/validate" || gotQuery != "force=1" {
		t.Fatalf("request = %s %s?%s", gotMethod, gotPath, gotQuery)
	}
	if _, ok := gotBody["field_contract"]; !ok {
		t.Fatalf("body = %v", gotBody)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if string(resp.Body) != `{"error":"invalid_grammar","code":"invalid_grammar"}` {
		t.Fatalf("body = %s", resp.Body)
	}
	if resp.ContentType != "application/json" {
		t.Fatalf("content-type = %q", resp.ContentType)
	}

	// POST without a body is sent as {} so parser JSON handlers accept it.
	gotBody = nil
	_, _ = client.Admin(context.Background(), http.MethodPost, "/unknowns/recheck", "", nil)
	if gotBody == nil {
		t.Fatal("empty POST body was not sent as JSON object")
	}

	closedURL := srv.URL
	srv.Close()
	if _, err := NewParserClient(closedURL).Admin(context.Background(), http.MethodGet, "/grammars", "", nil); !errors.Is(err, ErrParserUnavailable) {
		t.Fatalf("err = %v, want ErrParserUnavailable", err)
	}
}

func TestPreviewErrorResult(t *testing.T) {
	got := previewErrorResult("2026-12-16", ErrNoSelectionData)
	if got.Status != "no_data" || got.Message == "" || len(got.Picks) != 0 {
		t.Fatalf("no_data preview = %+v", got)
	}
	got = previewErrorResult("2026-12-16", ErrDatasourceUnavailable)
	if got.Status != "unavailable" || got.Message == "" {
		t.Fatalf("unavailable preview = %+v", got)
	}
}

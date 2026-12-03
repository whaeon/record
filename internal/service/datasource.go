package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var ErrDatasourceUnavailable = errors.New("data source service unavailable")

// DatasourceService is a thin proxy + read facade over the standalone
// datasource service. It never selects a source: it forwards dataset/params to
// the service and mirrors run records from the datasource schema.
type DatasourceService struct {
	baseURL string
	client  *http.Client
	runs    *repository.DatasourceRepository
}

func NewDatasourceService(baseURL string, runs *repository.DatasourceRepository) *DatasourceService {
	return &DatasourceService{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 120 * time.Second},
		runs:    runs,
	}
}

func (s *DatasourceService) Enabled() bool { return s.baseURL != "" }

func (s *DatasourceService) get(ctx context.Context, path string) (json.RawMessage, error) {
	if !s.Enabled() {
		return nil, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	return s.do(req)
}

func (s *DatasourceService) post(ctx context.Context, path string, body []byte) (json.RawMessage, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrDatasourceUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return json.RawMessage(raw), resp.StatusCode, nil
}

func (s *DatasourceService) do(req *http.Request) (json.RawMessage, error) {
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDatasourceUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrDatasourceUnavailable, resp.StatusCode)
	}
	return json.RawMessage(raw), nil
}

// Capabilities proxies GET /capabilities (sources + matrix).
func (s *DatasourceService) Capabilities(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/capabilities")
}

// Routing proxies GET /routing (source order + breaker state).
func (s *DatasourceService) Routing(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/routing")
}

// Datasets proxies GET /datasets (available datasets + params).
func (s *DatasourceService) Datasets(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/datasets")
}

// TestConnection triggers a fetch for one dataset and reports timing, status,
// attempt chain and a small sample of rows plus the raw response for expansion.
// A non-200 datasource response is returned as a structured failure, not an
// error, so the UI can show it inline.
func (s *DatasourceService) TestConnection(ctx context.Context, dataset string, params map[string]any) (map[string]any, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	raw, status, err := s.post(ctx, "/datasets/"+dataset+"/fetch", body)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return map[string]any{
			"dataset":    dataset,
			"ok":         false,
			"status":     status,
			"elapsed_ms": elapsed,
			"error":      err.Error(),
		}, nil
	}

	payload := map[string]any{}
	_ = json.Unmarshal(raw, &payload)
	ok := status == http.StatusOK
	result := map[string]any{
		"dataset":    dataset,
		"ok":         ok,
		"status":     status,
		"elapsed_ms": elapsed,
	}
	if ok {
		result["count"] = payload["rows_written"]
		result["schema_version"] = payload["schema_version"]
		result["attempts"] = payload["meta"]
		result["sample"] = s.sampleRows(ctx, dataset, params)
	} else {
		result["error"] = payload["error"]
		result["error_code"] = payload["code"]
	}
	result["raw"] = json.RawMessage(raw)
	return result, nil
}

// sampleRows reads a few freshly-written rows back through the read endpoint so
// the UI can show real values. It reuses only read-compatible params and never
// affects the run result if it fails.
func (s *DatasourceService) sampleRows(ctx context.Context, dataset string, params map[string]any) []any {
	q := url.Values{}
	for _, key := range []string{"date", "start", "end", "code", "codes", "board", "status"} {
		if v, ok := params[key]; ok {
			if str, ok := v.(string); ok && str != "" {
				q.Set(key, str)
			}
		}
	}
	q.Set("limit", "3")
	raw, err := s.get(ctx, "/datasets/"+dataset+"?"+q.Encode())
	if err != nil {
		return nil
	}
	payload := struct {
		Rows []any `json:"rows"`
	}{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	if len(payload.Rows) > 3 {
		payload.Rows = payload.Rows[:3]
	}
	return payload.Rows
}

// ListRuns mirrors recent fetch runs from the datasource schema.
func (s *DatasourceService) ListRuns(ctx context.Context, dataset string, limit int) ([]model.FetchRun, error) {
	return s.runs.ListRuns(ctx, dataset, limit)
}

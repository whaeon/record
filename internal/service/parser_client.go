package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/whaeon/record/internal/model"
)

// DefaultParserURL is the compose-internal parser service address. It can be
// overridden with PARSER_URL (for local development, e.g. http://127.0.0.1:8091).
const DefaultParserURL = "http://parser:8091"

// ErrParserUnavailable marks failures to reach the standalone parser service
// (or an invalid parser response). Existing strategies/IRs keep working when
// this happens; only prose parsing operations fail.
var ErrParserUnavailable = errors.New("parser service unavailable")

// ParserClause is one recognized/unrecognized fragment returned by /parse.
type ParserClause struct {
	Raw         string                    `json:"raw"`
	Normalized  string                    `json:"normalized"`
	Status      string                    `json:"status"`
	RuleID      *string                   `json:"rule_id"`
	MatchedText string                    `json:"matched_text"`
	Conditions  []model.StrategyCondition `json:"conditions"`
	Reason      string                    `json:"reason"`
}

// ParserResult is the POST /parse response from the parser service.
type ParserResult struct {
	GrammarVersion int              `json:"grammar_version"`
	IR             model.StrategyIR `json:"ir"`
	Explanation    []string         `json:"explanation"`
	Clauses        []ParserClause   `json:"clauses"`
	Warnings       []string         `json:"warnings"`
}

// ParserAdminResponse carries an upstream parser admin response through the
// main application proxy without flattening its status or error body.
type ParserAdminResponse struct {
	StatusCode  int
	ContentType string
	Body        []byte
}

// ParserClient is a thin HTTP client for the standalone parser service.
// Parsing is prose -> IR only; the main application still validates the IR
// against the shared condition core before using or storing it.
type ParserClient struct {
	baseURL     string
	parseClient *http.Client
	adminClient *http.Client
}

func NewParserClient(baseURL string) *ParserClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultParserURL
	}
	return &ParserClient{
		baseURL:     baseURL,
		parseClient: &http.Client{Timeout: 15 * time.Second},
		// Admin tests/rechecks can replay many strategy texts; allow more
		// headroom than a single interactive parse.
		adminClient: &http.Client{Timeout: 90 * time.Second},
	}
}

func (c *ParserClient) BaseURL() string {
	if c == nil {
		return ""
	}
	return c.baseURL
}

// Parse calls POST /parse. The parser records unknown fragments only when
// record=true; previews/replays/tests must pass false.
func (c *ParserClient) Parse(ctx context.Context, text string, record bool) (ParserResult, error) {
	if c == nil || c.baseURL == "" {
		return ParserResult{}, ErrParserUnavailable
	}
	body, err := json.Marshal(struct {
		Text   string `json:"text"`
		Record bool   `json:"record"`
	}{Text: text, Record: record})
	if err != nil {
		return ParserResult{}, fmt.Errorf("%w: %v", ErrParserUnavailable, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/parse", bytes.NewReader(body))
	if err != nil {
		return ParserResult{}, fmt.Errorf("%w: %v", ErrParserUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.parseClient.Do(req)
	if err != nil {
		return ParserResult{}, fmt.Errorf("%w: %v", ErrParserUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ParserResult{}, fmt.Errorf("%w: read response: %v", ErrParserUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		var payload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &payload)
		msg := strings.TrimSpace(payload.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 240 {
				msg = msg[:240]
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("status %d", resp.StatusCode)
		}
		return ParserResult{}, fmt.Errorf("%w: %s", ErrParserUnavailable, msg)
	}
	var out ParserResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return ParserResult{}, fmt.Errorf("%w: invalid response: %v", ErrParserUnavailable, err)
	}
	if out.IR.Conditions == nil {
		out.IR.Conditions = []model.StrategyCondition{}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out, nil
}

// Admin forwards one parser admin request. Non-2xx parser responses are
// returned as-is (status/body) so the proxy can pass them through; only
// transport/read failures produce ErrParserUnavailable.
func (c *ParserClient) Admin(
	ctx context.Context, method, path, rawQuery string, body []byte,
) (ParserAdminResponse, error) {
	if c == nil || c.baseURL == "" {
		return ParserAdminResponse{}, ErrParserUnavailable
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	target := c.baseURL + "/admin" + path
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	if len(body) == 0 && (method == http.MethodPost || method == http.MethodPut) {
		body = []byte("{}")
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return ParserAdminResponse{}, fmt.Errorf("%w: %v", ErrParserUnavailable, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.adminClient.Do(req)
	if err != nil {
		return ParserAdminResponse{}, fmt.Errorf("%w: %v", ErrParserUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return ParserAdminResponse{}, fmt.Errorf("%w: read response: %v", ErrParserUnavailable, err)
	}
	return ParserAdminResponse{
		StatusCode:  resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        raw,
	}, nil
}

// parseWithClient calls the parser and validates the returned IR with the
// shared condition core. Any contract violation is treated as parser failure
// so callers never save an invalid IR.
func parseWithClient(
	ctx context.Context, client *ParserClient, detail string, record bool,
) (ParserResult, error) {
	if client == nil {
		return ParserResult{}, ErrParserUnavailable
	}
	res, err := client.Parse(ctx, detail, record)
	if err != nil {
		return ParserResult{}, err
	}
	if res.IR.Conditions == nil {
		res.IR.Conditions = []model.StrategyCondition{}
	}
	if err := model.ValidateIR(res.IR); err != nil {
		return ParserResult{}, fmt.Errorf("%w: parser returned invalid ir: %v", ErrParserUnavailable, err)
	}
	if res.Explanation == nil {
		res.Explanation = model.ExplainIR(res.IR)
	}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	return res, nil
}

// ParsedStrategy is the outcome of parsing prose and previewing its matches.
type ParsedStrategy struct {
	Detail         string                `json:"detail"`
	Date           string                `json:"date"`
	Parser         string                `json:"parser"`
	GrammarVersion int                   `json:"grammar_version"`
	IR             model.StrategyIR      `json:"ir"`
	Explanation    []string              `json:"explanation"`
	Warnings       []string              `json:"warnings"`
	Preview        model.SelectionResult `json:"preview"`
}

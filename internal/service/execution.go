package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/whaeon/record/internal/model"
)

var (
	ErrInvalidExecution = errors.New("invalid execution intent")
	ErrExecutionFinal   = errors.New("execution intent is already finished")
)

var executionCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// ExecutionEvent is pushed to connected agents. It is also the on-wire shape
// for the initial snapshot and each single-intent update.
type ExecutionEvent struct {
	Type        string                  `json:"type"`
	Intent      *model.ExecutionIntent  `json:"intent,omitempty"`
	Intents     []model.ExecutionIntent `json:"intents,omitempty"`
	AgentOnline int                     `json:"agent_online,omitempty"`
}

// ExecutionClient is one connected local agent. Sends are buffered and
// non-blocking: a stalled client cannot block HTTP writes to other clients.
type ExecutionClient struct {
	send chan []byte
	done chan struct{}
	once sync.Once
}

func (c *ExecutionClient) Send(ev ExecutionEvent) bool {
	payload, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	select {
	case c.send <- payload:
		return true
	case <-c.done:
		return false
	default:
		return false
	}
}

func (c *ExecutionClient) Messages() <-chan []byte { return c.send }

func (c *ExecutionClient) Done() <-chan struct{} { return c.done }

func (c *ExecutionClient) Close() {
	c.once.Do(func() { close(c.done) })
}

// ExecutionHub tracks live WebSocket agents per user. State lives in memory;
// durable intent state and reconnect snapshots come from PostgreSQL.
type ExecutionHub struct {
	mu    sync.RWMutex
	conns map[int64]map[*ExecutionClient]struct{}
}

func NewExecutionHub() *ExecutionHub {
	return &ExecutionHub{conns: make(map[int64]map[*ExecutionClient]struct{})}
}

func (h *ExecutionHub) Subscribe(userID int64) *ExecutionClient {
	c := &ExecutionClient{
		send: make(chan []byte, 64),
		done: make(chan struct{}),
	}
	h.mu.Lock()
	if h.conns[userID] == nil {
		h.conns[userID] = make(map[*ExecutionClient]struct{})
	}
	h.conns[userID][c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *ExecutionHub) Unsubscribe(userID int64, c *ExecutionClient) {
	if c == nil {
		return
	}
	h.mu.Lock()
	if set := h.conns[userID]; set != nil {
		delete(set, c)
		if len(set) == 0 {
			delete(h.conns, userID)
		}
	}
	h.mu.Unlock()
	c.Close()
}

func (h *ExecutionHub) Online(userID int64) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[userID])
}

func (h *ExecutionHub) Publish(userID int64, ev ExecutionEvent) int {
	h.mu.RLock()
	clients := make([]*ExecutionClient, 0, len(h.conns[userID]))
	for c := range h.conns[userID] {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	delivered := 0
	for _, c := range clients {
		if c.Send(ev) {
			delivered++
		}
	}
	return delivered
}

type ExecutionInput struct {
	Code         string
	Name         string
	Side         string
	Action       string
	Source       string
	Shares       int64
	PriceMode    string
	LimitPrice   *float64
	StrategyID   int64
	StrategyName string
	Reason       string
	Note         string
	ConfigID     int64
	SignalKey    string
	ExpiresAt    string
	CreatedBy    string
}

// ExecutionService persists the manual execution queue and broadcasts every
// change to the user's connected agents.
type ExecutionService struct {
	db   *sql.DB
	hub  *ExecutionHub
	live *LiveEngine
}

func NewExecutionService(database *sql.DB) *ExecutionService {
	return &ExecutionService{db: database, hub: NewExecutionHub()}
}

func (s *ExecutionService) Hub() *ExecutionHub { return s.hub }

func (s *ExecutionService) SetLiveEngine(l *LiveEngine) { s.live = l }

func (s *ExecutionService) LiveStatus() LiveEngineStatus {
	if s == nil || s.live == nil {
		return LiveEngineStatus{}
	}
	return s.live.Status()
}

func (s *ExecutionService) ScanLiveNow(ctx context.Context, userID int64) (int, error) {
	if s == nil || s.live == nil {
		return 0, nil
	}
	return s.live.ScanUserNow(ctx, userID)
}

const executionColumns = `id, code, name, side, action, source, shares, price_mode, limit_price,
	strategy_id, strategy_name, reason, note, config_id, signal_key, status, message,
	filled_price, filled_shares, filled_fee, expires_at, created_by, created_at, acked_at, completed_at, updated_at`

type executionScanner interface {
	Scan(dest ...any) error
}

func scanExecutionIntent(row executionScanner) (*model.ExecutionIntent, error) {
	var in model.ExecutionIntent
	var price, filledPrice sql.NullFloat64
	if err := row.Scan(
		&in.ID, &in.Code, &in.Name, &in.Side, &in.Action, &in.Source, &in.Shares, &in.PriceMode, &price,
		&in.StrategyID, &in.StrategyName, &in.Reason, &in.Note, &in.ConfigID, &in.SignalKey, &in.Status, &in.Message,
		&filledPrice, &in.FilledShares, &in.FilledFee, &in.ExpiresAt, &in.CreatedBy, &in.CreatedAt, &in.AckedAt, &in.CompletedAt, &in.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if price.Valid {
		v := price.Float64
		in.LimitPrice = &v
	}
	if filledPrice.Valid {
		v := filledPrice.Float64
		in.FilledPrice = &v
	}
	return &in, nil
}

func (s *ExecutionService) Create(ctx context.Context, userID int64, in ExecutionInput) (*model.ExecutionIntent, error) {
	intent, _, err := s.create(ctx, userID, in, false)
	return intent, err
}

// CreateLive inserts a server-generated live signal intent. A duplicate
// signal_key is idempotent and returns (nil, false, nil) without publishing.
func (s *ExecutionService) CreateLive(ctx context.Context, userID int64, in ExecutionInput) (*model.ExecutionIntent, bool, error) {
	intent, created, err := s.create(ctx, userID, in, true)
	return intent, created, err
}

func (s *ExecutionService) create(ctx context.Context, userID int64, in ExecutionInput, dedup bool) (*model.ExecutionIntent, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, ErrInvalidExecution
	}
	code := strings.TrimSpace(in.Code)
	if !executionCodePattern.MatchString(code) {
		return nil, false, fmt.Errorf("%w: code must be a 6-digit stock code", ErrInvalidExecution)
	}
	side := strings.TrimSpace(in.Side)
	if side != "buy" && side != "sell" {
		return nil, false, fmt.Errorf("%w: side must be buy or sell", ErrInvalidExecution)
	}
	if in.Shares <= 0 || in.Shares > 1000000000 {
		return nil, false, fmt.Errorf("%w: shares must be a positive integer", ErrInvalidExecution)
	}
	priceMode := strings.TrimSpace(in.PriceMode)
	if priceMode == "" {
		priceMode = "limit"
	}
	if priceMode != "limit" && priceMode != "manual" {
		return nil, false, fmt.Errorf("%w: price_mode must be limit or manual", ErrInvalidExecution)
	}
	var limitPrice *float64
	if priceMode == "limit" {
		if in.LimitPrice == nil || math.IsNaN(*in.LimitPrice) || math.IsInf(*in.LimitPrice, 0) || *in.LimitPrice <= 0 || *in.LimitPrice > 1000000 {
			return nil, false, fmt.Errorf("%w: limit_price is required and must be positive", ErrInvalidExecution)
		}
		v := math.Round(*in.LimitPrice*1000) / 1000
		limitPrice = &v
	}
	action := truncateRunes(strings.TrimSpace(in.Action), 16)
	if action == "" {
		action = "manual"
	}
	source := truncateRunes(strings.TrimSpace(in.Source), 16)
	if source == "" {
		source = "manual"
	}
	signalKey := truncateRunes(strings.TrimSpace(in.SignalKey), 200)
	if dedup && signalKey == "" {
		return nil, false, fmt.Errorf("%w: signal_key is required for live signals", ErrInvalidExecution)
	}
	name := truncateRunes(strings.TrimSpace(in.Name), 80)
	strategyName := truncateRunes(strings.TrimSpace(in.StrategyName), 120)
	reason := truncateRunes(strings.TrimSpace(in.Reason), 500)
	note := truncateRunes(strings.TrimSpace(in.Note), 500)
	createdBy := truncateRunes(strings.TrimSpace(in.CreatedBy), 80)
	if createdBy == "" {
		createdBy = "manual"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	expiresAt := strings.TrimSpace(in.ExpiresAt)
	if expiresAt != "" {
		parsed, perr := time.Parse(time.RFC3339, expiresAt)
		if perr != nil {
			return nil, false, fmt.Errorf("%w: expires_at must be RFC3339", ErrInvalidExecution)
		}
		expiresAt = parsed.UTC().Format(time.RFC3339)
	}
	var priceArg any
	if limitPrice != nil {
		priceArg = *limitPrice
	}
	query := `INSERT INTO execution_intents
		 (code, name, side, action, source, shares, price_mode, limit_price, strategy_id, strategy_name,
		  reason, note, config_id, signal_key, status, message, expires_at, created_by, created_at, acked_at, completed_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'pending','',$15,$16,$17,'','',$17)`
	if dedup {
		query += ` ON CONFLICT (signal_key) WHERE signal_key <> '' DO NOTHING`
	}
	query += ` RETURNING ` + executionColumns
	row := userQ(ctx, s.db).QueryRowContext(ctx, query,
		code, name, side, action, source, in.Shares, priceMode, priceArg, in.StrategyID, strategyName,
		reason, note, in.ConfigID, signalKey, expiresAt, createdBy, now,
	)
	intent, err := scanExecutionIntent(row)
	if errors.Is(err, sql.ErrNoRows) && dedup {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if s.hub != nil {
		s.hub.Publish(userID, ExecutionEvent{Type: "intent", Intent: intent})
	}
	return intent, true, nil
}

func (s *ExecutionService) List(ctx context.Context, limit int, activeOnly bool) ([]model.ExecutionIntent, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	query := `SELECT ` + executionColumns + ` FROM execution_intents`
	if activeOnly {
		query += ` WHERE status IN ('pending','received','filling')`
	}
	query += ` ORDER BY id DESC LIMIT $1`
	rows, err := userQ(ctx, s.db).QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.ExecutionIntent, 0)
	for rows.Next() {
		in, err := scanExecutionIntent(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *in)
	}
	return list, rows.Err()
}

func (s *ExecutionService) Active(ctx context.Context) ([]model.ExecutionIntent, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+executionColumns+` FROM execution_intents
		 WHERE status IN ('pending','received','filling') ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.ExecutionIntent, 0)
	for rows.Next() {
		in, err := scanExecutionIntent(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *in)
	}
	return list, rows.Err()
}

func (s *ExecutionService) Get(ctx context.Context, id int64) (*model.ExecutionIntent, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if id <= 0 {
		return nil, ErrInvalidExecution
	}
	row := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT `+executionColumns+` FROM execution_intents WHERE id = $1`, id)
	in, err := scanExecutionIntent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return in, err
}

func isExecutionTerminal(status string) bool {
	return status == "filled" || status == "skipped" || status == "failed" || status == "cancelled"
}

func allowedAckTransition(current, next string) bool {
	switch next {
	case "received":
		return current == "pending" || current == "received"
	case "filling":
		return current == "pending" || current == "received" || current == "filling"
	case "filled", "skipped", "failed":
		return current == "pending" || current == "received" || current == "filling" || current == next
	default:
		return false
	}
}

// Ack records a plain status report without fill details.
func (s *ExecutionService) Ack(ctx context.Context, userID, id int64, status, message string) (*model.ExecutionIntent, error) {
	return s.AckFill(ctx, userID, id, status, message, nil, 0)
}

// AckFill is Ack plus optional actual fill details recorded on `filled`.
// filled_shares is cumulative across partial receipts (omitted -> fill all
// remaining planned shares). filled_price is the price of the newly filled
// quantity (omitted -> limit price). Duplicate or lower cumulative quantities
// are idempotent / rejected without double booking.
func (s *ExecutionService) AckFill(
	ctx context.Context, userID, id int64, status, message string,
	filledPrice *float64, filledShares int64,
) (*model.ExecutionIntent, error) {
	return s.AckFillWithFee(ctx, userID, id, status, message, filledPrice, filledShares, nil)
}

// AckFillWithFee is AckFill with an optional actual fee for the new fill
// quantity (nil -> computed from fee_config / strategy config / defaults).
func (s *ExecutionService) AckFillWithFee(
	ctx context.Context, userID, id int64, status, message string,
	filledPrice *float64, filledShares int64, filledFee *float64,
) (*model.ExecutionIntent, error) {
	status = strings.TrimSpace(status)
	message = truncateRunes(strings.TrimSpace(message), 500)
	if status != "received" && status != "filling" && status != "filled" && status != "skipped" && status != "failed" {
		return nil, fmt.Errorf("%w: invalid ack status", ErrInvalidExecution)
	}
	if filledFee != nil && (math.IsNaN(*filledFee) || math.IsInf(*filledFee, 0) || *filledFee < 0) {
		return nil, fmt.Errorf("%w: filled_fee must be non-negative", ErrInvalidExecution)
	}
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	tx, err := userBeginTx(ctx, s.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var current *model.ExecutionIntent
	row := tx.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM execution_intents WHERE id = $1 FOR UPDATE`, id)
	current, err = scanExecutionIntent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if isExecutionTerminal(current.Status) {
		if current.Status == status {
			return current, nil
		}
		return nil, ErrExecutionFinal
	}
	if !allowedAckTransition(current.Status, status) {
		return nil, fmt.Errorf("%w: cannot change %s to %s", ErrInvalidExecution, current.Status, status)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ackedAt := current.AckedAt
	if ackedAt == "" {
		ackedAt = now
	}
	completedAt := current.CompletedAt
	filledPriceArg := current.FilledPrice
	filledSharesArg := current.FilledShares
	filledFeeArg := current.FilledFee
	newStatus := status
	var fillDelta int64
	var fillPrice float64
	var fillFee float64
	if status == "filled" {
		target := filledShares
		if target <= 0 {
			target = current.Shares
		}
		if target < current.FilledShares {
			return nil, fmt.Errorf("%w: filled_shares cannot decrease", ErrInvalidExecution)
		}
		if target > current.Shares {
			return nil, fmt.Errorf("%w: filled_shares cannot exceed planned shares", ErrInvalidExecution)
		}
		if target == current.FilledShares && current.FilledShares > 0 {
			// Duplicate partial/full receipt: idempotent, no ledger replay.
			return current, nil
		}
		price := 0.0
		if filledPrice != nil {
			price = *filledPrice
		} else if current.LimitPrice != nil {
			price = *current.LimitPrice
		}
		if math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 || price > 1000000 {
			return nil, fmt.Errorf("%w: filled_price is required and must be positive", ErrInvalidExecution)
		}
		price = math.Round(price*1000) / 1000
		fillDelta = target - current.FilledShares
		fillPrice = price
		if filledFee != nil {
			fillFee = *filledFee
		} else {
			computed, ferr := feeForIntent(ctx, tx, current, price, fillDelta)
			if ferr != nil {
				return nil, ferr
			}
			fillFee = computed
		}
		prevAvg := 0.0
		if current.FilledPrice != nil {
			prevAvg = *current.FilledPrice
		}
		avg := math.Round((prevAvg*float64(current.FilledShares)+price*float64(fillDelta))/float64(target)*1000) / 1000
		filledPriceArg = &avg
		filledSharesArg = target
		filledFeeArg = current.FilledFee + fillFee
		if target >= current.Shares {
			newStatus = "filled"
			completedAt = now
		} else {
			newStatus = "filling"
			completedAt = ""
		}
	} else if status == "skipped" || status == "failed" {
		completedAt = now
	}
	row = tx.QueryRowContext(ctx,
		`UPDATE execution_intents
		 SET status = $2, message = $3, acked_at = $4, completed_at = $5,
		     filled_price = $6, filled_shares = $7, filled_fee = $8, updated_at = $9
		 WHERE id = $1
		 RETURNING `+executionColumns,
		id, newStatus, message, ackedAt, completedAt, filledPriceArg, filledSharesArg, filledFeeArg, now,
	)
	updated, err := scanExecutionIntent(row)
	if err != nil {
		return nil, err
	}
	if fillDelta > 0 {
		if err := applyLiveFillTx(ctx, tx, updated, fillDelta, fillPrice, fillFee, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if s.hub != nil {
		s.hub.Publish(userID, ExecutionEvent{Type: "intent", Intent: updated})
	}
	return updated, nil
}

// ExpireIntents cancels active intents whose expires_at has passed. It returns
// the number expired and publishes each updated intent.
func (s *ExecutionService) ExpireIntents(ctx context.Context, userID int64) (int, error) {
	if s == nil || s.db == nil {
		return 0, ErrInvalidExecution
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`UPDATE execution_intents
		 SET status = 'cancelled', message = 'expired', completed_at = $1, updated_at = $1
		 WHERE status IN ('pending','received','filling') AND expires_at <> '' AND expires_at <= $1
		 RETURNING `+executionColumns, now)
	if err != nil {
		return 0, err
	}
	expired := make([]model.ExecutionIntent, 0)
	for rows.Next() {
		in, err := scanExecutionIntent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		expired = append(expired, *in)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for i := range expired {
		if s.hub != nil {
			s.hub.Publish(userID, ExecutionEvent{Type: "intent", Intent: &expired[i]})
		}
	}
	return len(expired), nil
}

func (s *ExecutionService) Cancel(ctx context.Context, userID, id int64) (*model.ExecutionIntent, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if isExecutionTerminal(current.Status) {
		return nil, ErrExecutionFinal
	}
	now := time.Now().UTC().Format(time.RFC3339)
	row := userQ(ctx, s.db).QueryRowContext(ctx,
		`UPDATE execution_intents
		 SET status = 'cancelled', message = 'cancelled from web', completed_at = $2, updated_at = $2
		 WHERE id = $1
		 RETURNING `+executionColumns,
		id, now,
	)
	updated, err := scanExecutionIntent(row)
	if err != nil {
		return nil, err
	}
	if s.hub != nil {
		s.hub.Publish(userID, ExecutionEvent{Type: "intent", Intent: updated})
	}
	return updated, nil
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

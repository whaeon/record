package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var ErrInvalidDate = errors.New("date must be YYYY-MM-DD")
var ErrInvalidMetric = errors.New("metric fields must be non-negative")
var ErrInvalidID = errors.New("invalid id")
var ErrNameRequired = errors.New("name is required")
var ErrDetailRequired = errors.New("current_detail is required")
var ErrStrategyRequired = errors.New("strategy_id is required")
var ErrNameConflict = errors.New("strategy name already exists")
var ErrNotFound = errors.New("not found")
var ErrInvalidIR = errors.New("invalid strategy ir")
var ErrUnparseable = errors.New("strategy text cannot be parsed")
var ErrDeleteConfirmRequired = errors.New("confirm=true is required")
var ErrReorderInvalid = errors.New("ids must list every strategy exactly once")

type MetricConflictError struct {
	Existing *model.StrategyMetric
}

func (e *MetricConflictError) Error() string {
	return "metric already exists"
}

type Service struct {
	strategies *repository.StrategyRepository
	metrics    *repository.MetricRepository
	notes      *repository.NoteRepository
	datasource *DatasourceService
	selection  *SelectionService
	scheduler  *SchedulerService
	backtest   *BacktestService
}

func New(
	strategies *repository.StrategyRepository,
	metrics *repository.MetricRepository,
	notes *repository.NoteRepository,
	datasource *DatasourceService,
	selection *SelectionService,
	scheduler *SchedulerService,
	backtest *BacktestService,
) *Service {
	return &Service{
		strategies: strategies,
		metrics:    metrics,
		notes:      notes,
		datasource: datasource,
		selection:  selection,
		scheduler:  scheduler,
		backtest:   backtest,
	}
}

func (s *Service) Datasource() *DatasourceService { return s.datasource }

func (s *Service) Selection() *SelectionService { return s.selection }

func (s *Service) Scheduler() *SchedulerService { return s.scheduler }

func (s *Service) Backtest() *BacktestService { return s.backtest }

// ListScheduleRuns returns recent schedule executions (newest first).
func (s *Service) ListScheduleRuns(ctx context.Context, limit int) ([]model.ScheduleRun, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.ListRuns(ctx, limit)
}

// RunSchedule triggers a manual run (trigger="manual"). force re-collects every
// dataset even when the day already looks complete.
func (s *Service) RunSchedule(ctx context.Context, date, trigger string, retryOf *int64, force bool) (*model.ScheduleRun, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.Execute(ctx, date, trigger, retryOf, force)
}

// CreateScreeningJob queues a strategy-screening pass over a date range.
func (s *Service) CreateScreeningJob(ctx context.Context, from, to string, strategyIDs []int64) (*model.ScreeningJob, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.CreateScreeningJob(ctx, from, to, strategyIDs, "manual")
}

func (s *Service) ListScreeningJobs(ctx context.Context, limit int) ([]model.ScreeningJob, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.ListScreeningJobs(ctx, limit)
}

func (s *Service) GetScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.GetScreeningJob(ctx, id)
}

func (s *Service) CancelScreeningJob(ctx context.Context, id int64) (*model.ScreeningJob, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.CancelScreeningJob(ctx, id)
}

// RetryScheduleRun re-runs a previous run's date, linking the retry to it.
func (s *Service) RetryScheduleRun(ctx context.Context, id int64, dateOverride string) (*model.ScheduleRun, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.Retry(ctx, id, dateOverride)
}

// ScheduleSession returns the collection session (progress) for a date.
func (s *Service) ScheduleSession(ctx context.Context, date string) (*model.ScheduleSession, error) {
	if s.scheduler == nil {
		return nil, ErrNotFound
	}
	return s.scheduler.Session(ctx, date)
}

// RunAutoMetrics screens strategies for a date and writes source='auto' metrics.
func (s *Service) RunAutoMetrics(ctx context.Context, req AutoMetricsRequest) ([]model.SelectionResult, error) {
	return s.selection.RunAutoMetrics(ctx, req, s.ListStrategies)
}

// ParseStrategy compiles prose and previews the matches for a date.
func (s *Service) ParseStrategy(ctx context.Context, detail, date string) (ParsedStrategy, error) {
	res, err := s.selection.ParseAndPreview(ctx, detail, date, s.loadParseLexicon(ctx))
	if err != nil {
		return ParsedStrategy{}, err
	}
	s.recordParseUnknowns(ctx, res.Warnings, detail)
	return res, nil
}

// loadParseLexicon builds the runtime synonym/clause tables from the user
// schema. Errors degrade to the built-in lexicon only.
func (s *Service) loadParseLexicon(ctx context.Context) *ParseLexicon {
	return loadParseLexicon(ctx, s.metrics)
}

// loadParseLexicon is the repository-level variant, also used by the startup
// IR repair where no Service value exists yet.
func loadParseLexicon(ctx context.Context, metrics *repository.MetricRepository) *ParseLexicon {
	if metrics == nil {
		return nil
	}
	entries, err := metrics.ListParseLexicon(ctx)
	if err != nil {
		return nil
	}
	lex := &ParseLexicon{
		Synonyms: map[string]string{},
		Clauses:  map[string][]model.StrategyCondition{},
	}
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		switch e.Kind {
		case "synonym":
			var m struct {
				To string `json:"to"`
			}
			if json.Unmarshal([]byte(e.Mapping), &m) == nil && m.To != "" {
				lex.Synonyms[e.Normalized] = normalizeText(m.To, nil)
			}
		case "clause":
			var m struct {
				Conditions []model.StrategyCondition `json:"conditions"`
			}
			if json.Unmarshal([]byte(e.Mapping), &m) == nil && len(m.Conditions) > 0 {
				lex.Clauses[e.Normalized] = m.Conditions
			}
		}
	}
	return lex
}

// recordParseUnknowns logs unrecognised fragments without affecting the save.
func (s *Service) recordParseUnknowns(ctx context.Context, warnings []string, detail string) {
	recordParseUnknowns(ctx, s.metrics, warnings, detail)
}

func recordParseUnknowns(
	ctx context.Context, metrics *repository.MetricRepository, warnings []string, detail string,
) {
	if len(warnings) == 0 || metrics == nil {
		return
	}
	_ = metrics.RecordParseUnknowns(ctx, warnings, detail, ParserVersion, nowISO())
}

// PreviewSelection screens a date against an IR without persisting anything.
func (s *Service) PreviewSelection(ctx context.Context, date string, ir model.StrategyIR) (model.SelectionResult, error) {
	return s.selection.Preview(ctx, date, ir)
}

// StrategyPicks returns one strategy/date pick snapshot.
func (s *Service) StrategyPicks(ctx context.Context, strategyID int64, date string, forwardDays int) (model.SelectionPickList, error) {
	return s.selection.Picks(ctx, strategyID, date, forwardDays)
}

// StrategyPickDays lists dates that have pick snapshots for a strategy.
func (s *Service) StrategyPickDays(ctx context.Context, strategyID int64, from, to string) ([]model.SelectionPickDay, error) {
	return s.selection.PickDays(ctx, strategyID, from, to)
}

func (s *Service) ListStrategies(ctx context.Context) ([]model.Strategy, error) {
	return s.strategies.List(ctx)
}

func (s *Service) GetStrategy(ctx context.Context, id int64) (*model.Strategy, error) {
	st, err := s.strategies.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	return st, nil
}

func (s *Service) CreateStrategy(ctx context.Context, name, detail string, params model.StrategyParams, ir *model.StrategyIR) (*model.Strategy, error) {
	name = strings.TrimSpace(name)
	detail = strings.TrimSpace(detail)
	if name == "" {
		return nil, ErrNameRequired
	}
	if detail == "" {
		return nil, ErrDetailRequired
	}
	var compiled model.StrategyIR
	if ir != nil {
		if err := model.ValidateIR(*ir); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidIR, err)
		}
		compiled = *ir
	} else {
		parsed, _, warnings, perr := ParseStrategyText(detail, s.loadParseLexicon(ctx))
		if perr != nil {
			return nil, perr
		}
		compiled = parsed
		s.recordParseUnknowns(ctx, warnings, detail)
	}
	existing, err := s.strategies.GetByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrNameConflict
	}
	now := nowISO()
	st := &model.Strategy{
		Name:          name,
		CurrentDetail: detail,
		Params:        params,
		IR:            compiled,
		IsActive:      true,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	rev := &model.StrategyRevision{
		Detail:    detail,
		Params:    params,
		IR:        compiled,
		Note:      "",
		ChangedAt: now,
	}
	if err := s.strategies.Create(ctx, st, rev); err != nil {
		if isUniqueConstraint(err) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	return st, nil
}

func (s *Service) UpdateStrategy(ctx context.Context, id int64, name, detail string, params model.StrategyParams, ir *model.StrategyIR, note string) (*model.Strategy, error) {
	name = strings.TrimSpace(name)
	detail = strings.TrimSpace(detail)
	if name == "" {
		return nil, ErrNameRequired
	}
	if detail == "" {
		return nil, ErrDetailRequired
	}
	st, err := s.strategies.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	if name != st.Name {
		dup, err := s.strategies.GetByName(ctx, name)
		if err != nil {
			return nil, err
		}
		if dup != nil && dup.ID != id {
			return nil, ErrNameConflict
		}
	}
	proseChanged := detail != st.CurrentDetail
	var compiled model.StrategyIR
	switch {
	case ir != nil && !(proseChanged && irEqual(*ir, st.IR)):
		// An explicit IR wins — unless it is just the stored one echoed back
		// while the prose changed. That means the client did not touch the
		// conditions, and the edited prose is the newer intent.
		if err := model.ValidateIR(*ir); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidIR, err)
		}
		compiled = *ir
	default:
		parsed, _, warnings, perr := ParseStrategyText(detail, s.loadParseLexicon(ctx))
		if perr != nil {
			return nil, perr
		}
		compiled = parsed
		s.recordParseUnknowns(ctx, warnings, detail)
	}
	now := nowISO()
	contentChanged := proseChanged || !paramsEqual(params, st.Params) || !irEqual(compiled, st.IR)
	st.Name = name
	st.CurrentDetail = detail
	st.Params = params
	st.IR = compiled
	st.UpdatedAt = now

	var rev *model.StrategyRevision
	if contentChanged {
		rev = &model.StrategyRevision{
			StrategyID: id,
			Detail:     detail,
			Params:     params,
			IR:         compiled,
			Note:       strings.TrimSpace(note),
			ChangedAt:  now,
		}
	}
	if err := s.strategies.Update(ctx, st, rev); err != nil {
		if isUniqueConstraint(err) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	return st, nil
}

func (s *Service) SetStrategyActive(ctx context.Context, id int64, active bool) (*model.Strategy, error) {
	st, err := s.strategies.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	if st.IsActive == active {
		return st, nil
	}
	st.IsActive = active
	st.UpdatedAt = nowISO()
	if err := s.strategies.Update(ctx, st, nil); err != nil {
		return nil, err
	}
	return st, nil
}

func (s *Service) ReorderStrategies(ctx context.Context, ids []int64) error {
	list, err := s.strategies.List(ctx)
	if err != nil {
		return err
	}
	if len(ids) != len(list) {
		return ErrReorderInvalid
	}
	seen := make(map[int64]struct{}, len(ids))
	known := make(map[int64]struct{}, len(list))
	for _, st := range list {
		known[st.ID] = struct{}{}
	}
	for _, id := range ids {
		if id <= 0 {
			return ErrReorderInvalid
		}
		if _, ok := known[id]; !ok {
			return ErrReorderInvalid
		}
		if _, dup := seen[id]; dup {
			return ErrReorderInvalid
		}
		seen[id] = struct{}{}
	}
	return s.strategies.Reorder(ctx, ids)
}

func (s *Service) DeleteStrategy(ctx context.Context, id int64, confirm bool) error {
	st, err := s.strategies.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if st == nil {
		return ErrNotFound
	}
	if !confirm {
		metricsCount, err := s.strategies.CountMetrics(ctx, id)
		if err != nil {
			return err
		}
		revCount, err := s.strategies.CountRevisions(ctx, id)
		if err != nil {
			return err
		}
		if metricsCount > 0 || revCount > 0 {
			return ErrDeleteConfirmRequired
		}
	}
	return s.strategies.Delete(ctx, id)
}

func (s *Service) ListRevisions(ctx context.Context, strategyID int64) ([]model.StrategyRevision, error) {
	st, err := s.strategies.GetByID(ctx, strategyID)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	return s.strategies.ListRevisions(ctx, strategyID)
}

func (s *Service) CreateMetric(ctx context.Context, m *model.StrategyMetric) (*model.StrategyMetric, error) {
	if err := validateDate(m.Date); err != nil {
		return nil, err
	}
	if m.StrategyID <= 0 {
		return nil, ErrStrategyRequired
	}
	if m.TotalPicks < 0 || m.LimitUpCount < 0 || m.FailedLimitCount < 0 {
		return nil, ErrInvalidMetric
	}
	st, err := s.strategies.GetByID(ctx, m.StrategyID)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	existing, err := s.metrics.GetByDateAndStrategy(ctx, m.Date, m.StrategyID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		applyRates(existing)
		return nil, &MetricConflictError{Existing: existing}
	}
	if err := s.metrics.Create(ctx, m); err != nil {
		if isUniqueConstraint(err) {
			dup, getErr := s.metrics.GetByDateAndStrategy(ctx, m.Date, m.StrategyID)
			if getErr == nil && dup != nil {
				applyRates(dup)
				return nil, &MetricConflictError{Existing: dup}
			}
		}
		return nil, err
	}
	applyRates(m)
	return m, nil
}

func (s *Service) UpdateMetric(ctx context.Context, id int64, m *model.StrategyMetric) (*model.StrategyMetric, error) {
	if err := validateDate(m.Date); err != nil {
		return nil, err
	}
	if m.StrategyID <= 0 {
		return nil, ErrStrategyRequired
	}
	if m.TotalPicks < 0 || m.LimitUpCount < 0 || m.FailedLimitCount < 0 {
		return nil, ErrInvalidMetric
	}
	current, err := s.metrics.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, ErrNotFound
	}
	st, err := s.strategies.GetByID(ctx, m.StrategyID)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	dup, err := s.metrics.GetByDateAndStrategy(ctx, m.Date, m.StrategyID)
	if err != nil {
		return nil, err
	}
	if dup != nil && dup.ID != id {
		applyRates(dup)
		return nil, &MetricConflictError{Existing: dup}
	}
	m.ID = id
	// A manual edit always makes the row manual. If it is being corrected from
	// an auto row for the first time, snapshot the pre-correction auto values and
	// timestamp so the original computation is preserved (never lost).
	if current.Source == "auto" {
		autoTotal := current.TotalPicks
		autoLimit := current.LimitUpCount
		autoFailed := current.FailedLimitCount
		m.AutoTotalPicks = &autoTotal
		m.AutoLimitUpCount = &autoLimit
		m.AutoFailedLimitCount = &autoFailed
		m.CorrectedAt = nowISO()
		m.Source = "manual"
	} else {
		// Already manual (corrected before): keep the recorded original audit and
		// the earlier correction time.
		m.AutoTotalPicks = current.AutoTotalPicks
		m.AutoLimitUpCount = current.AutoLimitUpCount
		m.AutoFailedLimitCount = current.AutoFailedLimitCount
		m.CorrectedAt = current.CorrectedAt
		m.Source = "manual"
	}
	if err := s.metrics.Update(ctx, m); err != nil {
		return nil, err
	}
	applyRates(m)
	return m, nil
}

func (s *Service) ListMetrics(ctx context.Context, from, to, strategyIDRaw, source string) ([]model.StrategyMetric, error) {
	if from != "" {
		if err := validateDate(from); err != nil {
			return nil, err
		}
	}
	if to != "" {
		if err := validateDate(to); err != nil {
			return nil, err
		}
	}
	raw := strings.TrimSpace(strategyIDRaw)
	if raw == "all" {
		list, err := s.metrics.ListAggregatedByDate(ctx, from, to)
		if err != nil {
			return nil, err
		}
		for i := range list {
			applyRates(&list[i])
		}
		return list, nil
	}
	var strategyID int64
	if raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return nil, ErrInvalidID
		}
		strategyID = id
	}
	list, err := s.metrics.List(ctx, from, to, strategyID, source)
	if err != nil {
		return nil, err
	}
	for i := range list {
		applyRates(&list[i])
	}
	return list, nil
}

func (s *Service) ListMetricDates(ctx context.Context) ([]string, error) {
	return s.metrics.ListDates(ctx)
}

func (s *Service) ExportMetricsCSV(ctx context.Context) ([]byte, error) {
	list, err := s.ListMetrics(ctx, "", "", "", "")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{
		"id", "date", "strategy_id", "strategy_name",
		"total_picks", "limit_up_count", "failed_limit_count",
		"seal_rate", "break_rate",
	}); err != nil {
		return nil, err
	}
	for _, m := range list {
		if err := w.Write([]string{
			strconv.FormatInt(m.ID, 10),
			m.Date,
			strconv.FormatInt(m.StrategyID, 10),
			m.StrategyName,
			strconv.Itoa(m.TotalPicks),
			strconv.Itoa(m.LimitUpCount),
			strconv.Itoa(m.FailedLimitCount),
			fmt.Sprintf("%.6f", m.SealRate),
			fmt.Sprintf("%.6f", m.BreakRate),
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Service) ExportNotesZip(ctx context.Context) ([]byte, error) {
	list, err := s.notes.List(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range list {
		name := n.Date + ".md"
		f, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write([]byte(n.Content)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Service) ListNotes(ctx context.Context) ([]model.ReviewNote, error) {
	list, err := s.notes.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Content = summarizeRunes(list[i].Content, 50)
	}
	return list, nil
}

func (s *Service) GetNote(ctx context.Context, date string) (*model.ReviewNote, error) {
	if err := validateDate(date); err != nil {
		return nil, err
	}
	n, err := s.notes.GetByDate(ctx, date)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return &model.ReviewNote{Date: date, Content: ""}, nil
	}
	return n, nil
}

func (s *Service) UpsertNote(ctx context.Context, date, content string) (*model.ReviewNote, error) {
	if err := validateDate(date); err != nil {
		return nil, err
	}
	return s.notes.Upsert(ctx, date, content, nowISO())
}

func applyRates(m *model.StrategyMetric) {
	touch := m.LimitUpCount + m.FailedLimitCount
	if touch <= 0 {
		m.SealRate = 0
		m.BreakRate = 0
		return
	}
	m.SealRate = float64(m.LimitUpCount) / float64(touch)
	m.BreakRate = float64(m.FailedLimitCount) / float64(touch)
}

func validateDate(date string) error {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ErrInvalidDate
	}
	if t.Format("2006-01-02") != date {
		return ErrInvalidDate
	}
	return nil
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// paramsEqual compares two structured param sets by their JSON encoding, which
// is stable for the fixed struct layout.
// irEqual compares two IR trees by their canonical JSON encoding.
func irEqual(a, b model.StrategyIR) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return string(ab) == string(bb)
}

func paramsEqual(a, b model.StrategyParams) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return string(ab) == string(bb)
}

func summarizeRunes(text string, max int) string {
	t := strings.Join(strings.Fields(text), " ")
	runes := []rune(t)
	if len(runes) <= max {
		return t
	}
	return string(runes[:max]) + "..."
}

func isUniqueConstraint(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "duplicate key value violates unique constraint") ||
		strings.Contains(msg, "SQLSTATE 23505")
}

// ParseUnknowns lists unresolved strategy-text fragments.
func (s *Service) ParseUnknowns(ctx context.Context, limit int) ([]model.ParseUnknown, error) {
	return s.metrics.ListParseUnknowns(ctx, limit)
}

// SetParseUnknownStatus marks a fragment as new / mapped / ignored.
func (s *Service) SetParseUnknownStatus(ctx context.Context, normalized, status string) error {
	switch status {
	case "new", "mapped", "ignored":
	default:
		return fmt.Errorf("%w: unknown status %q", ErrInvalidIR, status)
	}
	return s.metrics.SetParseUnknownStatus(ctx, normalized, status)
}

// ParseLexicon lists user-maintained synonyms/clause mappings.
func (s *Service) ParseLexicon(ctx context.Context) ([]model.ParseLexiconEntry, error) {
	return s.metrics.ListParseLexicon(ctx)
}

// SaveParseLexicon validates and stores one synonym or clause mapping.
func (s *Service) SaveParseLexicon(ctx context.Context, phrase, kind, mapping, unknown string) (model.ParseLexiconEntry, error) {
	phrase = strings.TrimSpace(phrase)
	if phrase == "" {
		return model.ParseLexiconEntry{}, fmt.Errorf("%w: phrase is required", ErrInvalidIR)
	}
	normalized := normalizeText(phrase, nil)
	if normalized == "" {
		return model.ParseLexiconEntry{}, fmt.Errorf("%w: phrase is empty after normalisation", ErrInvalidIR)
	}
	switch kind {
	case "synonym":
		var m struct {
			To string `json:"to"`
		}
		if err := json.Unmarshal([]byte(mapping), &m); err != nil || strings.TrimSpace(m.To) == "" {
			return model.ParseLexiconEntry{}, fmt.Errorf("%w: synonym mapping needs {to}", ErrInvalidIR)
		}
	case "clause":
		var m struct {
			Conditions []model.StrategyCondition `json:"conditions"`
		}
		if err := json.Unmarshal([]byte(mapping), &m); err != nil || len(m.Conditions) == 0 {
			return model.ParseLexiconEntry{}, fmt.Errorf("%w: clause mapping needs conditions", ErrInvalidIR)
		}
		ir := model.StrategyIR{Version: model.IRVersion, Logic: "and", Conditions: m.Conditions}
		if err := model.ValidateIR(ir); err != nil {
			return model.ParseLexiconEntry{}, fmt.Errorf("%w: %v", ErrInvalidIR, err)
		}
	default:
		return model.ParseLexiconEntry{}, fmt.Errorf("%w: kind must be synonym or clause", ErrInvalidIR)
	}
	entry := model.ParseLexiconEntry{
		Phrase:     phrase,
		Normalized: normalized,
		Kind:       kind,
		Mapping:    mapping,
		Enabled:    true,
		Source:     "user",
		CreatedAt:  nowISO(),
	}
	id, err := s.metrics.UpsertParseLexicon(ctx, entry)
	if err != nil {
		return model.ParseLexiconEntry{}, err
	}
	entry.ID = id
	if unknown != "" {
		_ = s.metrics.SetParseUnknownStatus(ctx, unknown, "mapped")
	}
	return entry, nil
}

// SetParseLexiconEnabled toggles one entry.
func (s *Service) SetParseLexiconEnabled(ctx context.Context, id int64, enabled bool) error {
	ok, err := s.metrics.SetParseLexiconEnabled(ctx, id, enabled)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// DeleteParseLexicon removes one entry.
func (s *Service) DeleteParseLexicon(ctx context.Context, id int64) error {
	ok, err := s.metrics.DeleteParseLexicon(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

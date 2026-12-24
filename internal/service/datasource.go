package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var ErrDatasourceUnavailable = errors.New("data source service unavailable")

// ErrUnknownDataset rejects ledger operations for a dataset the contract does
// not know about.
var ErrUnknownDataset = errors.New("unknown dataset")

// ErrNotSnapshot rejects snapshot-only operations for a dated dataset.
var ErrNotSnapshot = errors.New("dataset is not a snapshot")

// failureWindowDays is how many *natural* days a failed ledger day stays
// actionable (T-92: it used to be 30 trading days, which kept a three-week-old
// outage on the health page for six weeks).
const failureWindowDays = 15

// failureCutoff returns the oldest date still counted as an actionable
// failure. A failed day dated before it is "expired".
func failureCutoff(now time.Time) string {
	return now.AddDate(0, 0, -failureWindowDays).Format("2006-01-02")
}

// healWindowDays bounds the ledger self-heal to the recent past: the health
// page shows at most 30 days, and scanning older canonical data would cost more
// than it repairs.
const healWindowDays = 30

// healInterval throttles the read-path self-heal. The health page polls, so
// healing on every read would scan the same canonical tables every few seconds.
const healInterval = 5 * time.Minute

// HealCoverage reconciles the coverage ledger with the canonical tables.
//
// The ledger is a cache of "what the canonical tables hold"; it drifts whenever
// a write path forgets to record a day (older backfill code, a crash between
// write and ledger) or when a failure is later fixed by data. Repairing it from
// the data itself keeps the health page honest without a nightly job.
//
// It is called at startup, after a backfill finishes, and (throttled) before a
// coverage read. “full“ skips the throttle and also discovers canonical days
// the ledger is missing entirely (an aggregate over the window); the read path
// only repairs days the ledger already contradicts.
func (s *DatasourceService) HealCoverage(ctx context.Context, full bool) (repository.LedgerHeal, error) {
	var out repository.LedgerHeal
	if s.runs == nil {
		return out, nil
	}
	s.healMu.Lock()
	defer s.healMu.Unlock()
	if !full && !s.lastHeal.IsZero() && time.Since(s.lastHeal) < healInterval {
		return s.lastHealResult, nil
	}
	now := time.Now().In(marketLocation)
	to := now.Format("2006-01-02")
	from := now.AddDate(0, 0, -healWindowDays).Format("2006-01-02")
	trading := make([]string, 0, healWindowDays)
	for d := now.AddDate(0, 0, -healWindowDays); !d.After(now); d = d.AddDate(0, 0, 1) {
		iso := d.Format("2006-01-02")
		if calendar.IsTradingDay(iso) {
			trading = append(trading, iso)
		}
	}
	contract, err := s.CachedContract(ctx)
	if err != nil {
		return out, err
	}
	res, err := s.runs.HealLedger(ctx, from, to, failureCutoff(now), trading, full, ledgerSourcesFromContract(contract))
	if err != nil {
		return out, err
	}
	s.lastHeal = time.Now()
	s.lastHealResult = res
	if res.Repaired > 0 || res.NonTradingRemoved > 0 || res.ExpiredRemoved > 0 {
		log.Printf("coverage heal: repaired=%d non_trading_removed=%d expired_removed=%d",
			res.Repaired, res.NonTradingRemoved, res.ExpiredRemoved)
	}
	return res, nil
}

// DatasourceUpstreamError carries a non-200 datasource response through so the
// handler can mirror the upstream status and error body for read endpoints.
type DatasourceUpstreamError struct {
	Status int
	Body   json.RawMessage
}

func (e *DatasourceUpstreamError) Error() string {
	return fmt.Sprintf("datasource returned status %d", e.Status)
}

// DatasourceService is a thin proxy + read facade over the standalone
// datasource service. It never selects a source: it forwards dataset/params to
// the service and mirrors run records from the datasource schema.
type DatasourceService struct {
	baseURL string
	client  *http.Client
	// backfillClient gets a longer timeout: a backfill batch fetches dozens of
	// codes serially under throttling, and after a crash the datasource service
	// may still be finishing the orphaned request. Batches are sized so a normal
	// run stays well under two minutes; this is only headroom.
	backfillClient *http.Client
	// uploadClient intentionally has no overall timeout: uploads can be large
	// and run over slow links for a long time. The request context still cancels
	// the upstream request when the browser disconnects.
	uploadClient   *http.Client
	runs           *repository.DatasourceRepository
	healMu         sync.Mutex
	lastHeal       time.Time
	lastHealResult repository.LedgerHeal

	contractMu      sync.RWMutex
	contractCache   []DatasetContract
	contractCacheAt time.Time
}

func NewDatasourceService(baseURL string, runs *repository.DatasourceRepository) *DatasourceService {
	return &DatasourceService{
		baseURL: baseURL,
		// A full-market snapshot or one backfill batch can queue behind the
		// datasource service's single fetch lock. Keep enough headroom so a
		// slow-but-healthy upstream is not misreported as "service unavailable".
		client:         &http.Client{Timeout: 600 * time.Second},
		backfillClient: &http.Client{Timeout: 600 * time.Second},
		uploadClient:   &http.Client{},
		runs:           runs,
	}
}

// Upload forwards a multipart file-import request to the datasource service.
// The datasource status code is returned unchanged so the handler can pass a
// structured 4xx/5xx through instead of flattening it.
func (s *DatasourceService) Upload(ctx context.Context, contentType string, body io.Reader) (json.RawMessage, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/uploads", body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := s.uploadClient.Do(req)
	if err != nil {
		// Keep the wrapped error so the handler can still spot a MaxBytesError
		// raised while streaming the request body.
		return nil, 0, fmt.Errorf("%w: %w", ErrDatasourceUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, 0, err
	}
	return json.RawMessage(raw), resp.StatusCode, nil
}

// Uploads lists recent import jobs. The status is passed through so a 4xx from
// the datasource (e.g. bad limit) is not flattened into 503.
func (s *DatasourceService) Uploads(ctx context.Context, limit string) (json.RawMessage, int, error) {
	q := url.Values{}
	if limit != "" {
		q.Set("limit", limit)
	}
	return s.getStatus(ctx, "/uploads?"+q.Encode())
}

// ExportDataset opens a streaming canonical dataset export from the datasource
// service. The caller must close Body and pass through non-200 responses.
func (s *DatasourceService) ExportDataset(ctx context.Context, dataset, start, end string) (*http.Response, error) {
	if !s.Enabled() {
		return nil, ErrDatasourceUnavailable
	}
	q := url.Values{}
	q.Set("dataset", dataset)
	q.Set("start", start)
	q.Set("end", end)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/transfer/export?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDatasourceUnavailable, err)
	}
	return resp, nil
}

// ImportCanonical forwards one canonical gzip CSV import to the datasource
// service. The response body is bounded; import errors keep their status.
func (s *DatasourceService) ImportCanonical(ctx context.Context, contentType string, body io.Reader) (json.RawMessage, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/transfer/import", body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := s.uploadClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrDatasourceUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, 0, err
	}
	return json.RawMessage(raw), resp.StatusCode, nil
}

// UploadJob returns one import job by id, with the datasource status code.
func (s *DatasourceService) UploadJob(ctx context.Context, id string) (json.RawMessage, int, error) {
	return s.getStatus(ctx, "/uploads/"+url.PathEscape(id))
}

func (s *DatasourceService) getStatus(ctx context.Context, path string) (json.RawMessage, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return nil, 0, err
	}
	return s.doStatus(req)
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
	return s.postWith(ctx, s.client, path, body)
}

func (s *DatasourceService) postWith(ctx context.Context, client *http.Client, path string, body []byte) (json.RawMessage, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDatasourceUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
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
	raw, status, err := s.doStatus(req)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrDatasourceUnavailable, status)
	}
	return raw, nil
}

func (s *DatasourceService) doStatus(req *http.Request) (json.RawMessage, int, error) {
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

// Capabilities proxies GET /capabilities (sources + matrix).
func (s *DatasourceService) Capabilities(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/capabilities")
}

// IntradaySnapshot is the datasource collector's current in-progress minute
// snapshot used by the server-side live execution engine.
type IntradaySnapshot struct {
	Date          string `json:"date"`
	AsOf          string `json:"as_of"`
	LastSuccessAt string `json:"last_success_at"`
	Source        string `json:"source"`
	Codes         int    `json:"codes"`
	Bars          []struct {
		Code   string   `json:"code"`
		TS     string   `json:"ts"`
		Open   float64  `json:"open"`
		High   float64  `json:"high"`
		Low    float64  `json:"low"`
		Close  float64  `json:"close"`
		Volume float64  `json:"volume"`
		Amount *float64 `json:"amount"`
	} `json:"bars"`
}

func (s *DatasourceService) IntradaySnapshot(ctx context.Context) (*IntradaySnapshot, error) {
	raw, err := s.get(ctx, "/intraday/snapshot")
	if err != nil {
		return nil, err
	}
	var out IntradaySnapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Routing proxies GET /routing (source order + breaker state).
func (s *DatasourceService) Routing(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/routing")
}

// Datasets proxies GET /datasets (available datasets + params).
func (s *DatasourceService) Datasets(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/datasets")
}

// Metadata proxies GET /metadata (dataset/field/source display metadata).
func (s *DatasourceService) Metadata(ctx context.Context) (json.RawMessage, error) {
	return s.get(ctx, "/metadata")
}

// DatasetContract is the collection policy the datasource service publishes for
// one canonical dataset. The scheduler derives its dataset list and
// completeness rules from these values instead of hard-coding them.
type DatasetContract struct {
	Name             string  `json:"name"`
	Purpose          string  `json:"purpose"`
	DefaultScheduled bool    `json:"default_scheduled"`
	MinRows          int     `json:"min_rows"`
	CoverageOf       string  `json:"coverage_of"`
	CoverageRatio    float64 `json:"coverage_ratio"`
	EmptyOK          bool    `json:"empty_ok"`
	SupportsRange    bool    `json:"supports_range"`
	Backfillable     bool    `json:"backfillable"`
	Snapshot         bool    `json:"snapshot"`
	// T-120 collection/storage shape.
	Table              string `json:"table"`
	DateCol            string `json:"date_col"`
	HasFetchedAt       bool   `json:"has_fetched_at"`
	RowScope           string `json:"row_scope"`
	CoverageUnit       string `json:"coverage_unit"`
	CloseCheck         bool   `json:"close_check"`
	NoDataOnOutOfRange bool   `json:"no_data_on_out_of_range"`
	AcceptEmptyRows    bool   `json:"accept_empty_rows"`
	BackfillUnit       string `json:"backfill_unit"`
	LedgerSource       bool   `json:"ledger_source"`
	MinSchemaVersion   int    `json:"min_schema_version"`
	AutoBackfill       bool   `json:"auto_backfill"`
}

// Contract fetches the machine-readable dataset contract. It returns
// ErrDatasourceUnavailable when the service is not configured or unreachable.
func (s *DatasourceService) Contract(ctx context.Context) ([]DatasetContract, error) {
	raw, err := s.get(ctx, "/contract")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Datasets []DatasetContract `json:"datasets"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("decode dataset contract: %w", err)
	}
	if len(payload.Datasets) == 0 {
		return nil, fmt.Errorf("dataset contract is empty")
	}
	s.contractMu.Lock()
	s.contractCache = append([]DatasetContract(nil), payload.Datasets...)
	s.contractCacheAt = time.Now()
	s.contractMu.Unlock()
	return payload.Datasets, nil
}

// CachedContract returns the dataset contract with a short TTL. A transient
// datasource outage keeps the last good copy so direct-schema read paths keep
// working.
func (s *DatasourceService) CachedContract(ctx context.Context) ([]DatasetContract, error) {
	s.contractMu.RLock()
	fresh := !s.contractCacheAt.IsZero() && time.Since(s.contractCacheAt) < contractTTL
	cached := append([]DatasetContract(nil), s.contractCache...)
	s.contractMu.RUnlock()
	if fresh {
		return cached, nil
	}
	list, err := s.Contract(ctx)
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, err
	}
	s.contractMu.Lock()
	s.contractCache = append([]DatasetContract(nil), list...)
	s.contractCacheAt = time.Now()
	s.contractMu.Unlock()
	return list, nil
}

// ContractMap returns the cached contract keyed by dataset name.
func (s *DatasourceService) ContractMap(ctx context.Context) (map[string]DatasetContract, error) {
	list, err := s.CachedContract(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]DatasetContract, len(list))
	for _, c := range list {
		out[c.Name] = c
	}
	return out, nil
}

// DatasetPolicy returns one dataset's contract entry.
func (s *DatasourceService) DatasetPolicy(ctx context.Context, dataset string) (DatasetContract, error) {
	contract, err := s.ContractMap(ctx)
	if err != nil {
		return DatasetContract{}, err
	}
	spec, ok := contract[dataset]
	if !ok {
		return DatasetContract{}, fmt.Errorf("%w: %s", ErrUnknownDataset, dataset)
	}
	return spec, nil
}

func ledgerSourcesFromContract(contract []DatasetContract) []repository.LedgerSource {
	out := make([]repository.LedgerSource, 0, len(contract))
	for _, c := range contract {
		if !c.LedgerSource || c.Table == "" || c.DateCol == "" {
			continue
		}
		out = append(out, repository.LedgerSource{Dataset: c.Name, Table: c.Table, DateCol: c.DateCol})
	}
	return out
}

// ActiveSecurityCount is the current universe size, used as the reference for
// coverage-relative completeness floors.
func (s *DatasourceService) ActiveSecurityCount(ctx context.Context) (int, error) {
	return s.runs.ActiveSecurityCount(ctx)
}

// DatasetFetched reports whether a successful collection record exists for the
// dataset on the given date. It lets the scheduler treat "collected but empty"
// (e.g. no suspended stocks) differently from "never collected".
func (s *DatasourceService) DatasetFetched(ctx context.Context, dataset, date string, snapshot bool) (bool, error) {
	return s.runs.DatasetFetched(ctx, dataset, date, snapshot)
}

// Coverage summarizes the daily coverage ledger per dataset over the last
// recentDays trading days. It is the single source for the health UI: gaps are
// computed here with the trading calendar, not inferred in the browser.
func (s *DatasourceService) Coverage(ctx context.Context, recentDays int) ([]model.DatasetCoverage, error) {
	if recentDays <= 0 {
		recentDays = 7
	}
	if recentDays > 30 {
		recentDays = 30
	}
	contract, err := s.CachedContract(ctx)
	if err != nil {
		return nil, err
	}
	// The ledger mirrors the canonical tables; repair it first so the page never
	// reports "missing" for a day that already holds rows. Best effort: a heal
	// failure must not take the page down.
	if _, herr := s.HealCoverage(ctx, false); herr != nil {
		log.Printf("coverage heal: %v", herr)
	}
	now := time.Now().In(marketLocation)
	cutoff := failureCutoff(now)
	stats, err := s.runs.DatasetDayStats(ctx, cutoff)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]repository.DatasetDayStats, len(stats))
	for _, st := range stats {
		byName[st.Dataset] = st
	}

	trading := lastTradingDays(now, recentDays)
	successDates := map[string]map[string]bool{}
	if len(trading) > 0 {
		successDates, err = s.runs.DatasetCoveredDates(ctx, trading[0], trading[len(trading)-1], 0)
		if err != nil {
			return nil, err
		}
	}

	out := make([]model.DatasetCoverage, 0, len(contract))
	for _, c := range contract {
		st := byName[c.Name]
		cov := model.DatasetCoverage{
			Dataset:            c.Name,
			Snapshot:           c.Snapshot,
			LatestDate:         st.LatestDate,
			EarliestDate:       st.EarliestDate,
			Days:               st.Days,
			NoDataDays:         st.NoDataDays,
			RecentMissing:      []string{},
			LastSuccessAt:      st.LastSuccessAt,
			LastAttemptAt:      st.LastAttemptAt,
			LastErrorCode:      st.LastErrorCode,
			LastErrorDate:      st.LastErrorDate,
			UnresolvedFailed:   st.UnresolvedFailed,
			AcknowledgedFailed: st.AcknowledgedFailed,
			ExpiredFailed:      st.ExpiredFailed,
		}
		if c.Snapshot {
			// Snapshots now carry one ledger row per collection day, so the
			// latest date/row count are meaningful: it is the last universe
			// snapshot and how many active stocks it held.
			if st.LatestDate != "" {
				cov.SnapshotDate = st.LatestDate
				cov.SnapshotRows = st.LatestRows
				if added, retired, err := s.runs.SnapshotUniverseChanges(ctx, st.LatestDate); err == nil {
					cov.SnapshotAdded = len(added)
					cov.SnapshotRetired = len(retired)
				}
			}
		} else {
			for _, date := range trading {
				if !successDates[c.Name][date] {
					cov.RecentMissing = append(cov.RecentMissing, date)
				}
			}
		}
		// Only unacknowledged, unexpired failures make a dataset "failed":
		// a human can acknowledge a day, and old failures age out of the
		// actionable window (but stay listed for auditing).
		actionableFailed := st.UnresolvedFailed - st.ExpiredFailed
		latestTrading := ""
		if days := lastTradingDays(now, 1); len(days) > 0 {
			latestTrading = days[0]
		}
		switch {
		case actionableFailed > 0:
			cov.Status = "failed"
		case c.Snapshot && st.LatestDate == "":
			cov.Status = "missing"
		case c.Snapshot && latestTrading != "" && st.LatestDate < latestTrading:
			// A snapshot older than the latest trading day is stale: the
			// universe may have changed since, so ask for a refresh.
			cov.Status = "missing"
		case !c.Snapshot && st.Days == 0 && st.NoDataDays > 0:
			// Collected, but the upstream has nothing for these days (outside
			// its retention window). Same user-facing meaning as never having
			// data, and not a failure.
			cov.Status = "no_data"
		case !c.Snapshot && st.Days == 0:
			cov.Status = "missing"
		case !c.Snapshot && len(cov.RecentMissing) > 0:
			cov.Status = "missing"
		default:
			cov.Status = "ok"
		}
		out = append(out, cov)
	}
	return out, nil
}

// validateDatasetDay checks the dataset is in the contract and the optional
// date is well formed.
func (s *DatasourceService) validateDatasetDay(ctx context.Context, dataset, date string) error {
	contract, err := s.Contract(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, c := range contract {
		if c.Name == dataset {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%w: %s", ErrUnknownDataset, dataset)
	}
	if date != "" {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return ErrInvalidDate
		}
	}
	return nil
}

// coverageFor returns one dataset's freshly computed coverage summary.
func (s *DatasourceService) coverageFor(ctx context.Context, dataset string) (model.DatasetCoverage, error) {
	list, err := s.Coverage(ctx, 7)
	if err != nil {
		return model.DatasetCoverage{}, err
	}
	for _, c := range list {
		if c.Dataset == dataset {
			return c, nil
		}
	}
	return model.DatasetCoverage{}, fmt.Errorf("%w: %s", ErrUnknownDataset, dataset)
}

// AckFailure acknowledges one failed day, or every currently unresolved failed
// day of the dataset when date is empty. Acknowledgement only affects status and
// display; the ledger rows are kept. Returns the refreshed coverage summary.
func (s *DatasourceService) AckFailure(ctx context.Context, dataset, date, note string) (model.DatasetCoverage, error) {
	if err := s.validateDatasetDay(ctx, dataset, date); err != nil {
		return model.DatasetCoverage{}, err
	}
	at := time.Now().In(marketLocation).Format(time.RFC3339)
	if date != "" {
		ok, err := s.runs.AckDatasetDay(ctx, dataset, date, note, at)
		if err != nil {
			return model.DatasetCoverage{}, err
		}
		if !ok {
			return model.DatasetCoverage{}, fmt.Errorf("%w: %s has no failed day %s", ErrNotFound, dataset, date)
		}
	} else if _, err := s.runs.AckAllFailed(ctx, dataset, note, at); err != nil {
		return model.DatasetCoverage{}, err
	}
	return s.coverageFor(ctx, dataset)
}

// UnackFailure revokes the acknowledgement of one failed day.
func (s *DatasourceService) UnackFailure(ctx context.Context, dataset, date string) (model.DatasetCoverage, error) {
	if date == "" {
		return model.DatasetCoverage{}, ErrInvalidDate
	}
	if err := s.validateDatasetDay(ctx, dataset, date); err != nil {
		return model.DatasetCoverage{}, err
	}
	ok, err := s.runs.UnackDatasetDay(ctx, dataset, date)
	if err != nil {
		return model.DatasetCoverage{}, err
	}
	if !ok {
		return model.DatasetCoverage{}, fmt.Errorf("%w: %s has no failed day %s", ErrNotFound, dataset, date)
	}
	return s.coverageFor(ctx, dataset)
}

// Failures lists a dataset's failed days split into unresolved and
// acknowledged, with the actionable cutoff so the UI can mark history.
func (s *DatasourceService) Failures(ctx context.Context, dataset string) (model.DatasetFailures, error) {
	if err := s.validateDatasetDay(ctx, dataset, ""); err != nil {
		return model.DatasetFailures{}, err
	}
	cutoff := failureCutoff(time.Now().In(marketLocation))
	rows, err := s.runs.DatasetFailedDays(ctx, dataset)
	if err != nil {
		return model.DatasetFailures{}, err
	}
	out := model.DatasetFailures{
		Dataset:      dataset,
		Cutoff:       cutoff,
		Unresolved:   []model.DatasetFailure{},
		Acknowledged: []model.DatasetFailure{},
	}
	for _, f := range rows {
		f.Expired = f.Date < cutoff
		if f.AcknowledgedAt == "" {
			out.Unresolved = append(out.Unresolved, f)
		} else {
			out.Acknowledged = append(out.Acknowledged, f)
		}
	}
	return out, nil
}

// SnapshotChanges lists which stocks entered or left the universe on the most
// recent snapshot date. Only snapshot datasets have a universe to diff.
func (s *DatasourceService) SnapshotChanges(ctx context.Context, dataset string) (model.SnapshotChanges, error) {
	contract, err := s.Contract(ctx)
	if err != nil {
		return model.SnapshotChanges{}, err
	}
	snapshot := false
	known := false
	for _, c := range contract {
		if c.Name == dataset {
			known = true
			snapshot = c.Snapshot
			break
		}
	}
	if !known {
		return model.SnapshotChanges{}, fmt.Errorf("%w: %s", ErrUnknownDataset, dataset)
	}
	if !snapshot {
		return model.SnapshotChanges{}, fmt.Errorf("%w: %s", ErrNotSnapshot, dataset)
	}
	date, err := s.runs.LatestSnapshotDate(ctx, dataset)
	if err != nil {
		return model.SnapshotChanges{}, err
	}
	out := model.SnapshotChanges{
		Dataset: dataset,
		Date:    date,
		Added:   []model.UniverseChange{},
		Retired: []model.UniverseChange{},
	}
	if date == "" {
		return out, nil
	}
	added, retired, err := s.runs.SnapshotUniverseChanges(ctx, date)
	if err != nil {
		return model.SnapshotChanges{}, err
	}
	out.Added = added
	out.Retired = retired
	return out, nil
}

// lastTradingDays returns the most recent n trading days up to end, ascending.
func lastTradingDays(end time.Time, n int) []string {
	days := make([]string, 0, n)
	for d := end; len(days) < n; d = d.AddDate(0, 0, -1) {
		iso := d.Format("2006-01-02")
		if iso < calendar.MinDate {
			break
		}
		if calendar.IsTradingDay(iso) {
			days = append(days, iso)
		}
	}
	for i, j := 0, len(days)-1; i < j; i, j = i+1, j-1 {
		days[i], days[j] = days[j], days[i]
	}
	return days
}

// CoveredDates returns the dates a dataset has a coverage answer for within
// [from,to] (no_data, or success with at least minRows rows). Used by the
// auto-backfill planner so a partially fetched range is still a gap.
func (s *DatasourceService) CoveredDates(ctx context.Context, dataset, from, to string, minRows int) (map[string]bool, error) {
	all, err := s.runs.DatasetCoveredDates(ctx, from, to, minRows)
	if err != nil {
		return nil, err
	}
	return all[dataset], nil
}

// StockBars returns one code's daily candles for the K-line view.
func (s *DatasourceService) StockBars(ctx context.Context, code, from, to string, limit int) ([]model.StockBar, error) {
	return s.runs.BarsByCode(ctx, code, from, to, limit)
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

// FetchResult is a parsed successful/failed collection response.
type FetchResult struct {
	RunID         int64 `json:"run_id"`
	RowsWritten   int   `json:"rows_written"`
	SchemaVersion int   `json:"schema_version"`
	// Skipped is set when the datasource service found the day already
	// complete and made no upstream call ("already_complete").
	Skipped string `json:"skipped,omitempty"`
	// Diff is present on an explicit force re-fetch: how the new payload
	// differed from what was stored.
	Diff *FetchDiff `json:"diff,omitempty"`
}

// FetchDiff counts how a force re-fetch changed the stored rows.
type FetchDiff struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Deleted int `json:"deleted"`
}

// Fetch triggers a dataset collection through the datasource service and parses
// the run metadata. Non-200 responses are returned as errors so the scheduler
// can record the failure; unreachable service yields ErrDatasourceUnavailable.
func (s *DatasourceService) Fetch(ctx context.Context, dataset string, params map[string]any) (FetchResult, error) {
	return s.fetchWith(ctx, s.client, dataset, params)
}

// Recollect re-fetches one dataset/day even when it already looks complete and
// replaces the stored rows, returning the added/updated/deleted diff.
func (s *DatasourceService) Recollect(ctx context.Context, dataset, date string) (FetchResult, error) {
	params := map[string]any{"force": true}
	if date != "" {
		params["date"] = date
	}
	return s.fetchWith(ctx, s.client, dataset, params)
}

// Collect fetches one dataset once through the datasource service without
// forcing a replacement. Snapshot datasets ignore the date (a snapshot is a
// full-universe refresh stamped with its collection day); dated datasets pass
// the given day.
func (s *DatasourceService) Collect(ctx context.Context, dataset, date string) (FetchResult, error) {
	contract, err := s.Contract(ctx)
	if err != nil {
		return FetchResult{}, err
	}
	found := false
	snapshot := false
	for _, c := range contract {
		if c.Name == dataset {
			found = true
			snapshot = c.Snapshot
			break
		}
	}
	if !found {
		return FetchResult{}, fmt.Errorf("%w: %s", ErrUnknownDataset, dataset)
	}
	params := map[string]any{}
	if !snapshot && date != "" {
		params["date"] = date
	}
	return s.Fetch(ctx, dataset, params)
}

// FetchBackfill is Fetch with the longer timeout used by backfill batches.
func (s *DatasourceService) FetchBackfill(ctx context.Context, dataset string, params map[string]any) (FetchResult, error) {
	return s.fetchWith(ctx, s.backfillClient, dataset, params)
}

func (s *DatasourceService) fetchWith(ctx context.Context, client *http.Client, dataset string, params map[string]any) (FetchResult, error) {
	var res FetchResult
	body, err := json.Marshal(params)
	if err != nil {
		return res, err
	}
	raw, status, err := s.postWith(ctx, client, "/datasets/"+dataset+"/fetch", body)
	if err != nil {
		return res, err
	}
	if status != http.StatusOK {
		var payload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &payload)
		msg := payload.Error
		if msg == "" {
			msg = fmt.Sprintf("fetch status %d", status)
		}
		if payload.Code != "" {
			msg = payload.Code + ": " + msg
		}
		return res, fmt.Errorf("%s", msg)
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, err
	}
	return res, nil
}

// Securities returns the current security master (code universe) from the
// datasource schema. Backfill planner uses it to size daily_bars code batches.
func (s *DatasourceService) Securities(ctx context.Context) ([]repository.SecurityRow, error) {
	return s.runs.Securities(ctx)
}

// ListRuns mirrors recent fetch runs from the datasource schema.
func (s *DatasourceService) ListRuns(ctx context.Context, filter repository.RunFilter) ([]model.FetchRun, error) {
	return s.runs.ListRuns(ctx, filter)
}

// DatasetVersion reports the row count and version snapshot for a dataset/date.
// Used by the scheduler to decide whether a day's data is complete.
func (s *DatasourceService) DatasetVersion(ctx context.Context, dataset, date string) (model.DatasetVersion, error) {
	spec, err := s.DatasetPolicy(ctx, dataset)
	if err != nil {
		return model.DatasetVersion{}, err
	}
	return s.runs.DatasetVersion(ctx, dataset, date, repository.DatasetVersionShape{
		Table:        spec.Table,
		DateCol:      spec.DateCol,
		RowScope:     spec.RowScope,
		HasFetchedAt: spec.HasFetchedAt,
	})
}

// GetRun returns one run record by id.
func (s *DatasourceService) GetRun(ctx context.Context, id int64) (model.FetchRun, error) {
	return s.runs.GetRun(ctx, id)
}

// LatestTradingDate returns the most recent trading date in daily_bars or
// suspension, or "".
func (s *DatasourceService) LatestTradingDate(ctx context.Context) (string, error) {
	return s.runs.LatestTradingDate(ctx)
}

// SearchStocks searches stocks by code or name for a date. When date is empty
// it resolves the latest trading date first.
func (s *DatasourceService) SearchStocks(ctx context.Context, date, q string, limit int) (model.StockSearchResult, error) {
	if date == "" {
		latest, err := s.runs.LatestTradingDate(ctx)
		if err != nil {
			return model.StockSearchResult{}, err
		}
		date = latest
	}
	rows, err := s.runs.SearchStocks(ctx, date, q, limit)
	if err != nil {
		return model.StockSearchResult{}, err
	}
	return model.StockSearchResult{Date: date, Rows: rows}, nil
}

// GetStock returns the detail card for one code on a date. When date is empty
// it resolves the latest trading date first. Returns sql.ErrNoRows when the
// code is not a known security.
func (s *DatasourceService) GetStock(ctx context.Context, code, date string) (model.StockDetail, error) {
	if date == "" {
		latest, err := s.runs.LatestTradingDate(ctx)
		if err != nil {
			return model.StockDetail{}, err
		}
		date = latest
	}
	return s.runs.GetStock(ctx, date, code)
}

// MarketOverview aggregates the day's breadth: up/down/flat counts, limit-up
// (from limit_pool) and limit-down (board/ST-aware price comparison) counts,
// the pct_chg distribution buckets (left-closed right-open, >10 includes
// limit-ups) and the suspended-stock list. When date is empty it resolves the
// latest trading date first. Returns sql.ErrNoRows when the date has no bars.
// AvailableDates reports historical trading days that actually have daily
// bars so clients can constrain date pickers and flag low-coverage days.
func (s *DatasourceService) AvailableDates(ctx context.Context, limit int) (model.AvailableDates, error) {
	if s == nil || s.runs == nil {
		return model.AvailableDates{}, ErrDatasourceUnavailable
	}
	dates, total, earliest, latest, err := s.runs.DailyBarDateStats(ctx, limit)
	if err != nil {
		return model.AvailableDates{}, err
	}
	reference, err := s.runs.ActiveSecurityCount(ctx)
	if err != nil {
		reference = 0
	}
	return model.AvailableDates{
		Dates: dates, Earliest: earliest, Latest: latest,
		Total: total, ReferenceRows: reference,
	}, nil
}

func (s *DatasourceService) MarketOverview(ctx context.Context, date string) (model.MarketOverview, error) {
	if date == "" {
		latest, err := s.runs.LatestTradingDate(ctx)
		if err != nil {
			return model.MarketOverview{}, err
		}
		date = latest
	}
	bars, err := s.runs.MarketBars(ctx, date)
	if err != nil {
		return model.MarketOverview{}, err
	}
	if len(bars) == 0 {
		return model.MarketOverview{}, sql.ErrNoRows
	}
	limits, err := s.runs.LimitPool(ctx, date)
	if err != nil {
		return model.MarketOverview{}, err
	}
	contractMap, contractErr := s.ContractMap(ctx)
	if contractErr != nil {
		contractMap = map[string]DatasetContract{}
	}
	poolVersion, err := s.DatasetVersion(ctx, "limit_pool", date)
	if err != nil {
		return model.MarketOverview{}, err
	}
	suspended, err := s.runs.Suspensions(ctx, date)
	if err != nil {
		return model.MarketOverview{}, err
	}

	reasons, err := s.runs.LimitReasons(ctx, date)
	if err != nil {
		return model.MarketOverview{}, err
	}

	limitUpCodes := make(map[string]bool, 256)
	limitDownCodes := make(map[string]bool, 64)
	limitStreaks := make(map[string]*int, len(limits))
	limitIndustry := make(map[string]string, len(limits))
	for _, l := range limits {
		limitStreaks[l.Code] = l.ConsecutiveCount
		if l.Industry != "" {
			limitIndustry[l.Code] = l.Industry
		}
		switch l.Status {
		case "limit_up":
			limitUpCodes[l.Code] = true
		case "limit_down":
			limitDownCodes[l.Code] = true
		}
	}
	// Only trust the pool when the day has limit data written by a satisfying
	// schema version (declared by the datasource contract). Older rows or an
	// uncollected day fall back to price inference, and the response says so.
	poolSpec, hasPoolSpec := contractMap["limit_pool"]
	fromPool := len(limits) > 0 && hasPoolSpec && poolVersion.SchemaVersion >= poolSpec.MinSchemaVersion

	overview := model.MarketOverview{
		Date:              date,
		Suspended:         len(suspended),
		SuspendedStocks:   suspended,
		LimitDownFromPool: fromPool,
		UpBuckets:         emptyUpBuckets(),
		DownBuckets:       emptyDownBuckets(),
		LimitUpStocks:     make([]model.LimitStock, 0, 64),
		LimitDownStocks:   make([]model.LimitStock, 0, 16),
	}
	for _, b := range bars {
		switch {
		case b.PctChg > 0:
			overview.Up++
			addUpBucket(overview.UpBuckets, b.PctChg)
		case b.PctChg < 0:
			overview.Down++
			addDownBucket(overview.DownBuckets, b.PctChg)
		default:
			overview.Flat++
		}
		if limitUpCodes[b.Code] {
			overview.LimitUp++
			overview.LimitUpStocks = append(overview.LimitUpStocks, model.LimitStock{
				Code: b.Code, Name: b.Name, Board: b.Board,
				PctChg: b.PctChg, ConsecutiveCount: limitStreaks[b.Code],
				Industry: limitIndustry[b.Code],
				Reason:   reasons[b.Code].Reason, LimitType: reasons[b.Code].LimitType,
			})
		}
		if fromPool {
			if limitDownCodes[b.Code] {
				overview.LimitDown++
				overview.LimitDownStocks = append(overview.LimitDownStocks, model.LimitStock{
					Code: b.Code, Name: b.Name, Board: b.Board,
					PctChg: b.PctChg, ConsecutiveCount: limitStreaks[b.Code],
					Industry: limitIndustry[b.Code],
					Reason:   reasons[b.Code].Reason, LimitType: reasons[b.Code].LimitType,
				})
			}
		} else if isLimitDown(b) {
			overview.LimitDown++
			overview.LimitDownStocks = append(overview.LimitDownStocks, model.LimitStock{
				Code: b.Code, Name: b.Name, Board: b.Board, PctChg: b.PctChg,
			})
		}
	}
	// Strongest first for limit-ups, weakest first for limit-downs; lists are
	// derived from the same bar loop as the counts, so lengths always agree.
	streak := func(v *int) int {
		if v == nil {
			return 0
		}
		return *v
	}
	// 排序口径：涨跌幅档位（北交所 30% > 创业板/科创板 20% > 主板 10%）优先，
	// 同档位（同一板块幅度）内连板数多的在前，最后才比精确涨跌幅——同一档里
	// 10.11% 与 10.06% 的差别不如「几连板」有意义。
	sort.SliceStable(overview.LimitUpStocks, func(i, j int) bool {
		a, b := overview.LimitUpStocks[i], overview.LimitUpStocks[j]
		if ba, bb := limitBand(a.Board), limitBand(b.Board); ba != bb {
			return ba > bb
		}
		if sa, sb := streak(a.ConsecutiveCount), streak(b.ConsecutiveCount); sa != sb {
			return sa > sb
		}
		return a.PctChg > b.PctChg
	})
	sort.SliceStable(overview.LimitDownStocks, func(i, j int) bool {
		a, b := overview.LimitDownStocks[i], overview.LimitDownStocks[j]
		if ba, bb := limitBand(a.Board), limitBand(b.Board); ba != bb {
			return ba > bb
		}
		if sa, sb := streak(a.ConsecutiveCount), streak(b.ConsecutiveCount); sa != sb {
			return sa > sb
		}
		return a.PctChg < b.PctChg
	})
	// Suspended stocks have no bar that day; they count as flat.
	overview.Flat += len(suspended)
	// The "平" bucket (last in the up distribution) mirrors the flat count.
	overview.UpBuckets[len(overview.UpBuckets)-1].Count = overview.Flat
	overview.Coverage = s.marketCoverage(ctx, date, len(bars), len(limits), len(suspended), poolVersion.SchemaVersion, contractMap)
	return overview, nil
}

// marketCoverage reports whether the day's inputs are complete. A day whose
// daily bars were only partially collected (or whose limit pool is still
// missing) produces misleading breadth numbers, so the UI shows this instead
// of silently presenting a subset as the whole market. Thresholds come from
// the datasource dataset contract rather than local constants.
func (s *DatasourceService) marketCoverage(
	ctx context.Context,
	date string,
	bars, poolRows, suspended, poolVersion int,
	contractMap map[string]DatasetContract,
) model.MarketCoverage {
	cov := model.MarketCoverage{
		Bars: bars, LimitPoolRows: poolRows, SuspensionRows: suspended,
	}
	if poolSpec, ok := contractMap["limit_pool"]; ok {
		cov.LimitPoolReady = poolVersion >= poolSpec.MinSchemaVersion
	}
	dailySpec, hasDaily := contractMap["daily_bars"]
	if hasDaily && dailySpec.CoverageOf != "" {
		if ref, err := s.DatasetVersion(ctx, dailySpec.CoverageOf, date); err == nil {
			cov.Expected = ref.Rows
		}
	}
	if cov.Expected > 0 {
		cov.BarsRatio = float64(bars) / float64(cov.Expected)
	}
	if ts, err := s.runs.DailyBarsFetchedAt(ctx, date); err == nil {
		cov.BarsFetchedAt = ts
	}
	if ts, err := s.runs.LimitPoolFetchedAt(ctx, date); err == nil {
		cov.PoolFetchedAt = ts
	}
	if hasDaily {
		floor := effectiveFloor(dailySpec, cov.Expected)
		cov.Complete = cov.Expected > 0 && bars >= floor && cov.LimitPoolReady && poolRows > 0
	}
	return cov
}

// upBucketLabels / downBucketLabels are the distribution bucket labels in
// display order. Buckets are left-closed right-open; the last up bucket is
// open-ended (>10, includes limit-ups), followed by a "平" (flat) bucket.
var upBucketLabels = []string{"0-3", "3-5", "5-7", "7-10", ">10", "平"}

func emptyUpBuckets() []model.MarketBucket {
	out := make([]model.MarketBucket, len(upBucketLabels))
	for i, l := range upBucketLabels {
		out[i] = model.MarketBucket{Label: l}
	}
	return out
}

func emptyDownBuckets() []model.MarketBucket {
	labels := []string{"0-3", "3-5", "5-7", "7-10", ">10"}
	out := make([]model.MarketBucket, len(labels))
	for i, l := range labels {
		out[i] = model.MarketBucket{Label: l}
	}
	return out
}

// bucketIndex maps a positive magnitude to its bucket index for [0,3),[3,5),
// [5,7),[7,10),[10,inf).
func bucketIndex(mag float64) int {
	switch {
	case mag < 3:
		return 0
	case mag < 5:
		return 1
	case mag < 7:
		return 2
	case mag < 10:
		return 3
	default:
		return 4
	}
}

func addUpBucket(buckets []model.MarketBucket, pct float64) {
	buckets[bucketIndex(pct)].Count++
}

func addDownBucket(buckets []model.MarketBucket, pct float64) {
	buckets[bucketIndex(-pct)].Count++
}

// isLimitDown reports whether the bar closed at its limit-down price. The ratio
// is board-aware (BSE 30%, STAR/GEM 20%, main board 10% or 5% for ST). The
// limit price is rounded to the cent like the exchange, so an exact close match
// (within a tiny epsilon) marks a limit-down.
// limitBand is the daily price-limit width of a board in percent. It is the
// coarse "涨跌幅档位" used to order the limit lists: broad boards first, then
// streak length, and only then the exact percentage.
func limitBand(board string) int {
	switch board {
	case "bse":
		return 30
	case "gem", "star":
		return 20
	default:
		return 10
	}
}

func isLimitDown(b repository.MarketBar) bool {
	if b.PreClose <= 0 {
		return false
	}
	ratio := 0.10
	switch b.Board {
	case "bse":
		ratio = 0.30
	case "gem", "star":
		ratio = 0.20
	}
	// Main-board ST stocks now use the same 10% band; the old 5% special case
	// misclassified ordinary -5% moves as limit-downs.
	limitDown := math.Round(b.PreClose*(1-ratio)*100) / 100
	return b.Close <= limitDown+1e-6
}

// BrowseData proxies a read of one canonical dataset. Only read-compatible
// params are forwarded; the response keeps the service contract
// {dataset, rows, total, limit, offset}.
func (s *DatasourceService) BrowseData(ctx context.Context, dataset string, params map[string]string) (json.RawMessage, error) {
	if !s.Enabled() {
		return nil, ErrDatasourceUnavailable
	}
	q := url.Values{}
	for _, key := range []string{"date", "start", "end", "code", "codes", "board", "status", "limit", "offset"} {
		if v := params[key]; v != "" {
			q.Set(key, v)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/datasets/"+dataset+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	raw, status, err := s.doStatus(req)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &DatasourceUpstreamError{Status: status, Body: raw}
	}
	return raw, nil
}

// maxBackfillJobDays caps a single job so a typo cannot enqueue a multi-year
// range. Backfill jobs run asynchronously and are cancellable, so this is a
// safety net rather than a UX limit.
const maxBackfillJobDays = 1095

// dateRange expands [from, to] into inclusive ISO dates for a backfill job.
func dateRange(from, to string) ([]string, error) {
	start, err := time.Parse("2006-01-02", from)
	if err != nil {
		return nil, fmt.Errorf("from must be YYYY-MM-DD")
	}
	end, err := time.Parse("2006-01-02", to)
	if err != nil {
		return nil, fmt.Errorf("to must be YYYY-MM-DD")
	}
	if end.Before(start) {
		return nil, fmt.Errorf("to must not be before from")
	}
	days := make([]string, 0)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006-01-02"))
		if len(days) > maxBackfillJobDays {
			return nil, fmt.Errorf("date range exceeds %d days", maxBackfillJobDays)
		}
	}
	return days, nil
}

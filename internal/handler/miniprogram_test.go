package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/calendar"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func findMiniTestTradingDay(t *testing.T, database *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var table sql.NullString
	if err := database.QueryRowContext(ctx, `SELECT to_regclass('datasource.daily_bars')`).Scan(&table); err != nil {
		t.Skipf("inspect datasource schema: %v", err)
	}
	if !table.Valid {
		t.Skip("datasource schema not initialized")
	}
	start := time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		day := start.AddDate(0, 0, -i).Format("2006-01-02")
		if !calendar.IsTradingDay(day) {
			continue
		}
		var rows int
		if err := database.QueryRowContext(ctx,
			`SELECT count(*) FROM datasource.daily_bars WHERE date = $1`, day,
		).Scan(&rows); err != nil {
			t.Fatalf("check free trading day: %v", err)
		}
		if rows == 0 {
			return day
		}
	}
	t.Skip("no free trading day in test window")
	return ""
}

func miniOverviewContract() []service.DatasetContract {
	return []service.DatasetContract{
		{Name: "securities", Snapshot: true, MinRows: 1, Table: "securities", RowScope: "snapshot_active", HasFetchedAt: true},
		{
			Name: "daily_bars", MinRows: 1, CoverageOf: "securities", CoverageRatio: 0.9,
			Table: "daily_bars", DateCol: "date", RowScope: "date", HasFetchedAt: true,
		},
		{
			Name: "limit_pool", MinRows: 1, Table: "limit_pool", DateCol: "date",
			RowScope: "date", HasFetchedAt: true, MinSchemaVersion: 1,
		},
		{
			Name: "suspension", MinRows: 0, Table: "suspension", DateCol: "date",
			RowScope: "date", HasFetchedAt: true,
		},
	}
}

func newMiniOverviewRouter(t *testing.T, database *sql.DB, dsURL string) (*gin.Engine, *service.UserService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	users := service.NewUserService(database)
	authn := auth.NewCookie(database, []byte("mini-overview-test-secret"))
	strategyRepo := repository.NewStrategyRepository(database)
	metricRepo := repository.NewMetricRepository(database)
	noteRepo := repository.NewNoteRepository(database)
	dsRepo := repository.NewDatasourceRepository(database)
	dsSvc := service.NewDatasourceService(dsURL, dsRepo)
	selectionSvc := service.NewSelectionService(dsSvc, dsRepo, metricRepo)
	backtestSvc := service.NewBacktestService(
		database, repository.NewBacktestRepository(database), strategyRepo, dsRepo, dsSvc, selectionSvc,
	)
	svc := service.New(strategyRepo, metricRepo, noteRepo, dsSvc, selectionSvc, nil, backtestSvc, nil)
	h := New(svc, users)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	return r, users
}

func TestMiniProgramOverviewCompactPayload(t *testing.T) {
	database := openUserTestDB(t)
	ctx := context.Background()
	contract, err := json.Marshal(map[string]any{"datasets": miniOverviewContract()})
	if err != nil {
		t.Fatal(err)
	}
	ds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/contract" {
			_, _ = w.Write(contract)
			return
		}
		http.NotFound(w, r)
	}))
	defer ds.Close()

	router, users := newMiniOverviewRouter(t, database, ds.URL)
	user := createTenantTestUser(t, database, users, "mini_overview")
	token := userTestLogin(t, router, user.Username, "tenant-pass-123")

	// Auth is required; the compact endpoint is a normal logged-in endpoint.
	if w := userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/overview", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated overview status=%d body=%s, want 401", w.Code, w.Body.String())
	}

	date := findMiniTestTradingDay(t, database)
	code := fmt.Sprintf("M%d", time.Now().UnixNano())
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.securities (code, name, board, list_date, is_st, schema_version, fetched_at)
		 VALUES ($1, '小程序测试股', 'main', '2020-01-01', FALSE, 1, $2)`, code, now); err != nil {
		t.Fatalf("insert security fixture: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = database.ExecContext(c, `DELETE FROM datasource.limit_pool WHERE date = $1 AND code = $2`, date, code)
		_, _ = database.ExecContext(c, `DELETE FROM datasource.daily_bars WHERE date = $1 AND code = $2`, date, code)
		_, _ = database.ExecContext(c, `DELETE FROM datasource.securities WHERE code = $1`, code)
	})
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.securities_memberships
		 (code, valid_from, valid_to, name, board, list_date, is_st, schema_version, fetched_at)
		 VALUES ($1, '2020-01-01', NULL, '小程序测试股', 'main', '2020-01-01', FALSE, 1, $2)`,
		code, now); err != nil {
		t.Fatalf("insert membership fixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(),
			`DELETE FROM datasource.securities_memberships WHERE code = $1`, code)
	})
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.daily_bars
		 (date, code, open, high, low, close, pre_close, pct_chg, volume, amount, turnover, schema_version, fetched_at)
		 VALUES ($1, $2, 10, 11, 9.9, 11, 10, 10, 1000, 11000, 1, 1, $3)`,
		date, code, now); err != nil {
		t.Fatalf("insert daily bar fixture: %v", err)
	}
	// The available-dates endpoint reads the maintained dataset_days ledger.
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.dataset_days (dataset, date, status, rows, fetched_at, last_attempt_at)
		 VALUES ('daily_bars', $1, 'success', 1, $2, $2)
		 ON CONFLICT (dataset, date) DO UPDATE
		 SET status = 'success', rows = GREATEST(datasource.dataset_days.rows, 1),
		     fetched_at = EXCLUDED.fetched_at, last_attempt_at = EXCLUDED.last_attempt_at`,
		date, now); err != nil {
		t.Fatalf("insert dataset_days fixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(),
			`DELETE FROM datasource.dataset_days WHERE dataset = 'daily_bars' AND date = $1`, date)
	})
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.limit_pool
		 (date, code, status, limit_price, close, pct, consecutive_count, industry, schema_version, fetched_at)
		 VALUES ($1, $2, 'limit_up', 11, 11, 10, 2, '测试行业', 1, $3)`,
		date, code, now); err != nil {
		t.Fatalf("insert limit pool fixture: %v", err)
	}

	// Create strategy + auto metric on the fixture date for the latest-metrics part.
	w := userTestAdminRequest(t, router, http.MethodPost, "/api/strategies", token, tenantStrategyBody("小程序策略"))
	if w.Code != http.StatusOK {
		t.Fatalf("create strategy status=%d body=%s", w.Code, w.Body.String())
	}
	var st model.Strategy
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	withTenantUserConn(t, database, user.ID, func(ctx context.Context) error {
		_, err := repository.NewMetricRepository(database).UpsertAuto(ctx, &model.StrategyMetric{
			Date: date, StrategyID: st.ID, StrategyName: st.Name,
			TotalPicks: 2, LimitUpCount: 1, FailedLimitCount: 1,
		}, `{"source":"test"}`)
		return err
	})

	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/overview?date="+date, token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Date   string `json:"date"`
		Market struct {
			Date             string  `json:"date"`
			Up               int     `json:"up"`
			LimitUp          int     `json:"limit_up"`
			Suspended        int     `json:"suspended"`
			CoverageComplete bool    `json:"coverage_complete"`
			BarsRatio        float64 `json:"bars_ratio"`
		} `json:"market"`
		MetricsDate string                 `json:"metrics_date"`
		Metrics     []model.StrategyMetric `json:"metrics"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if out.Date != date || out.Market.Date != date || out.Market.Up != 1 || out.Market.LimitUp != 1 {
		t.Fatalf("overview market = %+v (top date %s)", out.Market, out.Date)
	}
	if out.MetricsDate != date || len(out.Metrics) != 1 || out.Metrics[0].StrategyID != st.ID ||
		out.Metrics[0].TotalPicks != 2 || out.Metrics[0].StrategyName != "小程序策略" {
		t.Fatalf("overview metrics = date=%s list=%+v", out.MetricsDate, out.Metrics)
	}
	// The compact payload intentionally omits full stock lists.
	if raw := w.Body.String(); strings.Contains(raw, "limit_up_stocks") || strings.Contains(raw, "suspended_stocks") {
		t.Fatalf("overview leaked heavy stock lists: %s", raw)
	}

	// Guest browse endpoints work without a session and omit personal payloads.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/overview?date="+date, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public overview status=%d body=%s", w.Code, w.Body.String())
	}
	var publicOverview struct {
		Date   string `json:"date"`
		Market struct {
			Up      int `json:"up"`
			LimitUp int `json:"limit_up"`
		} `json:"market"`
		Metrics []any `json:"metrics"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &publicOverview); err != nil {
		t.Fatalf("decode public overview: %v", err)
	}
	if publicOverview.Date != date || publicOverview.Market.Up != 1 || publicOverview.Market.LimitUp != 1 || len(publicOverview.Metrics) != 0 {
		t.Fatalf("public overview = %+v", publicOverview)
	}
	if strings.Contains(w.Body.String(), "metrics_date") {
		t.Fatalf("public overview should not include metrics_date: %s", w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/market?date="+date, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "limit_up_stocks") {
		t.Fatalf("public market status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/stocks/search?date="+date+"&q="+code, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), code) {
		t.Fatalf("public stock search status=%d body=%s", w.Code, w.Body.String())
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/stocks/"+code+"?date="+date, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), code) {
		t.Fatalf("public stock detail status=%d body=%s", w.Code, w.Body.String())
	}

	// Data-backed dates endpoint is public and lists only days with daily bars.
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/dates?limit=500", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public dates status=%d body=%s", w.Code, w.Body.String())
	}
	var datesResp model.AvailableDates
	if err := json.Unmarshal(w.Body.Bytes(), &datesResp); err != nil {
		t.Fatalf("decode public dates: %v", err)
	}
	foundFixture := false
	for _, d := range datesResp.Dates {
		if d.Date == date && d.Bars >= 1 {
			foundFixture = true
			break
		}
	}
	if !foundFixture || datesResp.Latest == "" || datesResp.Total <= 0 {
		t.Fatalf("public dates missing fixture %s: %+v", date, datesResp)
	}
	w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/public/dates?limit=0", "", nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"invalid_params"`) {
		t.Fatalf("invalid dates limit status=%d body=%s", w.Code, w.Body.String())
	}

	// Missing daily bars on an unused valid trading date returns 422 no_data.
	if emptyDate := findEmptyMiniTradingDay(t, database); emptyDate != "" {
		w = userTestAdminRequest(t, router, http.MethodGet, "/api/miniprogram/overview?date="+emptyDate, token, nil)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"code":"no_data"`) {
			t.Fatalf("empty overview status=%d body=%s, want 422 no_data", w.Code, w.Body.String())
		}
	}
}

func findEmptyMiniTradingDay(t *testing.T, database *sql.DB) string {
	t.Helper()
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 365; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		if !calendar.IsTradingDay(day) {
			continue
		}
		var n int
		if err := database.QueryRowContext(context.Background(),
			`SELECT count(*) FROM datasource.daily_bars WHERE date = $1`, day).Scan(&n); err != nil {
			t.Fatalf("check empty date: %v", err)
		}
		if n == 0 {
			return day
		}
	}
	return ""
}

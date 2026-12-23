package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func TestPublicIndicesAPI(t *testing.T) {
	database := openUserTestDB(t)
	ctx := context.Background()
	var reg sql.NullString
	if err := database.QueryRowContext(ctx, `SELECT to_regclass('datasource.indices')`).Scan(&reg); err != nil || !reg.Valid {
		t.Skip("datasource index tables not initialized")
	}
	gin.SetMode(gin.TestMode)
	dsRepo := repository.NewDatasourceRepository(database)
	dsSvc := service.NewDatasourceService("", dsRepo)
	svc := service.New(nil, nil, nil, dsSvc, nil, nil, nil, nil)
	users := service.NewUserService(database)
	h := New(svc, users)
	authn := auth.NewCookie(database, []byte("indices-test-secret"))
	r := gin.New()
	h.RegisterPublic(r, authn)

	date := "2038-01-05"
	now := time.Now().UTC().Format(time.RFC3339)
	cleanup := func() {
		c := context.Background()
		_, _ = database.ExecContext(c, `DELETE FROM datasource.indices WHERE date = $1`, date)
		_, _ = database.ExecContext(c, `DELETE FROM datasource.index_quotes WHERE date = $1`, date)
		_, _ = database.ExecContext(c, `DELETE FROM datasource.index_daily_bars WHERE date = $1 OR date = $2`, date, "2038-01-04")
		_, _ = database.ExecContext(c, `DELETE FROM datasource.index_minute_bars WHERE date = $1`, date)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.indices (date, symbol, name, market, sort_order, schema_version, fetched_at)
		 VALUES ($1, 'sh999901', '测试指数A', 'sh', 10, 1, $2),
		        ($1, 'sh999902', '测试指数B', 'sh', 40, 1, $2)`, date, now); err != nil {
		t.Fatalf("insert indices: %v", err)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.index_quotes
		 (date, symbol, name, price, pre_close, open, high, low, pct_chg, volume, amount, quote_time, schema_version, fetched_at)
		 VALUES ($1, 'sh999901', '测试指数A', 3578.77, 3603.06, 3592.74, 3606.91, 3568.37, -0.67, 37464994500, 562477610000,
		         '2038-01-05T14:50:48+08:00', 1, $2)`, date, now); err != nil {
		t.Fatalf("insert quote: %v", err)
	}
	for _, day := range []string{"2038-01-04", "2038-01-05"} {
		closePrice := 3900.0
		if day == date {
			closePrice = 3931.62
		}
		if _, err := database.ExecContext(ctx,
			`INSERT INTO datasource.index_daily_bars
			 (date, symbol, open, high, low, close, pre_close, pct_chg, volume, amount, schema_version, fetched_at)
			 VALUES ($1, 'sh999902', 3900, 3950, 3890, $2, 3900, 1.0, 1000000, NULL, 1, $3)`,
			day, closePrice, now); err != nil {
			t.Fatalf("insert daily: %v", err)
		}
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO datasource.index_minute_bars
		 (date, ts, symbol, open, high, low, close, volume, amount, schema_version)
		 VALUES ($1, $2, 'sh999901', 3592, 3595, 3590, 3593, 1000, 20000, 1)`,
		date, "2038-01-05 09:31:00+08"); err != nil {
		t.Fatalf("insert minute: %v", err)
	}

	w := userTestAdminRequest(t, r, http.MethodGet, "/api/indices", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list indices status=%d body=%s", w.Code, w.Body.String())
	}
	var list model.IndexList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Indices) != 2 {
		t.Fatalf("indices list = %+v err=%v", list, err)
	}
	if list.Indices[0].Symbol != "sh999901" || list.Indices[0].Price != 3578.77 || list.Indices[0].QuoteTime == "" {
		t.Fatalf("quote index = %+v", list.Indices[0])
	}
	if list.Indices[1].Symbol != "sh999902" || list.Indices[1].Price != 3931.62 || list.Indices[1].Date != date {
		t.Fatalf("daily fallback index = %+v", list.Indices[1])
	}

	w = userTestAdminRequest(t, r, http.MethodGet, "/api/indices/sh999902/bars?period=daily&limit=10", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("daily bars status=%d body=%s", w.Code, w.Body.String())
	}
	var bars struct {
		Symbol string           `json:"symbol"`
		Period string           `json:"period"`
		Bars   []model.IndexBar `json:"bars"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &bars); err != nil || len(bars.Bars) != 2 ||
		bars.Bars[0].Date != "2038-01-04" || bars.Bars[1].Date != date || bars.Bars[0].PreClose == 0 {
		t.Fatalf("daily bars = %+v err=%v", bars, err)
	}
	w = userTestAdminRequest(t, r, http.MethodGet, "/api/indices/sh999901/bars?period=minute&from=2038-01-05&to=2038-01-05", "", nil)
	if w.Code != http.StatusOK || !stringsContains(w.Body.String(), `"ts":"2038-01-05T09:31:00+08:00"`) {
		t.Fatalf("minute bars status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/indices/sh999901/bars?period=week", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid period status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/indices/sz999999/bars?period=daily", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown symbol status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/indices/sh999901/bars?period=daily&from=2038-01-05&to=2038-01-04", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid range status=%d body=%s", w.Code, w.Body.String())
	}
}

func stringsContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

var _ = appdb.QuoteIdent

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/whaeon/record/internal/model"
)

// ListIndices reads the latest index list and joins the latest quote per
// symbol, falling back to the latest daily bar close when no quote exists.
func (r *DatasourceRepository) ListIndices(ctx context.Context) (model.IndexList, error) {
	out := model.IndexList{Indices: []model.IndexSummary{}}
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(date), '') FROM datasource.indices`,
	).Scan(&out.Date); err != nil {
		return out, err
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`WITH idx AS (
		   SELECT symbol, name, market, sort_order
		   FROM datasource.indices
		   WHERE date = (SELECT MAX(date) FROM datasource.indices)
		 ), q AS (
		   SELECT DISTINCT ON (symbol)
		          symbol, date, price, pre_close, open, high, low, pct_chg, volume, amount, quote_time
		   FROM datasource.index_quotes
		   ORDER BY symbol, date DESC, quote_time DESC
		 ), d AS (
		   SELECT DISTINCT ON (symbol)
		          symbol, date, open, high, low, close, pre_close, pct_chg, volume, amount
		   FROM datasource.index_daily_bars
		   ORDER BY symbol, date DESC
		 )
		 SELECT idx.symbol, idx.name, idx.market, idx.sort_order,
		        COALESCE(q.price, d.close, 0),
		        COALESCE(q.pre_close, d.pre_close, 0),
		        COALESCE(q.open, d.open, 0),
		        COALESCE(q.high, d.high, 0),
		        COALESCE(q.low, d.low, 0),
		        COALESCE(q.pct_chg, d.pct_chg, 0),
		        COALESCE(q.volume, d.volume, 0),
		        COALESCE(q.amount, d.amount, 0),
		        COALESCE(q.quote_time, ''),
		        COALESCE(q.date, d.date, '')
		 FROM idx
		 LEFT JOIN q ON q.symbol = idx.symbol
		 LEFT JOIN d ON d.symbol = idx.symbol
		 ORDER BY idx.sort_order ASC, idx.symbol ASC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item model.IndexSummary
		if err := rows.Scan(
			&item.Symbol, &item.Name, &item.Market, &item.SortOrder,
			&item.Price, &item.PreClose, &item.Open, &item.High, &item.Low,
			&item.PctChg, &item.Volume, &item.Amount, &item.QuoteTime, &item.Date,
		); err != nil {
			return out, err
		}
		out.Indices = append(out.Indices, item)
	}
	return out, rows.Err()
}

func (r *DatasourceRepository) IndexSymbolExists(ctx context.Context, symbol string) (bool, error) {
	var exists bool
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM datasource.indices WHERE symbol = $1)`, symbol,
	).Scan(&exists)
	return exists, err
}

// IndexDailyBars returns daily bars in ascending date order, limited to the
// most recent limit rows within [from, to].
func (r *DatasourceRepository) IndexDailyBars(ctx context.Context, symbol, from, to string, limit int) ([]model.IndexBar, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, open, high, low, close, pre_close, pct_chg, volume, amount
		 FROM (
		   SELECT date, open, high, low, close, pre_close, pct_chg, volume, amount
		   FROM datasource.index_daily_bars
		   WHERE symbol = $1
		     AND ($2 = '' OR date >= $2)
		     AND ($3 = '' OR date <= $3)
		   ORDER BY date DESC LIMIT $4
		 ) t ORDER BY date ASC`, symbol, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.IndexBar{}
	for rows.Next() {
		var bar model.IndexBar
		if err := rows.Scan(
			&bar.Date, &bar.Open, &bar.High, &bar.Low, &bar.Close,
			&bar.PreClose, &bar.PctChg, &bar.Volume, &bar.Amount,
		); err != nil {
			return nil, err
		}
		out = append(out, bar)
	}
	return out, rows.Err()
}

// IndexMinuteBars returns 1-minute bars in ascending timestamp order, limited
// to the most recent limit rows within [from, to].
func (r *DatasourceRepository) IndexMinuteBars(ctx context.Context, symbol, from, to string, limit int) ([]model.IndexBar, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, ts, open, high, low, close, volume, amount
		 FROM (
		   SELECT date, ts, open, high, low, close, volume, amount
		   FROM datasource.index_minute_bars
		   WHERE symbol = $1
		     AND ($2 = '' OR date >= $2)
		     AND ($3 = '' OR date <= $3)
		   ORDER BY ts DESC LIMIT $4
		 ) t ORDER BY ts ASC`, symbol, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cst := time.FixedZone("Asia/Shanghai", 8*3600)
	out := []model.IndexBar{}
	for rows.Next() {
		var bar model.IndexBar
		var ts time.Time
		if err := rows.Scan(
			&bar.Date, &ts, &bar.Open, &bar.High, &bar.Low, &bar.Close,
			&bar.Volume, &bar.Amount,
		); err != nil {
			return nil, err
		}
		bar.Ts = ts.In(cst).Format(time.RFC3339)
		out = append(out, bar)
	}
	return out, rows.Err()
}

var ErrIndexNotFound = sql.ErrNoRows

func (r *DatasourceRepository) ValidateIndexPeriod(period string) error {
	if period != "daily" && period != "minute" {
		return fmt.Errorf("period must be daily or minute")
	}
	return nil
}

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/whaeon/record/internal/model"
)

// MigrateStrategyIR backfills the executable IR for strategies and revisions
// created before T-82. It is idempotent: rows that already carry an IR are left
// untouched, so it runs safely at every startup.
func MigrateStrategyIR(ctx context.Context, database *sql.DB, userID int64) error {
	schemaName := SchemaName(userID)
	if err := ValidateSchemaName(schemaName); err != nil {
		return err
	}
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+QuoteIdent(schemaName)); err != nil {
		return err
	}

	compile := func(paramsRaw string) ([]byte, error) {
		var p model.StrategyParams
		if paramsRaw != "" && paramsRaw != "{}" {
			if err := json.Unmarshal([]byte(paramsRaw), &p); err != nil {
				p = model.DefaultStrategyParams()
			}
		} else {
			p = model.DefaultStrategyParams()
		}
		return json.Marshal(model.CompileIR(p))
	}

	rows, err := conn.QueryContext(ctx,
		`SELECT id, params FROM strategies WHERE ir IS NULL OR ir = '' OR ir = '{}'`)
	if err != nil {
		return fmt.Errorf("select strategies: %w", err)
	}
	type item struct {
		id     int64
		params string
	}
	var strategyItems []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.params); err != nil {
			rows.Close()
			return err
		}
		strategyItems = append(strategyItems, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, it := range strategyItems {
		ir, cerr := compile(it.params)
		if cerr != nil {
			return cerr
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE strategies SET ir = $1 WHERE id = $2`, string(ir), it.id); err != nil {
			return err
		}
	}

	revRows, err := conn.QueryContext(ctx,
		`SELECT id, params FROM strategy_revisions WHERE ir IS NULL OR ir = '' OR ir = '{}'`)
	if err != nil {
		return fmt.Errorf("select revisions: %w", err)
	}
	var revItems []item
	for revRows.Next() {
		var it item
		if err := revRows.Scan(&it.id, &it.params); err != nil {
			revRows.Close()
			return err
		}
		revItems = append(revItems, it)
	}
	if err := revRows.Err(); err != nil {
		revRows.Close()
		return err
	}
	revRows.Close()
	for _, it := range revItems {
		ir, cerr := compile(it.params)
		if cerr != nil {
			return cerr
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE strategy_revisions SET ir = $1 WHERE id = $2`, string(ir), it.id); err != nil {
			return err
		}
	}
	return nil
}

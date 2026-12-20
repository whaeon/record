package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/whaeon/record/internal/model"
)

// snapshotIRHash fingerprints a stored IR JSON blob; empty/zero trees return ""
// because they cannot identify a strategy version.
func snapshotIRHash(raw string) string {
	if raw == "" || raw == "{}" {
		return ""
	}
	var ir model.StrategyIR
	if err := json.Unmarshal([]byte(raw), &ir); err != nil {
		return ""
	}
	if ir.Version == 0 && ir.Logic == "" && len(ir.Conditions) == 0 {
		return ""
	}
	return model.IRFingerprint(ir)
}

// MigrateSelectionSnapshots backfills snapshot version metadata for rows
// created before versioned screening snapshots. Existing picks already carry
// their revision and IR; funnel rows (including zero-hit days) gain the same
// metadata when it can be proven from picks/revisions. Rows that remain
// unknown are intentionally left blank so backtests recompute them instead of
// trusting an unverified hit pool.
func MigrateSelectionSnapshots(ctx context.Context, database *sql.DB, userID int64) error {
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

	// Revision IRs let legacy pick rows without their own IR still get a hash.
	revRows, err := conn.QueryContext(ctx,
		`SELECT id, strategy_id, COALESCE(ir, '') FROM strategy_revisions`)
	if err != nil {
		return fmt.Errorf("select revisions for snapshot migration: %w", err)
	}
	revHash := map[int64]string{}
	revsByStrategy := map[int64][]int64{}
	for revRows.Next() {
		var id, strategyID int64
		var raw string
		if err := revRows.Scan(&id, &strategyID, &raw); err != nil {
			revRows.Close()
			return err
		}
		revHash[id] = snapshotIRHash(raw)
		revsByStrategy[strategyID] = append(revsByStrategy[strategyID], id)
	}
	if err := revRows.Err(); err != nil {
		revRows.Close()
		return err
	}
	revRows.Close()
	for strategyID := range revsByStrategy {
		ids := revsByStrategy[strategyID]
		sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	}

	// Backfill selection_picks.ir_hash grouped by (strategy, revision, ir) so
	// a large history costs only a handful of UPDATE statements.
	type pickKey struct {
		strategyID int64
		revisionID int64
		irRaw      string
	}
	pickHashes := map[pickKey]string{}
	pickRows, err := conn.QueryContext(ctx,
		`SELECT strategy_id, strategy_revision_id, COALESCE(ir, '')
		 FROM selection_picks WHERE COALESCE(ir_hash, '') = ''
		 GROUP BY strategy_id, strategy_revision_id, COALESCE(ir, '')`)
	if err != nil {
		return fmt.Errorf("select picks for snapshot migration: %w", err)
	}
	for pickRows.Next() {
		var k pickKey
		if err := pickRows.Scan(&k.strategyID, &k.revisionID, &k.irRaw); err != nil {
			pickRows.Close()
			return err
		}
		hash := snapshotIRHash(k.irRaw)
		if hash == "" && k.revisionID > 0 {
			hash = revHash[k.revisionID]
		}
		if hash != "" {
			pickHashes[k] = hash
		}
	}
	if err := pickRows.Err(); err != nil {
		pickRows.Close()
		return err
	}
	pickRows.Close()
	for k, hash := range pickHashes {
		if _, err := conn.ExecContext(ctx,
			`UPDATE selection_picks SET ir_hash = $1
			 WHERE strategy_id = $2 AND strategy_revision_id = $3
			   AND COALESCE(ir, '') = $4 AND COALESCE(ir_hash, '') = ''`,
			hash, k.strategyID, k.revisionID, k.irRaw); err != nil {
			return fmt.Errorf("backfill pick ir_hash: %w", err)
		}
	}

	// Backfill selection_funnels from the same day's picks, or from a matching
	// revision IR when a legacy pick row has no revision id.
	type funnelRow struct {
		date       string
		strategyID int64
		revisionID int64
		irHash     string
		pickRev    int64
		pickIR     string
	}
	funnelRows, err := conn.QueryContext(ctx,
		`SELECT f.date, f.strategy_id, f.strategy_revision_id, COALESCE(f.ir_hash, ''),
		        COALESCE(p.rev, 0), COALESCE(p.ir, '')
		 FROM selection_funnels f
		 LEFT JOIN LATERAL (
		   SELECT strategy_revision_id AS rev, COALESCE(ir, '') AS ir
		   FROM selection_picks p
		   WHERE p.date = f.date AND p.strategy_id = f.strategy_id
		   ORDER BY strategy_revision_id DESC LIMIT 1
		 ) p ON true
		 WHERE f.strategy_revision_id = 0 OR COALESCE(f.ir_hash, '') = ''`)
	if err != nil {
		return fmt.Errorf("select funnels for snapshot migration: %w", err)
	}
	var funnels []funnelRow
	for funnelRows.Next() {
		var f funnelRow
		if err := funnelRows.Scan(&f.date, &f.strategyID, &f.revisionID, &f.irHash, &f.pickRev, &f.pickIR); err != nil {
			funnelRows.Close()
			return err
		}
		funnels = append(funnels, f)
	}
	if err := funnelRows.Err(); err != nil {
		funnelRows.Close()
		return err
	}
	funnelRows.Close()
	for _, f := range funnels {
		rev := f.revisionID
		if rev == 0 && f.pickRev > 0 {
			rev = f.pickRev
		}
		hash := f.irHash
		if hash == "" && rev > 0 {
			hash = revHash[rev]
		}
		if hash == "" {
			hash = snapshotIRHash(f.pickIR)
		}
		if hash != "" && rev == 0 {
			for _, id := range revsByStrategy[f.strategyID] {
				if revHash[id] == hash {
					rev = id
					break
				}
			}
		}
		if rev == 0 && hash == "" {
			continue // unknown version: leave stale so backtest recomputes
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE selection_funnels SET strategy_revision_id = $1, ir_hash = $2
			 WHERE date = $3 AND strategy_id = $4`,
			rev, hash, f.date, f.strategyID); err != nil {
			return fmt.Errorf("backfill funnel version: %w", err)
		}
	}
	return nil
}

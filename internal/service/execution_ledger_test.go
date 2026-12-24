package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

func TestExecutionFillRecordsActualPriceAndUpdatesLedger(t *testing.T) {
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	username := fmt.Sprintf("exec_ledger_%d", time.Now().UnixNano())
	u, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: username, Password: "exec-pass-123", Name: "Ledger", Role: auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM public.users WHERE id = $1`, u.ID)
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	})
	svc := NewExecutionService(db)
	limit := 10.0
	err = withUserSchemaConn(context.Background(), db, u.ID, func(ctx context.Context) error {
		created, err := svc.Create(ctx, u.ID, ExecutionInput{
			Code: "600000", Name: "浦发银行", Side: "buy", Shares: 100,
			PriceMode: "limit", LimitPrice: &limit, CreatedBy: username,
		})
		if err != nil {
			return err
		}
		actual := 10.5
		got, err := svc.AckFill(ctx, u.ID, created.ID, "filled", "human confirmed", &actual, 100)
		if err != nil {
			return err
		}
		if got.FilledPrice == nil || *got.FilledPrice != 10.5 || got.FilledShares != 100 {
			return fmt.Errorf("filled record = price %v shares %d", got.FilledPrice, got.FilledShares)
		}
		// Duplicate filled ack is idempotent and must not double-apply.
		if _, err := svc.AckFill(ctx, u.ID, created.ID, "filled", "dup", &actual, 100); err != nil {
			return err
		}
		acc, err := svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if len(acc.Positions) != 1 || acc.Positions[0].Shares != 100 || acc.Positions[0].Code != "600000" {
			return fmt.Errorf("positions after buy = %+v", acc.Positions)
		}
		if acc.Positions[0].Available != 0 {
			return fmt.Errorf("T+1 available shares = %d, want 0", acc.Positions[0].Available)
		}
		wantCost := 100*10.5 + 5 + 100*10.5*0.00001
		if math.Abs(acc.Positions[0].Cost-wantCost) > 1e-6 {
			return fmt.Errorf("cost = %v, want %v", acc.Positions[0].Cost, wantCost)
		}
		if math.Abs(acc.Cash-(100000-wantCost)) > 1e-6 {
			return fmt.Errorf("cash = %v, want %v", acc.Cash, 100000-wantCost)
		}
		// Move the recorded fill to an earlier trade date so the lot becomes
		// T+1 sellable, then record an actual sell with a different price/shares.
		conn := appdb.ConnFromContext(ctx)
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE live_trades SET trade_date = '2026-01-02' WHERE intent_id = $1`, created.ID); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := rebuildLiveLedgerTx(ctx, tx, nowISO()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		sellLimit := 11.0
		sell, err := svc.Create(ctx, u.ID, ExecutionInput{
			Code: "600000", Side: "sell", Shares: 40, PriceMode: "limit", LimitPrice: &sellLimit, CreatedBy: username,
		})
		if err != nil {
			return err
		}
		actualSell := 11.2
		if _, err := svc.AckFill(ctx, u.ID, sell.ID, "filled", "sell confirmed", &actualSell, 40); err != nil {
			return err
		}
		acc, err = svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if len(acc.Positions) != 1 || acc.Positions[0].Shares != 60 || acc.Positions[0].Available != 60 {
			return fmt.Errorf("positions after partial sell = %+v", acc.Positions)
		}
		if math.Abs(acc.Positions[0].Realized) < 1e-9 {
			return fmt.Errorf("realized pnl not recorded: %v", acc.Positions[0].Realized)
		}
		if _, err := svc.ResetLiveAccount(ctx, 200000); err != nil {
			return err
		}
		acc, err = svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if acc.Cash != 200000 || len(acc.Positions) != 0 {
			return fmt.Errorf("account after reset = %+v", acc)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("execution ledger flow: %v", err)
	}
}

func TestExecutionConfigUsesSharedBacktestConfigAndValidates(t *testing.T) {
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	username := fmt.Sprintf("exec_cfg_%d", time.Now().UnixNano())
	u, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: username, Password: "exec-pass-123", Name: "Cfg", Role: auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM public.users WHERE id = $1`, u.ID)
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	})
	svc := NewExecutionService(db)
	err = withUserSchemaConn(context.Background(), db, u.ID, func(ctx context.Context) error {
		repo := repository.NewStrategyRepository(db)
		now := nowISO()
		st := &model.Strategy{
			Name: "盘中测试策略", CurrentDetail: "测试", Params: model.DefaultStrategyParams(),
			IR: model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
				{Field: model.FieldIsST, Op: "eq", Value: false},
			}},
			IsActive: true, CreatedAt: now, UpdatedAt: now,
		}
		rev := &model.StrategyRevision{Detail: "测试", Params: st.Params, IR: st.IR, ChangedAt: now}
		if err := repo.Create(ctx, st, rev); err != nil {
			return err
		}
		cfg, err := svc.UpsertConfig(ctx, ExecutionConfigInput{
			StrategyID: st.ID, Enabled: true, PriceMode: "limit",
		})
		if err != nil {
			return err
		}
		if cfg.StrategyName != st.Name || !cfg.Enabled || cfg.PriceMode != "limit" {
			return fmt.Errorf("config row = %+v", cfg)
		}
		var saved model.BacktestConfig
		if err := json.Unmarshal([]byte(cfg.ConfigJSON), &saved); err != nil {
			return err
		}
		if len(saved.Rules) == 0 || saved.Size.InitialCapital <= 0 {
			return fmt.Errorf("default trade config not saved: %+v", saved)
		}
		if _, err := svc.UpsertConfig(ctx, ExecutionConfigInput{
			StrategyID: st.ID, Enabled: true, PriceMode: "invalid",
		}); err == nil {
			return fmt.Errorf("invalid price_mode should be rejected")
		}
		// Toggle disabled without sending config keeps the existing config.
		off, err := svc.UpsertConfig(ctx, ExecutionConfigInput{
			StrategyID: st.ID, Enabled: false, PriceMode: "limit",
		})
		if err != nil {
			return err
		}
		if off.Enabled || len(off.ConfigJSON) == 0 {
			return fmt.Errorf("toggle config = %+v", off)
		}
		list, err := svc.ListConfigs(ctx)
		if err != nil {
			return err
		}
		if len(list) != 1 || list[0].StrategyID != st.ID {
			return fmt.Errorf("config list = %+v", list)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("execution config flow: %v", err)
	}
}

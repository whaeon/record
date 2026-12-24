package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
)

func setupExecutionUser(t *testing.T) (*ExecutionService, *sql.DB, int64, string, func()) {
	t.Helper()
	db := openUserServiceTestDB(t)
	users := NewUserService(db)
	username := fmt.Sprintf("exec_ext_%d", time.Now().UnixNano())
	u, err := users.CreateUser(context.Background(), CreateUserInput{
		Username: username, Password: "exec-pass-123", Name: "Exec", Role: auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM public.users WHERE id = $1`, u.ID)
		schema := appdb.SchemaName(u.ID)
		if appdb.ValidateSchemaName(schema) == nil {
			_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+appdb.QuoteIdent(schema)+` CASCADE`)
		}
	}
	return NewExecutionService(db), db, u.ID, username, cleanup
}

func TestExecutionPartialFillsCorrectionAndT1Reject(t *testing.T) {
	svc, db, userID, username, cleanup := setupExecutionUser(t)
	defer cleanup()
	err := withUserSchemaConn(context.Background(), db, userID, func(ctx context.Context) error {
		limit := 10.0
		in, err := svc.Create(ctx, userID, ExecutionInput{
			Code: "600000", Name: "浦发银行", Side: "buy", Shares: 300,
			PriceMode: "limit", LimitPrice: &limit, CreatedBy: username,
		})
		if err != nil {
			return err
		}
		fee1 := 5.0
		p1 := 10.2
		got, err := svc.AckFillWithFee(ctx, userID, in.ID, "filled", "partial 1", &p1, 100, &fee1)
		if err != nil {
			return fmt.Errorf("partial ack 1: %w", err)
		}
		if got.Status != "filling" || got.FilledShares != 100 || math.Abs(got.FilledFee-5) > 1e-9 {
			return fmt.Errorf("after partial 1: %+v", got)
		}
		acc, err := svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if len(acc.Positions) != 1 || acc.Positions[0].Shares != 100 || math.Abs(acc.Cash-(100000-1025)) > 1e-6 {
			return fmt.Errorf("account after partial 1: %+v", acc)
		}
		fee2 := 6.0
		p2 := 9.8
		got, err = svc.AckFillWithFee(ctx, userID, in.ID, "filled", "partial 2", &p2, 300, &fee2)
		if err != nil {
			return fmt.Errorf("partial ack 2: %w", err)
		}
		if got.Status != "filled" || got.FilledShares != 300 || math.Abs(got.FilledFee-11) > 1e-9 {
			return fmt.Errorf("after partial 2: %+v", got)
		}
		if got.FilledPrice == nil || math.Abs(*got.FilledPrice-9.933) > 0.001 {
			return fmt.Errorf("avg price after partial 2: %v", got.FilledPrice)
		}
		acc, err = svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		wantCost := 1020.0 + 5 + 1960 + 6
		if len(acc.Positions) != 1 || acc.Positions[0].Shares != 300 || math.Abs(acc.Positions[0].Cost-wantCost) > 1e-6 {
			return fmt.Errorf("account after partial 2: cost=%v want=%v pos=%+v", acc.Positions[0].Cost, wantCost, acc.Positions)
		}
		// Duplicate full receipt is idempotent.
		if _, err := svc.AckFillWithFee(ctx, userID, in.ID, "filled", "dup", &p2, 300, &fee2); err != nil {
			return fmt.Errorf("duplicate full ack: %w", err)
		}
		acc2, _ := svc.GetLiveAccount(ctx)
		if math.Abs(acc2.Cash-acc.Cash) > 1e-9 || math.Abs(acc2.Positions[0].Cost-acc.Positions[0].Cost) > 1e-9 {
			return fmt.Errorf("duplicate ack double booked: %+v vs %+v", acc2, acc)
		}
		// T+1: same-day sell must be rejected and leave the ledger untouched.
		sellLimit := 10.5
		sell, err := svc.Create(ctx, userID, ExecutionInput{
			Code: "600000", Side: "sell", Action: "clear", Shares: 100,
			PriceMode: "limit", LimitPrice: &sellLimit, CreatedBy: username,
		})
		if err != nil {
			return err
		}
		sellP := 10.6
		if _, err := svc.AckFillWithFee(ctx, userID, sell.ID, "filled", "same day sell", &sellP, 100, nil); !errors.Is(err, ErrFillRejected) {
			return fmt.Errorf("same-day sell err = %v, want ErrFillRejected", err)
		}
		acc3, _ := svc.GetLiveAccount(ctx)
		if math.Abs(acc3.Cash-acc.Cash) > 1e-6 || acc3.Positions[0].Shares != 300 {
			return fmt.Errorf("rejected sell mutated ledger: %+v", acc3)
		}
		if got, _ := svc.Get(ctx, sell.ID); got.Status != "pending" || got.FilledShares != 0 {
			return fmt.Errorf("rejected sell intent mutated: %+v", got)
		}
		// Corrections replay the ledger and recompute intent aggregates.
		trades, err := svc.ListTrades(ctx, 10, "")
		if err != nil || len(trades) != 2 {
			return fmt.Errorf("trades = %+v err=%v", trades, err)
		}
		// ListTrades is id DESC: trades[1] is the first buy fill, trades[0] second.
		firstID, secondID := trades[1].ID, trades[0].ID
		feeCorr := 4.0
		tr, intent, err := svc.CorrectTrade(ctx, userID, firstID, 10.0, 100, &feeCorr, "fix first fill price")
		if err != nil {
			return fmt.Errorf("correct first: %w", err)
		}
		if tr.Price != 10 || !tr.Corrected {
			return fmt.Errorf("corrected trade = %+v", tr)
		}
		if intent == nil || intent.Status != "filled" || intent.FilledShares != 300 {
			return fmt.Errorf("intent after correction = %+v", intent)
		}
		acc4, _ := svc.GetLiveAccount(ctx)
		wantCost4 := 1000.0 + 4 + 1960 + 6
		if math.Abs(acc4.Positions[0].Cost-wantCost4) > 1e-6 || math.Abs(acc4.Cash-(100000-wantCost4)) > 1e-6 {
			return fmt.Errorf("after correction cost=%v cash=%v want cost=%v", acc4.Positions[0].Cost, acc4.Cash, wantCost4)
		}
		// Void second fill (shares = 0): intent reverts to filling with 100 shares.
		tr2, intent2, err := svc.CorrectTrade(ctx, userID, secondID, 0, 0, nil, "void second fill")
		if err != nil {
			return fmt.Errorf("void second: %w", err)
		}
		if !tr2.Reversed || intent2 == nil || intent2.Status != "filling" || intent2.FilledShares != 100 {
			return fmt.Errorf("after void: trade=%+v intent=%+v", tr2, intent2)
		}
		acc5, _ := svc.GetLiveAccount(ctx)
		if acc5.Positions[0].Shares != 100 || math.Abs(acc5.Positions[0].Cost-1004) > 1e-6 {
			return fmt.Errorf("after void: %+v", acc5.Positions[0])
		}
		return nil
	})
	if err != nil {
		t.Fatalf("execution partial/correction flow: %v", err)
	}
}

func TestExecutionAccountSettingsAndExpiry(t *testing.T) {
	svc, db, userID, username, cleanup := setupExecutionUser(t)
	defer cleanup()
	err := withUserSchemaConn(context.Background(), db, userID, func(ctx context.Context) error {
		// Invalid risk config rejected.
		bad := model.LiveRiskConfig{MaxTotalPct: 2}
		if _, err := svc.UpdateLiveAccountSettings(ctx, &bad, false, nil); err == nil {
			return fmt.Errorf("invalid risk config accepted")
		}
		risk := model.LiveRiskConfig{MaxTotalPct: 0.8, MaxOrderShares: 500, DailyMaxBuyCount: 2}
		fees := model.BacktestFees{} // all zero: actual fee defaults to 0
		acc, err := svc.UpdateLiveAccountSettings(ctx, &risk, true, &fees)
		if err != nil {
			return fmt.Errorf("update settings: %w", err)
		}
		if acc.RiskConfig.MaxTotalPct != 0.8 || acc.FeeConfig == nil {
			return fmt.Errorf("settings not persisted: %+v", acc)
		}
		// Expired manual intent is cancelled with message expired.
		in, err := svc.Create(ctx, userID, ExecutionInput{
			Code: "000001", Name: "平安银行", Side: "buy", Shares: 100, PriceMode: "limit",
			LimitPrice: floatPtr(10), CreatedBy: username,
			ExpiresAt: time.Now().UTC().Add(-time.Second).Format(time.RFC3339),
		})
		if err != nil {
			return err
		}
		n, err := svc.ExpireIntents(ctx, userID)
		if err != nil || n != 1 {
			return fmt.Errorf("expire count=%d err=%v", n, err)
		}
		got, _ := svc.Get(ctx, in.ID)
		if got.Status != "cancelled" || got.Message != "expired" {
			return fmt.Errorf("expired intent = %+v", got)
		}
		if n2, _ := svc.ExpireIntents(ctx, userID); n2 != 0 {
			return fmt.Errorf("expire should be idempotent: %d", n2)
		}
		// Fill computes fee from account fee_config (all zero here).
		fillIn, err := svc.Create(ctx, userID, ExecutionInput{
			Code: "000001", Name: "平安银行", Side: "buy", Shares: 100, PriceMode: "limit",
			LimitPrice: floatPtr(10), CreatedBy: username,
		})
		if err != nil {
			return err
		}
		p := 10.0
		filled, err := svc.AckFillWithFee(ctx, userID, fillIn.ID, "filled", "fill", &p, 100, nil)
		if err != nil {
			return err
		}
		if filled.FilledFee != 0 {
			return fmt.Errorf("fee_config zero rates did not apply: %+v", filled)
		}
		acc2, _ := svc.GetLiveAccount(ctx)
		if len(acc2.Positions) != 1 || math.Abs(acc2.Positions[0].Cost-1000) > 1e-9 {
			return fmt.Errorf("fee-config fill ledger = %+v", acc2)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("settings/expiry flow: %v", err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func TestLiveCashFlowAdjustments(t *testing.T) {
	svc, db, userID, _, cleanup := setupExecutionUser(t)
	defer cleanup()
	err := withUserSchemaConn(context.Background(), db, userID, func(ctx context.Context) error {
		if _, err := svc.AddCashFlow(ctx, 5000, "追加资金"); err != nil {
			return err
		}
		acc, err := svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if math.Abs(acc.Cash-105000) > 1e-6 || math.Abs(acc.CashFlowTotal-5000) > 1e-6 {
			return fmt.Errorf("after deposit: cash=%v flow=%v", acc.Cash, acc.CashFlowTotal)
		}
		if _, err := svc.AddCashFlow(ctx, -200000, "超额出金"); !errors.Is(err, ErrFillRejected) {
			return fmt.Errorf("over-withdraw err = %v, want ErrFillRejected", err)
		}
		acc2, err := svc.GetLiveAccount(ctx)
		if err != nil {
			return err
		}
		if math.Abs(acc2.Cash-105000) > 1e-6 || math.Abs(acc2.CashFlowTotal-5000) > 1e-6 {
			return fmt.Errorf("failed withdrawal mutated ledger: %+v", acc2)
		}
		flows, err := svc.ListCashFlows(ctx, 10)
		if err != nil || len(flows) != 1 {
			return fmt.Errorf("cash flows = %+v err=%v", flows, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cash flow flow: %v", err)
	}
}

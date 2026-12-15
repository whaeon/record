package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestHealLedgerRepairsDatedSourceWithRealPostgres exercises the ledger
// self-heal against a temporary canonical table in the datasource schema. It
// is skipped when no PostgreSQL is reachable.
func TestHealLedgerRepairsDatedSourceWithRealPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("database unavailable: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	table := "test_ledger_" + suffix
	dataset := "test_ledger_" + suffix
	if _, err := db.ExecContext(ctx, `CREATE TABLE datasource.`+table+` (date TEXT NOT NULL, code TEXT NOT NULL)`); err != nil {
		t.Skipf("cannot create temp canonical table: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), `DROP TABLE IF EXISTS datasource.`+table)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM datasource.dataset_days WHERE dataset = $1`, dataset)
	}()
	day := time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -1).Format("2006-01-02")
	if _, err := db.ExecContext(ctx, `INSERT INTO datasource.`+table+` (date, code) VALUES ($1,'000001'),($1,'000002')`, day); err != nil {
		t.Fatalf("insert canonical rows: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO datasource.dataset_days (dataset, date, status, rows, fetched_at, last_attempt_at)
		 VALUES ($1,$2,'failed',0,'','')`, dataset, day); err != nil {
		t.Fatalf("insert failed ledger row: %v", err)
	}
	repo := NewDatasourceRepository(db)
	heal, err := repo.HealLedger(ctx, day, day, "", nil, false, []LedgerSource{
		{Dataset: dataset, Table: table, DateCol: "date"},
	})
	if err != nil {
		t.Fatalf("heal: %v", err)
	}
	if heal.Repaired != 1 {
		t.Fatalf("repaired = %d, want 1", heal.Repaired)
	}
	var status string
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT status, rows FROM datasource.dataset_days WHERE dataset=$1 AND date=$2`, dataset, day).Scan(&status, &rows); err != nil {
		t.Fatalf("read ledger row: %v", err)
	}
	if status != "success" || rows != 2 {
		t.Fatalf("ledger after heal = %s/%d, want success/2", status, rows)
	}
}

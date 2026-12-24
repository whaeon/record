package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/whaeon/record/internal/auth"
	"github.com/whaeon/record/internal/backup"
	"github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/handler"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/service"
)

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = db.DefaultDSN
	}

	defaultUserID, err := parseDefaultUserID()
	if err != nil {
		log.Fatalf("DEFAULT_USER_ID: %v", err)
	}

	password := os.Getenv("INITIAL_PASSWORD")
	if password == "" {
		log.Fatal("INITIAL_PASSWORD is required")
	}
	username := os.Getenv("INITIAL_USERNAME")
	if username == "" {
		username = "admin"
	}

	database, err := db.Open(dsn)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer database.Close()

	if err := db.Bootstrap(context.Background(), database, db.BootstrapOpts{
		UserID:   defaultUserID,
		Username: username,
		Password: password,
	}); err != nil {
		log.Fatalf("bootstrap: %v", err)
	}
	userIDs, err := db.ListUserIDs(context.Background(), database)
	if err != nil {
		log.Fatalf("list users: %v", err)
	}
	for _, uid := range userIDs {
		if err := db.MigrateStrategyIR(context.Background(), database, uid); err != nil {
			log.Printf("strategy IR migration (user %d): %v", uid, err)
		}
		if err := db.MigrateSelectionSnapshots(context.Background(), database, uid); err != nil {
			log.Printf("selection snapshot migration (user %d): %v", uid, err)
		}
	}

	dsRepo := repository.NewDatasourceRepository(database)
	strategyRepo := repository.NewStrategyRepository(database)
	metricRepo := repository.NewMetricRepository(database)
	parserClient := service.NewParserClient(os.Getenv("PARSER_URL"))
	for _, uid := range userIDs {
		if n, err := repairStrategyIR(database, uid, strategyRepo, parserClient); err != nil {
			log.Printf("strategy IR repair (user %d): %v", uid, err)
		} else if n > 0 {
			log.Printf("strategy IR repair (user %d): %d strategies re-parsed from their prose", uid, n)
		}
	}
	datasourceSvc := service.NewDatasourceService(os.Getenv("DATASOURCE_URL"), dsRepo)
	selectionSvc := service.NewSelectionService(datasourceSvc, dsRepo, metricRepo)
	backtestSvc := service.NewBacktestService(
		database, repository.NewBacktestRepository(database), strategyRepo, dsRepo, datasourceSvc, selectionSvc,
	)
	schedulerSvc := service.NewSchedulerService(
		database, datasourceSvc, selectionSvc,
		repository.NewScheduleRepository(database), strategyRepo, defaultUserID,
	)
	schedulerSvc.Start()

	svc := service.New(
		strategyRepo,
		metricRepo,
		repository.NewNoteRepository(database),
		datasourceSvc,
		selectionSvc,
		schedulerSvc,
		backtestSvc,
		parserClient,
	)
	userSvc := service.NewUserService(database)
	versionSvc := service.NewVersionService(database)
	platformAuthSvc := service.NewPlatformAuthService(database, service.NewWechatProviderFromEnv())
	contactSvc := service.NewContactService(database)
	membershipSvc := service.NewMembershipService(database)
	var wechatPayer service.WeChatPayer
	wechatClient, werr := service.NewWeChatPayClientFromEnv()
	if werr != nil {
		log.Printf("wechat pay configuration error: %v (online payment disabled)", werr)
	} else if wechatClient != nil {
		wechatPayer = wechatClient
	}
	paymentSvc := service.NewPaymentService(database, membershipSvc, wechatPayer)
	executionSvc := service.NewExecutionService(database)
	liveEngine := service.NewLiveEngine(database, datasourceSvc, dsRepo, selectionSvc, executionSvc)
	executionSvc.SetLiveEngine(liveEngine)
	liveEngine.Start()
	svc.SetMembership(membershipSvc)
	backtestSvc.SetMembership(membershipSvc)

	backup.Start(dsn)

	secret, err := sessionSecret()
	if err != nil {
		log.Fatalf("SESSION_SECRET: %v", err)
	}
	cookieAuth := auth.NewCookie(database, secret)

	r := gin.Default()
	r.Use(handler.CORSMiddleware(handler.ParseCORSOrigins(os.Getenv("CORS_ALLOWED_ORIGINS"))))
	r.OPTIONS("/*path", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	h := handler.New(svc, userSvc)
	h.SetVersionService(versionSvc)
	h.SetPlatformAuthService(platformAuthSvc)
	h.SetContactService(contactSvc)
	h.SetMembershipService(membershipSvc)
	h.SetPaymentService(paymentSvc)
	h.SetExecutionService(executionSvc)
	h.RegisterPublic(r, cookieAuth)
	h.Register(r, auth.Middleware(cookieAuth), db.WithUserSchema(database))
	if err := r.Run(":8080"); err != nil {
		log.Fatal(err)
	}
}

// repairStrategyIR runs the startup fix for strategies whose IR is only the
// migration default, on a connection scoped to the user's schema (the HTTP
// middleware normally does that per request).
func repairStrategyIR(
	database *sql.DB,
	userID int64,
	strategies *repository.StrategyRepository,
	parser *service.ParserClient,
) (int, error) {
	schema := db.SchemaName(userID)
	if err := db.ValidateSchemaName(schema); err != nil {
		return 0, err
	}
	ctx := context.Background()
	conn, err := database.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SET search_path TO public`)
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, `SET search_path TO `+db.QuoteIdent(schema)); err != nil {
		return 0, err
	}
	return service.RepairDefaultStrategyIR(db.ContextWithConn(ctx, conn), strategies, parser)
}

func parseDefaultUserID() (int64, error) {
	raw := os.Getenv("DEFAULT_USER_ID")
	if raw == "" {
		return 1, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid DEFAULT_USER_ID %q: %w", raw, err)
	}
	if id <= 0 {
		return 0, fmt.Errorf("invalid DEFAULT_USER_ID %q", raw)
	}
	return id, nil
}

func sessionSecret() ([]byte, error) {
	raw := os.Getenv("SESSION_SECRET")
	if raw != "" {
		return []byte(raw), nil
	}
	return auth.RandomSecret()
}

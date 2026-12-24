package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whaeon/record/internal/calendar"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
	"github.com/whaeon/record/internal/trade"
)

// LiveEngineStatus is exposed to the execution page so the user can see
// whether the server-side intraday trigger loop is active and whether market
// data is fresh.
type LiveEngineStatus struct {
	Enabled        bool   `json:"enabled"`
	Running        bool   `json:"running"`
	InSession      bool   `json:"in_session"`
	ForceSession   bool   `json:"force_session"`
	PollSeconds    int    `json:"poll_seconds"`
	ActiveConfigs  int    `json:"active_configs"`
	LastScanAt     string `json:"last_scan_at"`
	LastError      string `json:"last_error"`
	LastMessage    string `json:"last_message"`
	DataStatus     string `json:"data_status"`
	DataAgeSeconds int    `json:"data_age_seconds"`
	DataSource     string `json:"data_source"`
	SnapshotCodes  int    `json:"snapshot_codes"`
	ExpiredLast    int    `json:"expired_last"`
	DryRun         bool   `json:"dry_run"`
}

type liveDataDiag struct {
	Status     string
	AgeSeconds int
	Source     string
	Codes      int
	Error      string
}

// LiveEngine runs server-side intraday strategy triggering for enabled
// strategies. It feeds the current partial day bar into the same trade engine
// as backtests and turns resulting buy/sell plans into execution intents.
type LiveEngine struct {
	db        *sql.DB
	ds        *DatasourceService
	dsRepo    *repository.DatasourceRepository
	selection *SelectionService
	execution *ExecutionService
	enabled   bool
	force     bool
	dryRun    bool
	poll      time.Duration
	startOnce sync.Once
	mu        sync.RWMutex
	status    LiveEngineStatus
	stateMu   sync.Mutex
	baseState map[int64]*liveUserBase
	logDedup  map[string]time.Time
	scanMu    sync.Mutex
}

type liveUserBase struct {
	day      string
	baseSig  string
	baseBars map[string]model.SelectionBar
	datasets []model.DatasetVersion
}

type liveConfigBundle struct {
	row      model.ExecutionConfig
	lp       model.LiveParams
	ir       model.StrategyIR
	cfg      model.BacktestConfig
	prevSeal strategySealRateResult
}

type liveScanShared struct {
	today         string
	prevDate      string
	now           time.Time
	nowHHMM       string
	lpByIdx       map[int64]model.LiveParams
	cash          float64
	cashAvail     float64
	equity        float64
	marketValue   float64
	exposure      float64
	exposureCfg   map[int64]float64
	positions     int
	plannedOpens  int
	held          map[string]bool
	posConfig     map[string]int64
	activeCodes   map[string]bool
	activeIntents []model.ExecutionIntent
	risk          model.LiveRiskConfig
	dailyBuyAmt   float64
	dailyBuyCnt   int
	dailyRealized float64
	consecLosses  int
	// per config daily counts
	opensByCfg         map[int64]int
	activePlannedByCfg map[int64]int
	createdByCfg       map[int64]int
	lastBuyAt          map[string]time.Time
	lastIntentAt       map[string]time.Time
	guardFills         map[int64]int
	guardBroken        map[int64]bool
}

func envFloat(name string, def float64) float64 {
	if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			return v
		}
	}
	return def
}

func liveEnvInt(name string, def int) int {
	if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			return v
		}
	}
	return def
}

func NewLiveEngine(
	database *sql.DB,
	ds *DatasourceService,
	dsRepo *repository.DatasourceRepository,
	selection *SelectionService,
	execution *ExecutionService,
) *LiveEngine {
	enabled := envBool("LIVE_ENGINE_ENABLED", true)
	force := envBool("LIVE_ENGINE_FORCE_SESSION", false)
	dryRun := envBool("LIVE_ENGINE_DRY_RUN", false)
	poll := liveEnvInt("LIVE_ENGINE_POLL_SECONDS", 10)
	if poll <= 0 {
		poll = 10
	}
	return &LiveEngine{
		db: database, ds: ds, dsRepo: dsRepo, selection: selection, execution: execution,
		enabled: enabled, force: force, dryRun: dryRun, poll: time.Duration(poll) * time.Second,
		baseState: map[int64]*liveUserBase{}, logDedup: map[string]time.Time{},
		status: LiveEngineStatus{
			Enabled: enabled, ForceSession: force, DryRun: dryRun, PollSeconds: poll,
			DataStatus: "idle",
		},
	}
}

func (l *LiveEngine) Start() {
	if l == nil || !l.enabled {
		return
	}
	l.startOnce.Do(func() {
		l.mu.Lock()
		l.status.Running = true
		l.mu.Unlock()
		go l.loop()
	})
}

func (l *LiveEngine) loop() {
	ctx := context.Background()
	l.scanAll(ctx)
	ticker := time.NewTicker(l.poll)
	defer ticker.Stop()
	for range ticker.C {
		l.scanAll(ctx)
	}
}

func (l *LiveEngine) Status() LiveEngineStatus {
	if l == nil {
		return LiveEngineStatus{}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	st := l.status
	now := time.Now().In(marketLocation)
	st.InSession = l.force || inLiveSession(now)
	return st
}

func inLiveSession(now time.Time) bool {
	if !calendar.IsTradingDay(now.Format("2006-01-02")) {
		return false
	}
	mins := now.Hour()*60 + now.Minute()
	return (mins >= 9*60+30 && mins < 11*60+30) || (mins >= 13*60 && mins < 15*60)
}

func (l *LiveEngine) setStatus(active int, diag *liveDataDiag, expired int, message, errMsg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.status.ActiveConfigs = active
	l.status.LastMessage = message
	l.status.LastError = errMsg
	l.status.ExpiredLast = expired
	if diag != nil {
		l.status.DataStatus = diag.Status
		l.status.DataAgeSeconds = diag.AgeSeconds
		l.status.DataSource = diag.Source
		l.status.SnapshotCodes = diag.Codes
	}
	if l.enabled {
		l.status.LastScanAt = time.Now().UTC().Format(time.RFC3339)
	}
}

func (l *LiveEngine) activeUserIDs(ctx context.Context) ([]int64, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT id FROM public.users WHERE status = 'active' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (l *LiveEngine) scanAll(ctx context.Context) {
	if l == nil || !l.enabled {
		return
	}
	ids, err := l.activeUserIDs(ctx)
	if err != nil {
		l.setStatus(0, nil, 0, "", err.Error())
		return
	}
	// Expire stale execution intents even outside the trading session.
	expiredTotal := 0
	for _, uid := range ids {
		_ = withUserSchemaConn(ctx, l.db, uid, func(uc context.Context) error {
			n, _ := l.execution.ExpireIntents(uc, uid)
			expiredTotal += n
			return nil
		})
	}
	now := time.Now().In(marketLocation)
	if !l.force && !inLiveSession(now) {
		l.setStatus(0, &liveDataDiag{Status: "outside_session"}, expiredTotal, "非交易时段，等待下次开盘", "")
		return
	}
	activeTotal, createdTotal, message, lastErr := 0, 0, "", ""
	var lastDiag *liveDataDiag
	for _, uid := range ids {
		cfgCount, created, diag, serr := 0, 0, (*liveDataDiag)(nil), error(nil)
		err := withUserSchemaConn(ctx, l.db, uid, func(uc context.Context) error {
			c, n, d, e := l.scanUser(uc, uid)
			cfgCount, created, diag, serr = c, n, d, e
			return nil
		})
		if err != nil {
			serr = err
		}
		activeTotal += cfgCount
		createdTotal += created
		if diag != nil {
			lastDiag = diag
		}
		if serr != nil {
			lastErr = serr.Error()
		} else if created > 0 {
			message = fmt.Sprintf("本轮生成 %d 条执行单", created)
		} else if message == "" && cfgCount > 0 {
			message = "盘中扫描完成，暂无新信号"
		}
	}
	if expiredTotal > 0 {
		prefix := fmt.Sprintf("过期取消 %d 条执行单", expiredTotal)
		if message == "" {
			message = prefix
		} else {
			message = prefix + "；" + message
		}
	}
	_ = createdTotal
	l.setStatus(activeTotal, lastDiag, expiredTotal, message, lastErr)
}

// ScanUserNow runs one live scan for the current user, even outside the
// regular session window. Used by the execution page's manual trigger.
func (l *LiveEngine) ScanUserNow(ctx context.Context, userID int64) (int, error) {
	if l == nil || l.execution == nil {
		return 0, nil
	}
	if _, err := l.execution.ExpireIntents(ctx, userID); err != nil {
		return 0, err
	}
	_, created, _, err := l.scanUser(ctx, userID)
	return created, err
}

func (l *LiveEngine) scanUser(ctx context.Context, userID int64) (int, int, *liveDataDiag, error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	q := userQ(ctx, l.db)
	configs, err := l.execution.ListConfigs(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	bundles, err := l.loadEnabledBundles(ctx, configs)
	if err != nil {
		return 0, 0, nil, err
	}
	if len(bundles) == 0 {
		l.setStatus(0, nil, 0, "没有启用的盘中策略", "")
		return 0, 0, nil, nil
	}
	sort.SliceStable(bundles, func(i, j int) bool {
		if bundles[i].lp.Priority != bundles[j].lp.Priority {
			return bundles[i].lp.Priority > bundles[j].lp.Priority
		}
		return bundles[i].row.ID < bundles[j].row.ID
	})
	now := time.Now().In(marketLocation)
	today := now.Format("2006-01-02")
	prevDate := previousTradingDay(today)
	if prevDate == "" {
		return len(bundles), 0, &liveDataDiag{Status: "no_calendar"}, fmt.Errorf("no previous trading day for %s", today)
	}
	windows, maWindows, eventWindows := liveWindowSets(bundles)
	base, err := l.ensureLiveBase(ctx, userID, today, prevDate, windows, maWindows, eventWindows)
	if err != nil {
		diag := &liveDataDiag{Status: "base_unavailable", Error: err.Error()}
		l.logScan(ctx, q, today, model.LiveScanLog{ConfigID: 0, Outcome: "error", Reason: "base_unavailable", Detail: err.Error()})
		l.setStatus(len(bundles), diag, 0, "盘中基础数据不可用", err.Error())
		return len(bundles), 0, diag, err
	}
	liveBars, diag := l.buildLiveBars(ctx, today, prevDate, base, windows, now)
	if diag.Status != "ok" {
		l.logScan(ctx, q, today, model.LiveScanLog{ConfigID: 0, Outcome: "error", Reason: diag.Status, Detail: diag.Error})
		l.setStatus(len(bundles), &diag, 0, "盘中数据未通过新鲜度/覆盖检查", diag.Error)
		return len(bundles), 0, &diag, fmt.Errorf("live data %s: %s", diag.Status, diag.Error)
	}
	if len(liveBars) == 0 {
		diag.Status = "no_data"
		l.setStatus(len(bundles), &diag, 0, "暂无盘中行情", "")
		return len(bundles), 0, &diag, nil
	}

	shared, err := l.loadScanShared(ctx, q, userID, today, prevDate, now, liveBars, base.baseBars, bundles)
	if err != nil {
		l.setStatus(len(bundles), &diag, 0, "读取实时账本失败", err.Error())
		return len(bundles), 0, &diag, err
	}
	prevBars := make(map[string]model.SelectionBar, len(base.baseBars))
	for code, b := range base.baseBars {
		prevBars[code] = b
	}
	scanStart := now.UTC().Format(time.RFC3339)
	created := l.runBundles(ctx, userID, shared, liveBars, prevBars, prevDate, bundles)
	// ConfirmSeconds: pending signals not observed in this round are stale.
	_, _ = q.ExecContext(ctx,
		`DELETE FROM live_pending_signals WHERE trading_date = $1 AND last_seen_at < $2`, today, scanStart)
	message := "盘中扫描完成，暂无新信号"
	if created > 0 {
		message = fmt.Sprintf("本轮生成 %d 条执行单", created)
	}
	l.setStatus(len(bundles), &diag, 0, message, "")
	return len(bundles), created, &diag, nil
}

func (l *LiveEngine) loadEnabledBundles(ctx context.Context, configs []model.ExecutionConfig) ([]liveConfigBundle, error) {
	q := userQ(ctx, l.db)
	out := make([]liveConfigBundle, 0, len(configs))
	for _, c := range configs {
		if !c.Enabled {
			continue
		}
		var irRaw string
		err := q.QueryRowContext(ctx, `SELECT ir FROM strategies WHERE id = $1`, c.StrategyID).Scan(&irRaw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var ir model.StrategyIR
		if strings.TrimSpace(irRaw) != "" {
			if err := json.Unmarshal([]byte(irRaw), &ir); err != nil {
				log.Printf("live: strategy %d ir decode: %v", c.StrategyID, err)
				continue
			}
		}
		if len(ir.Conditions) == 0 {
			continue
		}
		cfg, err := loadConfigJSON(ctx, q, c.ID)
		if err != nil {
			log.Printf("live: config %d invalid: %v", c.ID, err)
			continue
		}
		lp := normalizeLiveParams(c.LiveParams)
		out = append(out, liveConfigBundle{row: c, lp: lp, ir: ir, cfg: cfg})
	}
	return out, nil
}

func liveWindowSets(bundles []liveConfigBundle) ([]int, []int, []int) {
	windows := map[int]bool{}
	maWindows := map[int]bool{}
	eventWindows := map[int]bool{}
	for _, b := range bundles {
		addWindowSets(windows, maWindows, eventWindows, b.ir.Conditions)
		for _, rule := range b.cfg.Rules {
			addWindowSets(windows, maWindows, eventWindows, rule.Trigger.Conditions)
		}
	}
	return windowListFrom(windows), windowListFrom(maWindows), windowListFrom(eventWindows)
}

func (l *LiveEngine) ensureLiveBase(ctx context.Context, userID int64, today, prevDate string, windows, maWindows, eventWindows []int) (*liveUserBase, error) {
	sig := fmt.Sprintf("%v|%v|%v|%s", windows, maWindows, eventWindows, prevDate)
	l.stateMu.Lock()
	st := l.baseState[userID]
	if st != nil && st.day == today && st.baseSig == sig && st.baseBars != nil {
		l.stateMu.Unlock()
		return st, nil
	}
	l.stateMu.Unlock()

	baseInput, err := l.selection.loadInput(ctx, prevDate, windows, nil, eventWindows)
	if err != nil {
		return nil, err
	}
	baseBars := baseInput.Bars
	if len(maWindows) > 0 {
		ranges := make([]repository.MAWindowRange, 0, len(maWindows))
		for _, w := range maWindows {
			if w < 2 {
				continue
			}
			baseStart := nthTradingDayBack(today, w-1)
			prevStart := nthTradingDayBack(today, w)
			if baseStart == "" || prevStart == "" {
				continue
			}
			ranges = append(ranges, repository.MAWindowRange{
				Window: w, BaseStart: baseStart, PrevStart: prevStart, PrevDate: prevDate,
			})
		}
		if len(ranges) > 0 {
			if snaps, merr := l.dsRepo.MASnapshots(ctx, ranges); merr == nil {
				for w, byCode := range snaps {
					for code, snap := range byCode {
						bar, ok := baseBars[code]
						if !ok {
							continue
						}
						if bar.MAWindows == nil {
							bar.MAWindows = map[int]model.MASnapshot{}
						}
						bar.MAWindows[w] = snap
						baseBars[code] = bar
					}
				}
			}
		}
	}
	// Today's "昨日涨停/昨日连板" comes from yesterday's limit_pool.
	for code, bar := range baseBars {
		bar.PrevLimitUp = false
		bar.PrevConsecutiveCount = nil
		baseBars[code] = bar
	}
	if limits, lerr := l.dsRepo.LimitPool(ctx, prevDate); lerr == nil {
		for _, lp := range limits {
			if lp.Status != "limit_up" {
				continue
			}
			bar, ok := baseBars[lp.Code]
			if !ok {
				continue
			}
			bar.PrevLimitUp = true
			bar.PrevConsecutiveCount = lp.ConsecutiveCount
			baseBars[lp.Code] = bar
		}
	}
	st = &liveUserBase{day: today, baseSig: sig, baseBars: baseBars, datasets: baseInput.Datasets}
	l.stateMu.Lock()
	l.baseState[userID] = st
	l.stateMu.Unlock()
	return st, nil
}

// buildLiveBars merges today's completed minute bars (full aggregate from DB,
// so late bars are never missed) with the datasource's current unclosed
// minute snapshot. It validates snapshot freshness, date and coverage before
// allowing a scan to proceed.
func (l *LiveEngine) buildLiveBars(ctx context.Context, today, prevDate string, base *liveUserBase, windows []int, now time.Time) (map[string]model.SelectionBar, liveDataDiag) {
	diag := liveDataDiag{Status: "ok"}
	completed, _, cerr := l.dsRepo.IntradayDayBars(ctx, today)
	if cerr != nil {
		diag.Status, diag.Error = "db_unavailable", cerr.Error()
		return nil, diag
	}
	agg := make(map[string]model.MinuteBar, len(completed))
	for code, b := range completed {
		agg[code] = b
	}
	snap, serr := l.ds.IntradaySnapshot(ctx)
	if serr != nil || snap == nil {
		diag.Status = "unavailable"
		if serr != nil {
			diag.Error = serr.Error()
		} else {
			diag.Error = "empty snapshot response"
		}
		return nil, diag
	}
	diag.Source = snap.Source
	diag.Codes = snap.Codes
	if diag.Codes == 0 {
		diag.Codes = len(snap.Bars)
	}
	if snap.Date != "" && snap.Date != today {
		diag.Status = "date_mismatch"
		diag.Error = fmt.Sprintf("snapshot date %s != today %s", snap.Date, today)
		return nil, diag
	}
	stamp := snap.LastSuccessAt
	if stamp == "" {
		stamp = snap.AsOf
	}
	if stamp != "" {
		if t, perr := time.Parse(time.RFC3339Nano, stamp); perr == nil {
			age := int(time.Since(t).Seconds())
			if age < 0 {
				age = 0
			}
			diag.AgeSeconds = age
			maxAge := liveEnvInt("LIVE_SNAPSHOT_MAX_AGE_SECONDS", 180)
			if maxAge > 0 && age > maxAge && !l.force {
				diag.Status = "stale"
				diag.Error = fmt.Sprintf("snapshot %d seconds old (max %d)", age, maxAge)
				return nil, diag
			}
		}
	}
	minCoverage := envFloat("LIVE_MIN_SNAPSHOT_COVERAGE", 0.5)
	if minCoverage > 0 && len(base.baseBars) > 0 && diag.Codes > 0 {
		ratio := float64(diag.Codes) / float64(len(base.baseBars))
		if ratio < minCoverage {
			diag.Status = "low_coverage"
			diag.Error = fmt.Sprintf("snapshot codes %d / universe %d = %.2f < %.2f", diag.Codes, len(base.baseBars), ratio, minCoverage)
			return nil, diag
		}
	}
	if stamp == "" && len(snap.Bars) == 0 && len(agg) == 0 {
		diag.Status = "unavailable"
		diag.Error = "snapshot has no timestamp and no bars"
		return nil, diag
	}
	for _, b := range snap.Bars {
		bar := model.MinuteBar{TS: b.TS, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume, Amount: b.Amount}
		mergeOpenMinute(&agg, b.Code, bar)
	}
	bars := make(map[string]model.SelectionBar, len(agg))
	for code, a := range agg {
		baseBar, ok := base.baseBars[code]
		if !ok || baseBar.Close <= 0 || a.Close <= 0 {
			continue
		}
		bar := baseBar
		prevClose := baseBar.Close
		prevStreak := baseBar.ConsecutiveCount
		bar.Open, bar.High, bar.Low, bar.Close = a.Open, a.High, a.Low, a.Close
		bar.PreClose = prevClose
		bar.Volume = a.Volume
		if a.Amount != nil {
			bar.Amount = *a.Amount
		} else {
			bar.Amount = a.Close * a.Volume
		}
		bar.PctChg = (a.Close - prevClose) / prevClose * 100
		bar.OpenPct = (a.Open - prevClose) / prevClose * 100
		bar.HighRatio = a.High / prevClose
		bar.Turnover = nil
		bar.FreeFloatTurnover = nil
		if baseBar.FreeFloatShares > 0 {
			v := a.Volume / float64(baseBar.FreeFloatShares) * 100
			bar.FreeFloatTurnover = &v
			cap := math.Round(float64(baseBar.FreeFloatShares)*a.Close*100) / 100
			bar.FreeFloatMktcap = &cap
		}
		if baseBar.TotalMktcap != nil && prevClose > 0 {
			totalShares := *baseBar.TotalMktcap / prevClose
			if totalShares > 0 {
				cap := math.Round(totalShares*a.Close*100) / 100
				bar.TotalMktcap = &cap
				turn := a.Volume / totalShares * 100
				bar.Turnover = &turn
			}
		}
		up, down, ok := trade.LimitPrices(prevClose, trade.LimitRatioOn(bar.Board, bar.IsST, today))
		if ok {
			bar.OpenLimit = a.Open >= up-trade.AmountEpsilon
			bar.IsLimitUp = a.Close >= up-trade.AmountEpsilon
			bar.IsFailedLimit = a.High >= up-trade.AmountEpsilon && a.Close < up-trade.AmountEpsilon
			_ = down
			if bar.IsLimitUp {
				n := 1
				if prevStreak != nil {
					n = *prevStreak + 1
				}
				bar.ConsecutiveCount = &n
			} else {
				bar.ConsecutiveCount = nil
			}
		}
		bars[code] = bar
	}
	// Refresh legacy range/amplitude windows with today's partial high/low.
	for _, w := range windows {
		if w < 1 {
			continue
		}
		if w == 1 {
			for code, bar := range bars {
				if bar.Low <= 0 || bar.PreClose <= 0 {
					continue
				}
				if bar.WindowRange == nil {
					bar.WindowRange = map[int]float64{}
				}
				if bar.WindowAmplitude == nil {
					bar.WindowAmplitude = map[int]float64{}
				}
				bar.WindowRange[1] = (bar.High - bar.Low) / bar.Low * 100
				bar.WindowAmplitude[1] = (bar.High - bar.Low) / bar.PreClose * 100
				bars[code] = bar
			}
			continue
		}
		start := nthTradingDayBack(today, w-1)
		preDate := nthTradingDayBack(today, w)
		if start == "" || preDate == "" {
			continue
		}
		aggs, aerr := l.dsRepo.WindowAggregates(ctx, start, preDate, prevDate)
		if aerr != nil {
			continue
		}
		for code, agg := range aggs {
			bar, ok := bars[code]
			if !ok || agg.Count != w-1 || agg.Lo <= 0 {
				continue
			}
			hi, lo := agg.Hi, agg.Lo
			if bar.High > hi {
				hi = bar.High
			}
			if bar.Low < lo {
				lo = bar.Low
			}
			if lo <= 0 {
				continue
			}
			if bar.WindowRange == nil {
				bar.WindowRange = map[int]float64{}
			}
			if bar.WindowAmplitude == nil {
				bar.WindowAmplitude = map[int]float64{}
			}
			bar.WindowRange[w] = (hi - lo) / lo * 100
			if agg.PreClose != nil && *agg.PreClose > 0 {
				bar.WindowAmplitude[w] = (hi - lo) / *agg.PreClose * 100
			}
			bars[code] = bar
		}
	}
	return bars, diag
}

// mergeOpenMinute overlays the current unclosed minute bar onto the day's
// completed aggregate (high/low max-min, volume/amount sum, close latest).
func mergeOpenMinute(dst *map[string]model.MinuteBar, code string, b model.MinuteBar) {
	cur, has := (*dst)[code]
	if !has {
		if b.TS != "" {
			(*dst)[code] = b
		}
		return
	}
	if b.High > cur.High {
		cur.High = b.High
	}
	if b.Low < cur.Low {
		cur.Low = b.Low
	}
	if b.TS >= cur.TS {
		cur.Close = b.Close
		cur.TS = b.TS
	}
	cur.Volume += b.Volume
	if b.Amount != nil {
		if cur.Amount == nil {
			v := *b.Amount
			cur.Amount = &v
		} else {
			v := *cur.Amount + *b.Amount
			cur.Amount = &v
		}
	}
	(*dst)[code] = cur
}

func (l *LiveEngine) loadScanShared(
	ctx context.Context, q executionQuerier, userID int64, today, prevDate string, now time.Time,
	liveBars map[string]model.SelectionBar, prevBars map[string]model.SelectionBar, bundles []liveConfigBundle,
) (*liveScanShared, error) {
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	sh := &liveScanShared{
		today: today, now: now, nowHHMM: now.Format("15:04"),
		exposureCfg: map[int64]float64{}, held: map[string]bool{}, posConfig: map[string]int64{},
		activeCodes: map[string]bool{}, opensByCfg: map[int64]int{}, activePlannedByCfg: map[int64]int{}, createdByCfg: map[int64]int{},
		lastBuyAt: map[string]time.Time{}, lastIntentAt: map[string]time.Time{},
		guardFills: map[int64]int{}, guardBroken: map[int64]bool{},
		lpByIdx: map[int64]model.LiveParams{},
	}
	for _, b := range bundles {
		sh.lpByIdx[b.row.ID] = b.lp
	}
	risk, err := loadRiskConfig(ctx, q)
	if err != nil {
		return nil, err
	}
	sh.risk = risk
	if err := q.QueryRowContext(ctx, `SELECT cash FROM live_account WHERE id = 1`).Scan(&sh.cash); err != nil {
		return nil, err
	}
	nowISO := now.UTC().Format(time.RFC3339)

	// Refresh held position prices / previous-day sealed state.
	rows, err := q.QueryContext(ctx,
		`SELECT code, name, board, shares, cost, tranches, entry_date, entry_index, last_add_index,
		        last_price, prev_sealed, lots, entry_cost, realized, config_id
		 FROM live_positions ORDER BY code ASC`)
	if err != nil {
		return nil, err
	}
	type posRow struct {
		code, name, board string
		shares            int64
		cost              float64
		lastPrice         float64
		prevSealed        bool
		configID          int64
		entryIndex        int
	}
	var positions []posRow
	for rows.Next() {
		var p posRow
		var lots, entryDate string
		var tranches, lastAddIndex int
		var entryCost, realized float64
		if err := rows.Scan(&p.code, &p.name, &p.board, &p.shares, &p.cost, &tranches, &entryDate,
			&p.entryIndex, &lastAddIndex, &p.lastPrice, &p.prevSealed, &lots, &entryCost, &realized, &p.configID); err != nil {
			rows.Close()
			return nil, err
		}
		positions = append(positions, p)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range positions {
		price := p.lastPrice
		if bar, ok := liveBars[p.code]; ok && bar.Close > 0 {
			price = bar.Close
			_, _ = q.ExecContext(ctx, `UPDATE live_positions SET last_price = $2, updated_at = $3 WHERE code = $1`, p.code, price, nowISO)
		}
		// PrevSealed for held positions reflects the previous day's close seal.
		sealed := false
		if p.entryIndex < liveTradingDayIndex(today) {
			if bar, ok := prevBars[p.code]; ok {
				up, _, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, prevDate))
				sealed = lok && trade.SealedAtLimit(bar, up)
			}
		}
		if sealed != p.prevSealed {
			_, _ = q.ExecContext(ctx, `UPDATE live_positions SET prev_sealed = $2, updated_at = $3 WHERE code = $1`, p.code, sealed, nowISO)
		}
		sh.held[p.code] = true
		sh.posConfig[p.code] = p.configID
		sh.positions++
		mv := float64(p.shares) * price
		sh.marketValue += mv
		sh.exposure += mv
		if p.configID > 0 {
			sh.exposureCfg[p.configID] += mv
		}
	}
	sh.equity = sh.cash + sh.marketValue

	// Active intent reservations (cash for buys, code exclusivity for all).
	active, aerr := l.execution.Active(ctx)
	if aerr == nil {
		sh.activeIntents = active
		for _, in := range active {
			sh.activeCodes[in.Code] = true
			if in.Side == "buy" {
				price := 0.0
				if in.LimitPrice != nil {
					price = *in.LimitPrice
				} else if bar, ok := liveBars[in.Code]; ok {
					price = bar.Close
				} else if p, ok := sh.posConfig[in.Code]; ok && p > 0 {
					price = 0
				}
				amt := float64(in.Shares) * price
				fee := amt*0.0003 + 5
				if amt <= 0 {
					fee = 0
				}
				sh.exposure += amt
				if in.ConfigID > 0 {
					sh.exposureCfg[in.ConfigID] += amt
				}
				if !sh.held[in.Code] {
					sh.plannedOpens++
					if in.Action == "open" && in.ConfigID > 0 {
						sh.activePlannedByCfg[in.ConfigID]++
					}
				}
				if marketDateOf(in.CreatedAt, now.Location()) == today {
					sh.dailyBuyCnt++
					sh.dailyBuyAmt += amt + fee
					if in.Action == "open" && in.ConfigID > 0 {
						sh.opensByCfg[in.ConfigID]++
					}
				}
			}
		}
	}
	sh.cashAvail = sh.cash
	for _, in := range sh.activeIntents {
		if in.Side == "buy" {
			price := 0.0
			if in.LimitPrice != nil {
				price = *in.LimitPrice
			} else if bar, ok := liveBars[in.Code]; ok {
				price = bar.Close
			}
			amt := float64(in.Shares) * price
			fee := amt*0.0003 + 5
			if amt <= 0 {
				fee = 0
			}
			sh.cashAvail -= amt + fee
		}
	}
	if sh.cashAvail < 0 {
		sh.cashAvail = 0
	}

	// Today's fills for daily risk checks, loss streak, add interval and guard.
	rows, err = q.QueryContext(ctx,
		`SELECT intent_id, code, side, action, shares, price, amount, fee, realized_pnl, config_id, created_at, reversed
		 FROM live_trades WHERE trade_date = $1 ORDER BY id ASC`, today)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var intentID, shares int64
		var code, side, action, createdAt string
		var price, amount, fee, pnl float64
		var cfgID int64
		var reversed bool
		if err := rows.Scan(&intentID, &code, &side, &action, &shares, &price, &amount, &fee, &pnl, &cfgID, &createdAt, &reversed); err != nil {
			rows.Close()
			return nil, err
		}
		if reversed {
			continue
		}
		if side == "buy" {
			sh.dailyBuyCnt++
			sh.dailyBuyAmt += amount + fee
			if t, perr := time.Parse(time.RFC3339, createdAt); perr == nil {
				if prev, ok := sh.lastBuyAt[code]; !ok || t.After(prev) {
					sh.lastBuyAt[code] = t
				}
			}
			if action == "open" && cfgID > 0 {
				sh.opensByCfg[cfgID]++
			}
		}
		sh.dailyRealized += pnl
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Trailing consecutive losses from all realized sell fills.
	rows, err = q.QueryContext(ctx, `SELECT realized_pnl FROM live_trades WHERE reversed = FALSE AND side = 'sell' ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pnl float64
		if err := rows.Scan(&pnl); err != nil {
			rows.Close()
			return nil, err
		}
		if pnl < 0 {
			sh.consecLosses++
		} else {
			break
		}
	}
	rows.Close()

	// Today's live intent counts / last intent timestamps per config+code.
	rows, err = q.QueryContext(ctx,
		`SELECT config_id, code, created_at FROM execution_intents
		 WHERE source = 'live' AND created_at >= $1 ORDER BY id ASC`, today+"T00:00:00Z")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var cfgID int64
		var code, createdAt string
		if err := rows.Scan(&cfgID, &code, &createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		if t, perr := time.Parse(time.RFC3339, createdAt); perr == nil {
			if prev, ok := sh.lastIntentAt[code]; !ok || t.After(prev) {
				sh.lastIntentAt[code] = t
			}
		}
	}
	rows.Close()

	// Guard state derived from today's actual buy fills at limit-up.
	for _, b := range bundles {
		cfgID := b.row.ID
		rows, err := q.QueryContext(ctx,
			`SELECT code, shares, price FROM live_trades WHERE trade_date = $1 AND side = 'buy' AND config_id = $2 AND reversed = FALSE`, today, cfgID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var code string
			var shares int64
			var price float64
			if err := rows.Scan(&code, &shares, &price); err != nil {
				rows.Close()
				return nil, err
			}
			bar, ok := liveBars[code]
			if !ok {
				continue
			}
			up, _, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, today))
			if lok && price >= up-trade.AmountEpsilon {
				sh.guardFills[cfgID]++
				if bar.Low < up-trade.AmountEpsilon || bar.Close < up-trade.AmountEpsilon {
					sh.guardBroken[cfgID] = true
				}
			}
		}
		rows.Close()
		if _, gerr := q.ExecContext(ctx,
			`INSERT INTO live_guard_state (config_id, trading_date, day_board_fills, day_board_broken, updated_at)
			 VALUES ($1,$2,$3,$4,$5)
			 ON CONFLICT (config_id, trading_date) DO UPDATE SET
			   day_board_fills = EXCLUDED.day_board_fills, day_board_broken = EXCLUDED.day_board_broken, updated_at = EXCLUDED.updated_at`,
			cfgID, today, sh.guardFills[cfgID], sh.guardBroken[cfgID], nowISO); gerr != nil {
			log.Printf("live: persist guard state: %v", gerr)
		}
	}
	return sh, nil
}

func marketDateOf(rfc3339 string, loc *time.Location) string {
	if t, err := time.Parse(time.RFC3339, rfc3339); err == nil {
		return t.In(loc).Format("2006-01-02")
	}
	return ""
}

func (l *LiveEngine) runBundles(
	ctx context.Context,
	userID int64,
	sh *liveScanShared,
	liveBars map[string]model.SelectionBar,
	prevBars map[string]model.SelectionBar,
	prevDate string,
	bundles []liveConfigBundle,
) int {
	q := userQ(ctx, l.db)
	created := 0
	emitted := map[string]bool{}
	for _, b := range bundles {
		lp := b.lp
		pool := map[string]bool{}
		for code, bar := range liveBars {
			if !liveParamsAllowBar(lp, bar) {
				continue
			}
			if ok, _ := EvaluateIR(b.ir, bar); ok {
				pool[code] = true
			}
		}
		eng, err := loadLiveEngineState(ctx, q, b.cfg, sh.today)
		if err != nil {
			continue
		}
		eng.MinuteLevel = "daily"
		eng.LiveMinute = sh.nowHHMM
		eng.CloseEvalFrom = lp.CloseEvalFrom
		eng.OpenEvalUntil = lp.OpenEvalUntil
		switch lp.EvalMode {
		case "snapshot":
			eng.LiveNow = true
		case "minute":
			eng.MinuteLevel = "minute"
			eng.MinuteLoader = func(code string) ([]model.MinuteBar, bool) {
				bar, ok := liveBars[code]
				if !ok || bar.Close <= 0 {
					return nil, false
				}
				amt := bar.Amount
				return []model.MinuteBar{{
					TS: sh.nowHHMM, Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close,
					Volume: bar.Volume, Amount: &amt,
				}}, true
			}
		default: // bar
			eng.LiveNow = false
		}
		eng.Date = sh.today
		eng.SetDay(sh.today)
		eng.Cash = sh.cashAvail
		eng.DayBoardFills = sh.guardFills[b.row.ID]
		eng.DayBoardBroken = sh.guardBroken[b.row.ID]
		prevInput := &SelectionInput{Bars: prevBars}
		b.prevSeal = computeStrategySealRate(b.ir, prevInput)
		eng.PrevStrategySealRate = b.prevSeal.Rate
		eng.HasPrevStrategySeal = b.prevSeal.Known
		eng.SetPreviousDayInput(prevBars, prevDate)
		equity := sh.equity
		todayIdx := liveTradingDayIndex(sh.today)
		skips := map[string]int{}
		bump := func(m map[string]int, k string) {
			if k != "" {
				m[k]++
			}
		}
		reasonCount := 0

		// Position actions: clear -> reduce -> add, first matching action only.
		for _, code := range eng.SortedPositions() {
			pos := eng.Positions[code]
			if pos == nil {
				continue
			}
			if sh.activeCodes[code] || emitted[code] {
				l.logSkip(ctx, q, sh.today, b, code, "position", "active_intent", "")
				continue
			}
			bar, ok := liveBars[code]
			if !ok {
				continue
			}
			up, down, lok := trade.LimitPrices(bar.PreClose, trade.LimitRatioOn(bar.Board, bar.IsST, sh.today))
			if !lok {
				continue
			}
			holding := todayIdx - pos.EntryIndex
			if holding < 0 {
				holding = 0
			}
			if b.cfg.Size.MaxHoldingDays > 0 && holding > b.cfg.Size.MaxHoldingDays {
				avail := pos.AvailableShares(sh.today)
				if avail <= 0 {
					l.logSkip(ctx, q, sh.today, b, code, "clear", "t1_locked", "hold_days")
					continue
				}
				price, okp := trade.SellFillAtClose(bar, down)
				if !okp {
					continue
				}
				price = capSignalPrice("sell", price, bar.Close, lp, sh.risk)
				if price <= 0 {
					l.logSkip(ctx, q, sh.today, b, code, "clear", "price_deviation", "max_holding")
					continue
				}
				plan := &trade.Plan{
					Code: code, Name: bar.Name, Board: pos.Board, Action: "clear", Side: "sell",
					Tranche: pos.Tranches, Price: price, Shares: avail,
					RuleID: "max_holding", Reason: "max_holding", Audit: trade.DailyOrderAudit(bar),
				}
				if intent, createdNow, reason := l.createSignal(ctx, q, userID, sh, b, bar, plan, true); createdNow {
					created++
					emitted[code] = true
					sh.activeCodes[code] = true
					_ = intent
				} else if reason != "" {
					l.logSkip(ctx, q, sh.today, b, code, "clear", reason, "max_holding")
				}
				continue
			}
			for _, action := range []string{"clear", "reduce", "add"} {
				if action == "add" && !entryTimingAllowed(lp, sh.risk, sh.nowHHMM) {
					continue
				}
				plan, handled := eng.PlanPositionAction(pos, bar, sh.today, todayIdx, holding, up, down, equity, action, skips, bump)
				if plan != nil && plan.Shares > 0 && plan.Price > 0 {
					if intent, createdNow, reason := l.createSignal(ctx, q, userID, sh, b, bar, plan, false); createdNow {
						created++
						emitted[code] = true
						sh.activeCodes[code] = true
						if plan.Side == "buy" {
							eng.Cash = sh.cashAvail
							equity = sh.equity
						}
						_ = intent
					} else if reason != "" {
						l.logSkip(ctx, q, sh.today, b, code, action, reason, plan.RuleID)
						reasonCount++
					}
				}
				if handled {
					break
				}
			}
		}
		_ = reasonCount

		// Entries from today's live hit pool.
		if len(pool) > 0 {
			cands := eng.EntryCandidates(liveBars, sh.today, skips, pool, bump)
			plannedPositions := sh.activePlannedByCfg[b.row.ID]
			for _, c := range cands {
				code := c.Bar.Code
				if len(eng.Positions)+plannedPositions >= b.cfg.Size.MaxPositions {
					break
				}
				if sh.risk.MaxPositions > 0 && sh.positions+sh.plannedOpens >= sh.risk.MaxPositions {
					l.logSkip(ctx, q, sh.today, b, code, "open", "max_positions", c.RuleID)
					break
				}
				if !entryTimingAllowed(lp, sh.risk, sh.nowHHMM) {
					l.logSkip(ctx, q, sh.today, b, code, "open", "outside_entry_window", c.RuleID)
					break
				}
				if sh.activeCodes[code] || emitted[code] {
					continue
				}
				if _, held := eng.Positions[code]; held {
					continue
				}
				eng.Cash = sh.cashAvail
				shares, amount, fee, skip := eng.BuyShares(sh.equity, c.Limit, c.Size, 0)
				if shares <= 0 {
					l.logSkip(ctx, q, sh.today, b, code, "open", skip, c.RuleID)
					if skip == "no_cash" || skip == "max_total" || skip == "max_position" {
						break
					}
					continue
				}
				plan := &trade.Plan{
					Code: code, Name: c.Bar.Name, Board: c.Bar.Board, Action: "open", Side: "buy",
					Tranche: 1, Price: c.Limit, Shares: shares, Amount: amount, Fee: fee,
					RuleID: c.RuleID, Mode: c.Mode, Reason: "rule:" + c.RuleID + "@" + c.Mode,
					Audit: c.Audit, MinuteIndex: c.MinuteIndex,
				}
				if intent, createdNow, reason := l.createSignal(ctx, q, userID, sh, b, c.Bar, plan, true); createdNow {
					created++
					plannedPositions++
					emitted[code] = true
					sh.activeCodes[code] = true
					sh.plannedOpens++
					eng.Cash = sh.cashAvail
					equity = sh.equity
					_ = intent
				} else if reason != "" {
					l.logSkip(ctx, q, sh.today, b, code, "open", reason, c.RuleID)
					if reason == "no_cash" || reason == "max_total" || reason == "strategy_capital" || reason == "min_cash_reserve" || reason == "daily_max_buy_amount" {
						break
					}
				}
			}
		}
		_ = equity
	}
	return created
}

func liveParamsAllowBar(lp model.LiveParams, bar model.SelectionBar) bool {
	if lp.ExcludeST && bar.IsST {
		return false
	}
	if len(lp.Boards) > 0 {
		ok := false
		for _, b := range lp.Boards {
			if b == bar.Board {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if lp.MinListDays > 0 && bar.ListDays < lp.MinListDays {
		return false
	}
	if lp.MinPrice > 0 && bar.Close < lp.MinPrice {
		return false
	}
	if lp.MaxPrice > 0 && bar.Close > lp.MaxPrice {
		return false
	}
	return true
}

func entryTimingAllowed(lp model.LiveParams, risk model.LiveRiskConfig, hhmm string) bool {
	if lp.NoOpenBefore != "" && hhmm < lp.NoOpenBefore {
		return false
	}
	if lp.NoOpenAfter != "" && hhmm > lp.NoOpenAfter {
		return false
	}
	if risk.NoOpenBefore != "" && hhmm < risk.NoOpenBefore {
		return false
	}
	if risk.NoOpenAfter != "" && hhmm > risk.NoOpenAfter {
		return false
	}
	return true
}

// capSignalPrice applies chase-slippage and account price-deviation guards to
// an already solved plan price. A non-positive return rejects the signal.
func capSignalPrice(side string, price, current float64, lp model.LiveParams, risk model.LiveRiskConfig) float64 {
	if price <= 0 || current <= 0 {
		return 0
	}
	if lp.MaxChaseSlippagePct > 0 {
		pct := lp.MaxChaseSlippagePct / 100
		if side == "buy" && price > current*(1+pct)+1e-9 {
			return 0
		}
		if side == "sell" && price < current*(1-pct)-1e-9 {
			return 0
		}
	}
	if risk.PriceDeviationPct > 0 {
		if math.Abs(price-current)/current*100 > risk.PriceDeviationPct {
			return 0
		}
	}
	return price
}

// adjustBuyPlan applies account-level and strategy-level hard constraints to
// a buy/add plan and returns the allowed shares/amount/fee or a skip reason.
func (l *LiveEngine) adjustBuyPlan(sh *liveScanShared, b liveConfigBundle, plan *trade.Plan, bar model.SelectionBar, eng *trade.Engine) (int64, float64, float64, string) {
	lp := b.lp
	price := plan.Price
	if price <= 0 {
		return 0, 0, 0, "invalid_price"
	}
	if price = capSignalPrice("buy", price, bar.Close, lp, sh.risk); price <= 0 {
		return 0, 0, 0, "price_deviation"
	}
	if lp.EvalMode == "snapshot" || lp.EvalMode == "minute" {
		// Use the accepted price after chase checks for the intent.
		if price != plan.Price {
			plan.Price = price
		}
	}
	// Daily risk guards (realized PnL and trailing losses).
	if sh.risk.DailyMaxLoss > 0 && sh.dailyRealized <= -sh.risk.DailyMaxLoss {
		return 0, 0, 0, "daily_max_loss"
	}
	if sh.risk.MaxConsecutiveLosses > 0 && sh.consecLosses >= sh.risk.MaxConsecutiveLosses {
		return 0, 0, 0, "consecutive_losses"
	}
	if sh.risk.DailyMaxBuyCount > 0 && sh.dailyBuyCnt >= sh.risk.DailyMaxBuyCount {
		return 0, 0, 0, "daily_max_buy_count"
	}
	// Add interval cooldown.
	if plan.Action == "add" && lp.AddMinIntervalMinutes > 0 {
		if last, ok := sh.lastBuyAt[plan.Code]; ok && sh.now.Sub(last) < time.Duration(lp.AddMinIntervalMinutes)*time.Minute {
			return 0, 0, 0, "add_interval"
		}
	}
	shares := plan.Shares
	amount := price * float64(shares)
	fee := eng.BuyFee(amount)
	// Max positions for a new open (account-level).
	if plan.Action == "open" && sh.risk.MaxPositions > 0 && sh.positions+sh.plannedOpens >= sh.risk.MaxPositions {
		return 0, 0, 0, "max_positions"
	}
	// Account total exposure cap.
	equity := sh.equity
	capAmt := 0.0
	if sh.risk.MaxTotalPct > 0 {
		room := equity*sh.risk.MaxTotalPct - sh.exposure
		if room <= 1e-9 {
			return 0, 0, 0, "max_total"
		}
		capAmt = room
	}
	// Strategy capital weight cap.
	weight := lp.CapitalWeight
	if weight <= 0 || weight > 1 {
		weight = 1
	}
	if weight < 1 {
		room := equity*weight - sh.exposureCfg[b.row.ID]
		if room <= 1e-9 {
			return 0, 0, 0, "strategy_capital"
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	// Account per-stock cap (existing position value for add).
	if sh.risk.MaxPositionPct > 0 {
		posVal := 0.0
		if plan.Action == "add" {
			if pos := eng.Positions[plan.Code]; pos != nil {
				posVal = float64(pos.Shares) * price
			}
		}
		room := equity*sh.risk.MaxPositionPct - posVal
		if room <= 1e-9 {
			return 0, 0, 0, "max_position"
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	// Daily buy amount cap.
	if sh.risk.DailyMaxBuyAmount > 0 {
		room := sh.risk.DailyMaxBuyAmount - sh.dailyBuyAmt
		if room <= 1e-9 {
			return 0, 0, 0, "daily_max_buy_amount"
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	// Cash availability (already excludes active buy reservations).
	if sh.cashAvail <= 0 {
		return 0, 0, 0, "no_cash"
	}
	if capAmt <= 0 || sh.cashAvail < capAmt {
		capAmt = sh.cashAvail
	}
	// Minimum cash reserve.
	if sh.risk.MinCashReservePct > 0 {
		reserve := equity * sh.risk.MinCashReservePct
		room := sh.cashAvail - reserve
		if room <= 1e-9 {
			return 0, 0, 0, "min_cash_reserve"
		}
		if capAmt <= 0 || room < capAmt {
			capAmt = room
		}
	}
	if capAmt <= 0 {
		return 0, 0, 0, "max_total"
	}
	// Max order amount / shares.
	if sh.risk.MaxOrderAmount > 0 && capAmt > sh.risk.MaxOrderAmount {
		capAmt = sh.risk.MaxOrderAmount
	}
	maxShares := shares
	if sh.risk.MaxOrderShares > 0 && maxShares > sh.risk.MaxOrderShares {
		maxShares = sh.risk.MaxOrderShares
	}
	if sh.risk.DailyMaxBuyAmount > 0 {
		room := sh.risk.DailyMaxBuyAmount - sh.dailyBuyAmt
		if room < capAmt {
			capAmt = room
		}
	}
	lot := int64(eng.Config.Size.Lot)
	if lot < 1 {
		lot = 100
	}
	byAmt := int64(math.Floor(capAmt/price/float64(lot))) * lot
	if byAmt > maxShares {
		byAmt = maxShares
	}
	// Ensure amount + fee fits cash and daily amount after rounding.
	for byAmt > 0 {
		amt := float64(byAmt) * price
		f := eng.BuyFee(amt)
		if amt+f <= sh.cashAvail+1e-6 && (sh.risk.DailyMaxBuyAmount <= 0 || sh.dailyBuyAmt+amt+f <= sh.risk.DailyMaxBuyAmount+1e-6) {
			break
		}
		byAmt -= lot
	}
	if byAmt <= 0 {
		return 0, 0, 0, "capacity"
	}
	amount = float64(byAmt) * price
	fee = eng.BuyFee(amount)
	plan.Shares = byAmt
	plan.Amount = amount
	plan.Fee = fee
	plan.Price = price
	return byAmt, amount, fee, ""
}

// createSignal runs signal confirmation, dedup/retrigger/cooldown/day limits,
// TTL computation, account risk adjustment and finally inserts the intent.
func (l *LiveEngine) createSignal(
	ctx context.Context, q executionQuerier, userID int64, sh *liveScanShared,
	b liveConfigBundle, bar model.SelectionBar, plan *trade.Plan, isEntry bool,
) (*model.ExecutionIntent, bool, string) {
	lp := b.lp
	eng, err := loadLiveEngineState(ctx, q, b.cfg, sh.today)
	if err != nil {
		return nil, false, "engine_error"
	}
	eng.MinuteLevel = "daily"
	if plan.Side == "buy" {
		if isEntry || plan.Side == "buy" {
			// account caps (also applied when called from entry path)
			shares, amount, fee, skip := l.adjustBuyPlan(sh, b, plan, bar, eng)
			if shares <= 0 {
				return nil, false, skip
			}
			plan.Shares, plan.Amount, plan.Fee = shares, amount, fee
		}
	} else {
		if price := capSignalPrice("sell", plan.Price, bar.Close, lp, sh.risk); price <= 0 {
			return nil, false, "price_deviation"
		} else {
			plan.Price = price
		}
	}
	// Daily opens limit per strategy.
	if plan.Action == "open" && lp.DailyMaxOpens > 0 {
		if sh.opensByCfg[b.row.ID] >= lp.DailyMaxOpens {
			return nil, false, "daily_max_opens"
		}
	}
	// Per-round and per-day signal caps.
	if sh.createdByCfg[b.row.ID] >= lp.MaxSignalsPerRound {
		return nil, false, "max_signals_per_round"
	}
	baseKey := fmt.Sprintf("live:%d:%s:%s:%s:%s", b.row.ID, sh.today, plan.Code, plan.Action, plan.RuleID)
	dayPrefix := fmt.Sprintf("live:%d:%s:", b.row.ID, sh.today)
	// Count today's existing intents for this config.
	var dayCount int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM execution_intents WHERE source = 'live' AND config_id = $1 AND signal_key LIKE $2`,
		b.row.ID, dayPrefix+"%").Scan(&dayCount); err != nil {
		return nil, false, "db_error"
	}
	if lp.MaxSignalsPerDay > 0 && dayCount >= lp.MaxSignalsPerDay {
		return nil, false, "max_signals_per_day"
	}
	// Existing intents for this base signal (first attempt + retries).
	rows, err := q.QueryContext(ctx,
		`SELECT `+executionColumns+` FROM execution_intents
		 WHERE signal_key = $1 OR signal_key LIKE $2 ORDER BY id DESC`,
		baseKey, baseKey+":%")
	if err != nil {
		return nil, false, "db_error"
	}
	var existing []model.ExecutionIntent
	for rows.Next() {
		in, serr := scanExecutionIntent(rows)
		if serr != nil {
			rows.Close()
			return nil, false, "db_error"
		}
		existing = append(existing, *in)
	}
	rows.Close()
	attempt := 1
	if len(existing) > 0 {
		latest := existing[0]
		// Any still-active intent for this signal blocks.
		for _, in := range existing {
			if !isExecutionTerminal(in.Status) {
				return nil, false, "active_intent"
			}
			if in.Status == "filled" {
				return nil, false, "already_filled"
			}
		}
		// Latest is terminal cancelled/skipped/failed. Retrigger only if
		// configured; expired intents additionally require requote_enabled.
		allow := lp.RetriggerCancelled
		if !allow && lp.RequoteEnabled && strings.HasPrefix(latest.Message, "expired") {
			allow = true
		}
		if !allow {
			return nil, false, "duplicate_signal"
		}
		// Cooldown.
		if lp.CooldownSeconds > 0 {
			if t, perr := time.Parse(time.RFC3339, latest.CreatedAt); perr == nil && sh.now.Sub(t) < time.Duration(lp.CooldownSeconds)*time.Second {
				return nil, false, "cooldown"
			}
		}
		// Chase check against the last attempt's price.
		if latest.LimitPrice != nil && *latest.LimitPrice > 0 {
			last := *latest.LimitPrice
			pct := lp.MaxChaseSlippagePct / 100
			if plan.Side == "buy" && plan.Price > last*(1+pct)+1e-9 {
				return nil, false, "chase_limit"
			}
			if plan.Side == "sell" && plan.Price < last*(1-pct)-1e-9 {
				return nil, false, "chase_limit"
			}
		}
		attempt = len(existing) + 1
	}
	// Max triggers per code/day (all signals, not just same rule).
	var codeDayCount int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM execution_intents WHERE source = 'live' AND config_id = $1 AND code = $2 AND signal_key LIKE $3`,
		b.row.ID, plan.Code, dayPrefix+"%").Scan(&codeDayCount); err != nil {
		return nil, false, "db_error"
	}
	if lp.MaxTriggersPerCodePerDay > 0 && codeDayCount >= lp.MaxTriggersPerCodePerDay {
		return nil, false, "max_triggers_per_code"
	}
	// Per-code cooldown across attempts.
	if lp.CooldownSeconds > 0 {
		if last, ok := sh.lastIntentAt[plan.Code]; ok && sh.now.Sub(last) < time.Duration(lp.CooldownSeconds)*time.Second {
			return nil, false, "cooldown"
		}
	}
	signalKey := baseKey
	if attempt > 1 {
		signalKey = fmt.Sprintf("%s:r%d", baseKey, attempt)
	}
	// Signal confirmation: require the same signal to persist N seconds.
	if lp.ConfirmSeconds > 0 {
		nowStr := sh.now.UTC().Format(time.RFC3339)
		var firstSeen string
		perr := q.QueryRowContext(ctx,
			`SELECT first_seen_at FROM live_pending_signals WHERE config_id = $1 AND trading_date = $2 AND signal_key = $3`,
			b.row.ID, sh.today, signalKey).Scan(&firstSeen)
		if errors.Is(perr, sql.ErrNoRows) {
			if _, ierr := q.ExecContext(ctx,
				`INSERT INTO live_pending_signals (config_id, trading_date, signal_key, code, action, first_seen_at, last_seen_at, price)
				 VALUES ($1,$2,$3,$4,$5,$6,$6,$7)
				 ON CONFLICT (config_id, trading_date, signal_key) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at, price = EXCLUDED.price`,
				b.row.ID, sh.today, signalKey, plan.Code, plan.Action, nowStr, plan.Price); ierr != nil {
				return nil, false, "db_error"
			}
			return nil, false, "pending_confirmation"
		}
		if perr != nil {
			return nil, false, "db_error"
		}
		first, ferr := time.Parse(time.RFC3339, firstSeen)
		if ferr != nil || sh.now.Sub(first) < time.Duration(lp.ConfirmSeconds)*time.Second {
			_, _ = q.ExecContext(ctx,
				`UPDATE live_pending_signals SET last_seen_at = $4, price = $5 WHERE config_id = $1 AND trading_date = $2 AND signal_key = $3`,
				b.row.ID, sh.today, signalKey, nowStr, plan.Price)
			return nil, false, "pending_confirmation"
		}
	}
	in := ExecutionInput{
		Code: plan.Code, Name: plan.Name, Side: plan.Side, Action: plan.Action,
		Source: "live", Shares: plan.Shares, PriceMode: b.row.PriceMode,
		StrategyID: b.row.StrategyID, StrategyName: b.row.StrategyName,
		Reason: strings.Replace(plan.Reason, "@daily", "@live", 1), Note: "盘中信号 " + plan.Action,
		ConfigID: b.row.ID, SignalKey: signalKey, CreatedBy: "live",
	}
	if in.Note == "" {
		in.Note = "盘中信号"
	}
	if b.row.PriceMode == "limit" {
		p := plan.Price
		in.LimitPrice = &p
	}
	if lp.OrderTTLSeconds > 0 {
		in.ExpiresAt = sh.now.Add(time.Duration(lp.OrderTTLSeconds) * time.Second).UTC().Format(time.RFC3339)
	}
	if l.dryRun {
		l.logScan(ctx, q, sh.today, model.LiveScanLog{
			ConfigID: b.row.ID, StrategyID: b.row.StrategyID, Code: plan.Code, Action: plan.Action,
			Outcome: "skipped", Reason: "dry_run", Detail: signalKey,
		})
		return nil, false, "dry_run"
	}
	intent, wasCreated, cerr := l.execution.CreateLive(ctx, userID, in)
	if cerr != nil {
		log.Printf("live: create %s intent %s: %v", plan.Action, plan.Code, cerr)
		return nil, false, "create_failed"
	}
	if !wasCreated {
		return nil, false, "duplicate_signal"
	}
	// Remove pending confirmation marker now that it fired.
	if lp.ConfirmSeconds > 0 {
		_, _ = q.ExecContext(ctx,
			`DELETE FROM live_pending_signals WHERE config_id = $1 AND trading_date = $2 AND signal_key = $3`,
			b.row.ID, sh.today, signalKey)
	}
	sh.createdByCfg[b.row.ID]++
	// Update shared scan state so later positions/strategies in this scan see
	// the newly reserved cash, exposure, triggers and timestamps.
	if plan.Side == "buy" {
		sh.cashAvail -= plan.Amount + plan.Fee
		if sh.cashAvail < 0 {
			sh.cashAvail = 0
		}
		sh.equity -= plan.Fee
		sh.exposure += plan.Amount
		sh.exposureCfg[b.row.ID] += plan.Amount
		sh.dailyBuyCnt++
		sh.dailyBuyAmt += plan.Amount + plan.Fee
		if plan.Action == "open" {
			sh.opensByCfg[b.row.ID]++
		}
		sh.lastBuyAt[plan.Code] = sh.now
	} else {
		reduce := plan.Amount
		if reduce > sh.exposure {
			reduce = sh.exposure
		}
		sh.exposure -= reduce
		if sh.exposureCfg[b.row.ID] > reduce {
			sh.exposureCfg[b.row.ID] -= reduce
		} else {
			sh.exposureCfg[b.row.ID] = 0
		}
		sh.equity -= plan.Fee
	}
	sh.lastIntentAt[plan.Code] = sh.now
	sh.activeCodes[plan.Code] = true
	// Log created signal.
	l.logScan(ctx, q, sh.today, model.LiveScanLog{
		ConfigID: b.row.ID, StrategyID: b.row.StrategyID, Code: plan.Code, Action: plan.Action,
		Outcome: "created", Reason: plan.RuleID, Detail: fmt.Sprintf("shares=%d price=%.3f key=%s", plan.Shares, plan.Price, signalKey),
	})
	return intent, true, ""
}

// logScan inserts a scan log with in-memory throttling to avoid bloating the
// table with identical skip reasons each poll cycle.
func (l *LiveEngine) logScan(ctx context.Context, q executionQuerier, tradingDate string, entry model.LiveScanLog) {
	now := time.Now()
	key := fmt.Sprintf("%d|%s|%s|%s|%s|%s", entry.ConfigID, entry.Code, entry.Action, entry.Outcome, entry.Reason, tradingDate)
	l.stateMu.Lock()
	if last, ok := l.logDedup[key]; ok && entry.Outcome == "skipped" && now.Sub(last) < 60*time.Second {
		l.stateMu.Unlock()
		return
	}
	l.logDedup[key] = now
	if len(l.logDedup) > 5000 {
		l.logDedup = map[string]time.Time{}
	}
	l.stateMu.Unlock()
	nowISO := now.UTC().Format(time.RFC3339)
	_, _ = q.ExecContext(ctx,
		`INSERT INTO live_scan_logs (scan_at, trading_date, config_id, strategy_id, code, action, outcome, reason, detail, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$1)`,
		nowISO, tradingDate, entry.ConfigID, entry.StrategyID, entry.Code, entry.Action,
		entry.Outcome, entry.Reason, truncateRunes(entry.Detail, 500))
}

func (l *LiveEngine) logSkip(ctx context.Context, q executionQuerier, tradingDate string, b liveConfigBundle, code, action, reason, detail string) {
	l.logScan(ctx, q, tradingDate, model.LiveScanLog{
		ConfigID: b.row.ID, StrategyID: b.row.StrategyID, Code: code, Action: action,
		Outcome: "skipped", Reason: reason, Detail: detail,
	})
}

// ListScanLogs returns recent live scan logs for the current user.
func (s *ExecutionService) ListScanLogs(ctx context.Context, limit int, date string, configID int64) ([]model.LiveScanLog, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	query := `SELECT id, scan_at, trading_date, config_id, strategy_id, code, action, outcome, reason, detail, created_at
	          FROM live_scan_logs`
	conds := []string{}
	args := []any{}
	next := 1
	if strings.TrimSpace(date) != "" {
		conds = append(conds, fmt.Sprintf("trading_date = $%d", next))
		args = append(args, strings.TrimSpace(date))
		next++
	}
	if configID > 0 {
		conds = append(conds, fmt.Sprintf("config_id = $%d", next))
		args = append(args, configID)
		next++
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY id DESC LIMIT $%d", next)
	args = append(args, limit)
	rows, err := userQ(ctx, s.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.LiveScanLog, 0)
	for rows.Next() {
		var e model.LiveScanLog
		if err := rows.Scan(&e.ID, &e.ScanAt, &e.TradingDate, &e.ConfigID, &e.StrategyID,
			&e.Code, &e.Action, &e.Outcome, &e.Reason, &e.Detail, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

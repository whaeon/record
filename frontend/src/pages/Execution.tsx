import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react"
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Loader2,
  Play,
  RefreshCw,
  Send,
  Wallet,
  XCircle,
} from "lucide-react"
import { toast } from "sonner"
import {
  addLiveCashFlow,
  cancelExecutionIntent,
  correctLiveTrade,
  createExecutionIntent,
  fillExecutionIntent,
  getLiveAccount,
  getLiveEngineStatus,
  listExecutionConfigs,
  listExecutionIntents,
  listLiveScanLogs,
  listLiveTrades,
  resetLiveAccount,
  scanLiveNow,
  updateLiveAccountSettings,
  upsertExecutionConfig,
  type ExecutionConfig,
  type ExecutionIntent,
  type ExecutionPriceMode,
  type ExecutionSide,
  type ExecutionStatus,
  type LiveAccount,
  type LiveEngineStatus,
  type LiveFeeConfig,
  type LiveParams,
  type LiveParamsInput,
  type LiveRiskConfig,
  type LiveScanLog,
  type LiveTrade,
} from "@/api/execution"
import { listBacktests, type BacktestRun } from "@/api/backtests"
import { listStrategies, type Strategy } from "@/api/strategies"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { errorMessage, toastApiError } from "@/lib/notify"

const STATUS_META: Record<ExecutionStatus, { label: string; className: string }> = {
  pending: { label: "待 Agent 接收", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
  received: { label: "已接收", className: "bg-info/10 text-info" },
  filling: { label: "已填单 · 待人工确认", className: "bg-primary/10 text-primary" },
  filled: { label: "已人工确认成交", className: "bg-primary/10 text-primary" },
  skipped: { label: "已跳过", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
  failed: { label: "填单失败", className: "bg-destructive/10 text-destructive" },
  cancelled: { label: "已取消", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
}

const ACTION_LABEL: Record<string, string> = {
  manual: "手动",
  open: "建仓",
  add: "加仓",
  reduce: "减仓",
  clear: "清仓",
}

const SIDE_OPTIONS = [
  { value: "buy", label: "买入" },
  { value: "sell", label: "卖出" },
]

const PRICE_MODE_OPTIONS = [
  { value: "limit", label: "策略限价（填写限价）" },
  { value: "manual", label: "手填价格（Agent 留空）" },
]

function fmtTime(iso: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.replace("T", " ").slice(0, 19)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function pctChange(cur: number, pre: number): string {
  if (!pre) return "—"
  const p = ((cur - pre) / pre) * 100
  return `${p >= 0 ? "+" : ""}${p.toFixed(2)}%`
}

const DEFAULT_LIVE_PARAMS: LiveParams = {
  eval_mode: "snapshot",
  no_open_before: "09:30",
  no_open_after: "14:57",
  open_eval_until: "09:35",
  close_eval_from: "14:57",
  confirm_seconds: 0,
  max_signals_per_round: 20,
  max_signals_per_day: 50,
  max_triggers_per_code_per_day: 1,
  cooldown_seconds: 0,
  retrigger_cancelled: false,
  order_ttl_seconds: 0,
  requote_enabled: false,
  max_chase_slippage_pct: 1,
  daily_max_opens: 0,
  add_min_interval_minutes: 0,
  capital_weight: 1,
  priority: 0,
  boards: [],
  exclude_st: false,
  min_list_days: 0,
  max_price: 0,
  min_price: 0,
}

const DEFAULT_RISK: LiveRiskConfig = {
  max_total_pct: 0,
  max_position_pct: 0,
  max_positions: 0,
  min_cash_reserve_pct: 0,
  daily_max_buy_amount: 0,
  daily_max_buy_count: 0,
  daily_max_loss: 0,
  max_consecutive_losses: 0,
  max_order_amount: 0,
  max_order_shares: 0,
  price_deviation_pct: 0,
  no_open_before: "",
  no_open_after: "",
}

const DEFAULT_FEES: LiveFeeConfig = {
  commission_rate: 0.00025,
  min_commission: 5,
  stamp_rate: 0.0005,
  transfer_rate: 0.00001,
  slippage: 0,
}

const EVAL_MODE_OPTIONS = [
  { value: "snapshot", label: "当前快照价（默认，推荐）" },
  { value: "minute", label: "当前分钟撮合（含日内触价）" },
  { value: "bar", label: "当日部分日线（日内价格求解）" },
]

const BOARD_OPTIONS = [
  { value: "main", label: "主板" },
  { value: "gem", label: "创业板" },
  { value: "star", label: "科创板" },
  { value: "bse", label: "北交所" },
]

function isActive(status: ExecutionStatus): boolean {
  return status === "pending" || status === "received" || status === "filling"
}

function StatusBadge({ status }: { status: ExecutionStatus }) {
  const meta = STATUS_META[status] ?? STATUS_META.pending
  return (
    <span className={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${meta.className}`}>
      {meta.label}
    </span>
  )
}

function SideBadge({ side, action }: { side: ExecutionSide; action: string }) {
  return (
    <span
      className={[
        "inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-semibold",
        side === "buy" ? "bg-destructive/10 text-destructive" : "bg-info/10 text-info",
      ].join(" ")}
    >
      {side === "buy" ? "买入" : "卖出"}
      {action && action !== "manual" ? ` · ${ACTION_LABEL[action] ?? action}` : ""}
    </span>
  )
}

function priceText(intent: ExecutionIntent): string {
  if (intent.price_mode === "limit" && intent.limit_price != null) {
    return `限价 ${intent.limit_price}`
  }
  return "价格手填"
}

export default function ExecutionPage() {
  const [items, setItems] = useState<ExecutionIntent[]>([])
  const [agentOnline, setAgentOnline] = useState(0)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [loadError, setLoadError] = useState("")
  const [cancelling, setCancelling] = useState<number | null>(null)

  const [configs, setConfigs] = useState<ExecutionConfig[]>([])
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [backtests, setBacktests] = useState<BacktestRun[]>([])
  const [liveStatus, setLiveStatus] = useState<LiveEngineStatus | null>(null)
  const [account, setAccount] = useState<LiveAccount | null>(null)
  const [scanning, setScanning] = useState(false)
  const [notifyOn, setNotifyOn] = useState(false)
  const lastLogIdRef = useRef(0)
  const notifyRef = useRef(false)

  const [strategyId, setStrategyId] = useState("")
  const [runId, setRunId] = useState("")
  const [configPriceMode, setConfigPriceMode] = useState<ExecutionPriceMode>("limit")
  const [configEnabled, setConfigEnabled] = useState(true)
  const [savingConfig, setSavingConfig] = useState(false)
  const [lpForm, setLpForm] = useState<LiveParams>({ ...DEFAULT_LIVE_PARAMS, boards: [] })
  const [configJson, setConfigJson] = useState("")

  const [trades, setTrades] = useState<LiveTrade[]>([])
  const [logs, setLogs] = useState<LiveScanLog[]>([])
  const [correctingId, setCorrectingId] = useState<number | null>(null)
  const [correctPrice, setCorrectPrice] = useState("")
  const [correctShares, setCorrectShares] = useState("")
  const [correctFee, setCorrectFee] = useState("")
  const [correctReason, setCorrectReason] = useState("")
  const [correctBusy, setCorrectBusy] = useState(false)

  const [riskForm, setRiskForm] = useState<LiveRiskConfig>({ ...DEFAULT_RISK })
  const [feeEnabled, setFeeEnabled] = useState(false)
  const [feeForm, setFeeForm] = useState<LiveFeeConfig>({ ...DEFAULT_FEES })
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [savingSettings, setSavingSettings] = useState(false)
  const [cashAmount, setCashAmount] = useState("")
  const [cashNote, setCashNote] = useState("")
  const [addingCash, setAddingCash] = useState(false)

  const [initialCapital, setInitialCapital] = useState("100000")
  const [resetting, setResetting] = useState(false)

  const [recordingId, setRecordingId] = useState<number | null>(null)
  const [recordPrice, setRecordPrice] = useState("")
  const [recordShares, setRecordShares] = useState("")
  const [recordFee, setRecordFee] = useState("")
  const [recordBusy, setRecordBusy] = useState(false)

  const [code, setCode] = useState("")
  const [name, setName] = useState("")
  const [side, setSide] = useState<ExecutionSide>("buy")
  const [shares, setShares] = useState("100")
  const [priceMode, setPriceMode] = useState<ExecutionPriceMode>("limit")
  const [limitPrice, setLimitPrice] = useState("")
  const [reason, setReason] = useState("")
  const [note, setNote] = useState("")
  const [formError, setFormError] = useState("")
  const [submitting, setSubmitting] = useState(false)

  const load = useCallback(async (quiet = false) => {
    if (!quiet) setRefreshing(true)
    try {
      const res = await listExecutionIntents({ limit: 100 })
      setItems(res.items)
      setAgentOnline(res.agent_online)
      setLoadError("")
    } catch (err) {
      setLoadError(errorMessage(err, "加载执行队列失败"))
      if (!quiet) toastApiError(err, "加载执行队列失败")
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
    const [cfgRes, accRes, statusRes, stratRes, btRes, tradesRes, logsRes] = await Promise.allSettled([
      listExecutionConfigs(),
      getLiveAccount(),
      getLiveEngineStatus(),
      listStrategies(),
      listBacktests(50),
      listLiveTrades({ limit: 50 }),
      listLiveScanLogs({ limit: 40 }),
    ])
    if (cfgRes.status === "fulfilled") setConfigs(cfgRes.value)
    if (accRes.status === "fulfilled") {
      const acc = accRes.value
      setAccount(acc)
      setInitialCapital((prev) =>
        prev === "100000" || prev === "" ? String(Math.round(acc.initial_capital)) : prev,
      )
    }
    if (statusRes.status === "fulfilled") setLiveStatus(statusRes.value)
    if (stratRes.status === "fulfilled") {
      const list = stratRes.value
      setStrategies(list)
      setStrategyId((prev) => prev || (list[0] ? String(list[0].id) : ""))
    }
    if (btRes.status === "fulfilled") setBacktests(btRes.value)
    if (tradesRes.status === "fulfilled") setTrades(tradesRes.value)
    if (logsRes.status === "fulfilled") {
      const list = logsRes.value
      setLogs(list)
      const prevMax = lastLogIdRef.current
      const maxId = list.reduce((m, row) => Math.max(m, row.id), 0)
      if (prevMax > 0) {
        const fresh = list
          .filter((row) => row.id > prevMax && (row.outcome === "created" || row.outcome === "error"))
          .slice()
          .reverse()
        for (const row of fresh) {
          const text =
            row.outcome === "created"
              ? `盘中信号：${row.code || "策略"} ${row.action || ""}（${row.reason}）`
              : `盘中扫描异常：${row.reason}${row.detail ? ` ${row.detail}` : ""}`
          if (row.outcome === "error") toast.error(text)
          else toast.success(text)
          if (notifyRef.current && "Notification" in window && window.Notification.permission === "granted") {
            try {
              new window.Notification(row.outcome === "created" ? "观澜盘中信号" : "观澜扫描异常", { body: text })
            } catch {
              /* ignore notification failures */
            }
          }
        }
      }
      lastLogIdRef.current = Math.max(prevMax, maxId)
    }
  }, [])

  function enableNotifications() {
    if (!("Notification" in window)) {
      toast.error("当前浏览器不支持桌面通知")
      return
    }
    void window.Notification.requestPermission().then((perm) => {
      if (perm === "granted") {
        notifyRef.current = true
        setNotifyOn(true)
        toast.success("已开启桌面通知：新信号/扫描异常会提醒")
      } else {
        toast.error("浏览器未授予通知权限")
      }
    })
  }

  useEffect(() => {
    void load(true)
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load(true)
    }, 4000)
    return () => window.clearInterval(timer)
  }, [load])

  const activeCount = useMemo(() => items.filter((it) => isActive(it.status)).length, [items])
  const strategyOptions = useMemo(
    () => strategies.map((s) => ({ value: String(s.id), label: `${s.name}${s.is_active ? "" : "（停用）"}` })),
    [strategies],
  )
  const runOptions = useMemo(() => {
    const list = backtests.filter((r) => !strategyId || String(r.strategy_id) === strategyId)
    return [
      { value: "", label: "默认交易规则（建仓/加仓/清仓示例）" },
      ...list.map((r) => ({
        value: String(r.id),
        label: `#${r.id} ${r.strategy_name} ${r.from}~${r.to}${r.status === "success" ? "" : `（${r.status}）`}`,
      })),
    ]
  }, [backtests, strategyId])

  const equity = useMemo(() => {
    if (!account) return 0
    return account.cash + account.positions.reduce((sum, p) => sum + p.shares * p.last_price, 0)
  }, [account])

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setFormError("")
    const cleanCode = code.trim()
    if (!/^\d{6}$/.test(cleanCode)) {
      setFormError("股票代码必须是 6 位数字")
      return
    }
    const shareCount = Number(shares)
    if (!Number.isInteger(shareCount) || shareCount <= 0) {
      setFormError("数量必须是正整数")
      return
    }
    const price = limitPrice.trim() === "" ? undefined : Number(limitPrice)
    if (priceMode === "limit" && (price == null || !Number.isFinite(price) || price <= 0)) {
      setFormError("限价模式下必须填写大于 0 的限价")
      return
    }
    setSubmitting(true)
    try {
      const created = await createExecutionIntent({
        code: cleanCode,
        name: name.trim(),
        side,
        shares: shareCount,
        price_mode: priceMode,
        limit_price: priceMode === "limit" ? price : undefined,
        reason: reason.trim(),
        note: note.trim(),
      })
      setItems((prev) => [created, ...prev])
      setLimitPrice("")
      setReason("")
      setNote("")
      setFormError("")
      toast.success(agentOnline > 0 ? "已派发给本地 Agent" : "已加入执行队列，Agent 连接后自动补发")
    } catch (err) {
      setFormError(errorMessage(err, "提交执行单失败"))
      toastApiError(err, "提交执行单失败")
    } finally {
      setSubmitting(false)
    }
  }

  async function onCancel(intent: ExecutionIntent) {
    setCancelling(intent.id)
    try {
      const updated = await cancelExecutionIntent(intent.id)
      setItems((prev) => prev.map((it) => (it.id === updated.id ? updated : it)))
      toast.success("已取消")
    } catch (err) {
      toastApiError(err, "取消失败")
    } finally {
      setCancelling(null)
    }
  }

  function startRecord(intent: ExecutionIntent) {
    setRecordingId(intent.id)
    setRecordPrice(intent.limit_price != null ? String(intent.limit_price) : "")
    setRecordShares(String(intent.shares))
    setRecordFee(intent.filled_fee ? String(intent.filled_fee) : "")
  }

  async function onRecordFill(intent: ExecutionIntent) {
    const price = Number(recordPrice)
    const filledShares = Number(recordShares)
    if (!Number.isFinite(price) || price <= 0) {
      toast.error("填写大于 0 的实际成交价")
      return
    }
    if (!Number.isInteger(filledShares) || filledShares <= 0) {
      toast.error("填写正整数实际成交数量")
      return
    }
    const fee = recordFee.trim() === "" ? undefined : Number(recordFee)
    if (fee != null && (!Number.isFinite(fee) || fee < 0)) {
      toast.error("实际费用必须是非负数")
      return
    }
    setRecordBusy(true)
    try {
      const updated = await fillExecutionIntent(intent.id, price, filledShares, fee)
      setItems((prev) => prev.map((it) => (it.id === updated.id ? updated : it)))
      setRecordingId(null)
      toast.success("已记录实际成交并更新实时账本")
      void load(true)
    } catch (err) {
      toastApiError(err, "记录成交失败")
    } finally {
      setRecordBusy(false)
    }
  }

  async function onSaveConfig(e: FormEvent) {
    e.preventDefault()
    const sid = Number(strategyId)
    if (!Number.isInteger(sid) || sid <= 0) {
      toast.error("请选择策略")
      return
    }
    const rid = runId ? Number(runId) : 0
    let parsedConfig: unknown = undefined
    if (configJson.trim() !== "") {
      try {
        parsedConfig = JSON.parse(configJson)
      } catch {
        toast.error("高级交易规则 JSON 格式不正确")
        return
      }
    }
    setSavingConfig(true)
    try {
      await upsertExecutionConfig({
        strategy_id: sid,
        enabled: configEnabled,
        price_mode: configPriceMode,
        backtest_run_id: parsedConfig == null && rid > 0 ? rid : undefined,
        config: parsedConfig,
        live_params: lpForm,
      })
      toast.success(configEnabled ? "盘中策略已启用" : "盘中策略已保存（停用）")
      void load(true)
    } catch (err) {
      toastApiError(err, "保存盘中策略失败")
    } finally {
      setSavingConfig(false)
    }
  }

  async function onToggleConfig(cfg: ExecutionConfig) {
    try {
      await upsertExecutionConfig({
        strategy_id: cfg.strategy_id,
        enabled: !cfg.enabled,
        price_mode: cfg.price_mode,
      })
      void load(true)
    } catch (err) {
      toastApiError(err, "切换盘中策略失败")
    }
  }

  function onEditConfig(cfg: ExecutionConfig) {
    setStrategyId(String(cfg.strategy_id))
    setRunId(cfg.backtest_run_id > 0 ? String(cfg.backtest_run_id) : "")
    setConfigPriceMode(cfg.price_mode)
    setConfigEnabled(cfg.enabled)
    setConfigJson(cfg.config || "")
    setLpForm({ ...DEFAULT_LIVE_PARAMS, ...cfg.live_params, boards: cfg.live_params?.boards ?? [] })
    toast.success(`已载入策略「${cfg.strategy_name || cfg.strategy_id}」配置`)
  }

  function patchLp(patch: LiveParamsInput) {
    setLpForm((prev) => ({ ...prev, ...patch }))
  }

  function toggleLpBoard(board: string, checked: boolean) {
    setLpForm((prev) => {
      const cur = new Set(prev.boards ?? [])
      if (checked) cur.add(board)
      else cur.delete(board)
      return { ...prev, boards: Array.from(cur) }
    })
  }

  function openSettings() {
    if (account) {
      setRiskForm({ ...DEFAULT_RISK, ...account.risk_config })
      setFeeEnabled(!!account.fee_config)
      setFeeForm({ ...DEFAULT_FEES, ...(account.fee_config ?? {}) })
    }
    setSettingsOpen(true)
  }

  async function onSaveSettings(e: FormEvent) {
    e.preventDefault()
    setSavingSettings(true)
    try {
      const acc = await updateLiveAccountSettings({
        risk_config: riskForm,
        fee_config: feeEnabled ? feeForm : null,
      })
      setAccount(acc)
      toast.success("账户风控/费率设置已保存")
      setSettingsOpen(false)
      void load(true)
    } catch (err) {
      toastApiError(err, "保存账户设置失败")
    } finally {
      setSavingSettings(false)
    }
  }

  function startCorrect(t: LiveTrade) {
    setCorrectingId(t.id)
    setCorrectPrice(String(t.price))
    setCorrectShares(String(t.shares))
    setCorrectFee(String(t.fee))
    setCorrectReason("")
  }

  async function onCorrectTrade(t: LiveTrade) {
    const price = Number(correctPrice)
    const shares = Number(correctShares)
    const fee = correctFee.trim() === "" ? undefined : Number(correctFee)
    if (!Number.isInteger(shares) || shares < 0) {
      toast.error("更正数量必须是非负整数（0 表示冲正作废）")
      return
    }
    if (shares > 0 && (!Number.isFinite(price) || price <= 0)) {
      toast.error("更正价格必须大于 0")
      return
    }
    if (fee != null && (!Number.isFinite(fee) || fee < 0)) {
      toast.error("更正费用必须是非负数")
      return
    }
    if (!window.confirm("更正会按全部成交流水重放实时账本，确认提交？")) return
    setCorrectBusy(true)
    try {
      await correctLiveTrade(t.id, {
        price: shares === 0 ? 0 : price,
        shares,
        fee,
        reason: correctReason.trim(),
      })
      toast.success("成交记录已更正，账本已重算")
      setCorrectingId(null)
      void load(true)
    } catch (err) {
      toastApiError(err, "更正成交失败")
    } finally {
      setCorrectBusy(false)
    }
  }

  async function onAddCashFlow() {
    const amount = Number(cashAmount)
    if (!Number.isFinite(amount) || amount === 0) {
      toast.error("资金调整金额必须是非零数字（正数入金，负数出金）")
      return
    }
    setAddingCash(true)
    try {
      await addLiveCashFlow(amount, cashNote.trim())
      toast.success("资金调整已记录并重算账本")
      setCashAmount("")
      setCashNote("")
      void load(true)
    } catch (err) {
      toastApiError(err, "资金调整失败")
    } finally {
      setAddingCash(false)
    }
  }

  async function onScanNow() {
    setScanning(true)
    try {
      const res = await scanLiveNow()
      toast.success(`扫描完成，新生成 ${res.created} 条执行单`)
      void load(true)
    } catch (err) {
      toastApiError(err, "立即扫描失败")
    } finally {
      setScanning(false)
    }
  }

  async function onResetAccount() {
    const value = Number(initialCapital)
    if (!Number.isFinite(value) || value <= 0) {
      toast.error("初始资金必须大于 0")
      return
    }
    if (!window.confirm(`重置实时账本为初始资金 ${value}，并清空全部实时持仓？`)) return
    setResetting(true)
    try {
      const acc = await resetLiveAccount(value)
      setAccount(acc)
      toast.success("实时账本已重置")
    } catch (err) {
      toastApiError(err, "重置实时账本失败")
    } finally {
      setResetting(false)
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto max-md:gap-3">
      <PageHeader
        icon={Send}
        title="执行队列"
        description="回测与实时共用同一套买卖引擎；服务端通过长连接主动派发执行单，只填单，最终提交由人工确认。"
        actions={
          <Button type="button" variant="outline" size="sm" disabled={refreshing} onClick={() => void load()}>
            <RefreshCw className={refreshing ? "animate-spin" : ""} />
            刷新
          </Button>
        }
      />

      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span
          className={[
            "inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 font-medium",
            agentOnline > 0 ? "bg-info/10 text-info" : "bg-[var(--ui-surface-subtle)] text-muted-foreground",
          ].join(" ")}
        >
          <span
            className={[
              "size-1.5 rounded-full",
              agentOnline > 0 ? "bg-info" : "bg-muted-foreground/50",
            ].join(" ")}
          />
          {agentOnline > 0 ? `本地 Agent 已连接（${agentOnline}）` : "本地 Agent 未连接"}
        </span>
        <span className={liveStatus?.in_session ? "text-primary" : ""}>
          盘中引擎 {liveStatus?.enabled ? (liveStatus.in_session ? "交易时段运行中" : "等待交易时段") : "已关闭"}
          {liveStatus?.active_configs ? ` · ${liveStatus.active_configs} 个启用策略` : ""}
        </span>
        {liveStatus?.last_scan_at ? <span>上次扫描 {fmtTime(liveStatus.last_scan_at)}</span> : null}
        {liveStatus?.data_status ? (
          <span className={liveStatus.data_status === "ok" ? "text-primary" : "text-destructive"}>
            数据 {liveStatus.data_status}
            {liveStatus.data_age_seconds ? ` · ${liveStatus.data_age_seconds}s` : ""}
            {liveStatus.data_source ? ` · ${liveStatus.data_source}` : ""}
            {liveStatus.snapshot_codes ? ` · ${liveStatus.snapshot_codes} 只` : ""}
          </span>
        ) : null}
        {liveStatus?.expired_last ? <span>过期取消 {liveStatus.expired_last}</span> : null}
        {liveStatus?.last_message ? <span>{liveStatus.last_message}</span> : null}
        {liveStatus?.last_error ? <span className="text-destructive">{liveStatus.last_error}</span> : null}
        <span>进行中 {activeCount} 单</span>
        {notifyOn ? (
          <span className="text-primary">桌面通知已开启</span>
        ) : (
          <button
            type="button"
            className="rounded-full border border-border px-2 py-0.5 text-[11px] text-muted-foreground transition-colors hover:text-foreground"
            onClick={enableNotifications}
          >
            开启桌面通知
          </button>
        )}
        {agentOnline === 0 ? (
          <span className="inline-flex items-center gap-1 text-muted-foreground">
            <AlertTriangle className="size-3.5" />
            未连接时新单会保留，Agent 启动后按快照补发
          </span>
        ) : null}
      </div>

      <div className="grid gap-4 xl:grid-cols-2">
        <Card size="sm">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Activity className="size-4" />
              盘中策略（共用买卖引擎）
            </CardTitle>
            <CardDescription>
              选择策略和一套回测交易规则；启用后服务端在交易时段用当前盘中数据（不含未来数据）扫描，产生信号直接进入下方执行队列。
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3">
            <form onSubmit={onSaveConfig} className="grid gap-3">
              <div className="grid grid-cols-2 gap-3">
                <div className="grid gap-1.5">
                  <Label>策略</Label>
                  <Select value={strategyId} onChange={setStrategyId} options={strategyOptions} />
                </div>
                <div className="grid gap-1.5">
                  <Label>执行价格方式</Label>
                  <Select
                    value={configPriceMode}
                    onChange={(v) => setConfigPriceMode(v as ExecutionPriceMode)}
                    options={PRICE_MODE_OPTIONS}
                  />
                </div>
              </div>
              <div className="grid gap-1.5">
                <Label>交易规则来源（复用回测配置）</Label>
                <Select value={runId} onChange={setRunId} options={runOptions} />
              </div>

              <details className="rounded-lg border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-2" open>
                <summary className="cursor-pointer select-none text-xs font-medium text-foreground">
                  盘中触发参数 / 过滤
                </summary>
                <div className="mt-3 grid gap-3">
                  <div className="grid grid-cols-2 gap-3">
                    <div className="grid gap-1.5">
                      <Label>评估模式</Label>
                      <Select
                        value={lpForm.eval_mode}
                        onChange={(v) => patchLp({ eval_mode: v as LiveParams["eval_mode"] })}
                        options={EVAL_MODE_OPTIONS}
                      />
                    </div>
                    <div className="grid gap-1.5">
                      <Label>优先级（大者先扫描）</Label>
                      <Input
                        type="number"
                        step={1}
                        value={lpForm.priority}
                        onChange={(e) => patchLp({ priority: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                  </div>
                  <div className="grid grid-cols-2 gap-3">
                    <div className="grid gap-1.5">
                      <Label>开仓起始时间</Label>
                      <Input
                        type="time"
                        value={lpForm.no_open_before}
                        onChange={(e) => patchLp({ no_open_before: e.target.value })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1.5">
                      <Label>开仓截止时间</Label>
                      <Input
                        type="time"
                        value={lpForm.no_open_after}
                        onChange={(e) => patchLp({ no_open_after: e.target.value })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1.5">
                      <Label>At=open 规则截止</Label>
                      <Input
                        type="time"
                        value={lpForm.open_eval_until}
                        onChange={(e) => patchLp({ open_eval_until: e.target.value })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1.5">
                      <Label>At=close 规则起始</Label>
                      <Input
                        type="time"
                        value={lpForm.close_eval_from}
                        onChange={(e) => patchLp({ close_eval_from: e.target.value })}
                        className="h-8"
                      />
                    </div>
                  </div>
                  <div className="grid grid-cols-3 gap-2.5">
                    <div className="grid gap-1">
                      <Label className="text-[11px]">确认秒数</Label>
                      <Input
                        type="number"
                        min={0}
                        step={1}
                        value={lpForm.confirm_seconds}
                        onChange={(e) => patchLp({ confirm_seconds: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">每轮最大信号</Label>
                      <Input
                        type="number"
                        min={1}
                        step={1}
                        value={lpForm.max_signals_per_round}
                        onChange={(e) => patchLp({ max_signals_per_round: Number(e.target.value) || 1 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">每日最大信号</Label>
                      <Input
                        type="number"
                        min={1}
                        step={1}
                        value={lpForm.max_signals_per_day}
                        onChange={(e) => patchLp({ max_signals_per_day: Number(e.target.value) || 1 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">单股每日最多次数</Label>
                      <Input
                        type="number"
                        min={1}
                        step={1}
                        value={lpForm.max_triggers_per_code_per_day}
                        onChange={(e) => patchLp({ max_triggers_per_code_per_day: Number(e.target.value) || 1 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">冷却秒数</Label>
                      <Input
                        type="number"
                        min={0}
                        step={1}
                        value={lpForm.cooldown_seconds}
                        onChange={(e) => patchLp({ cooldown_seconds: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">限价单有效期(秒)</Label>
                      <Input
                        type="number"
                        min={0}
                        step={10}
                        value={lpForm.order_ttl_seconds}
                        onChange={(e) => patchLp({ order_ttl_seconds: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">最大追价滑点 %</Label>
                      <Input
                        type="number"
                        min={0}
                        step={0.1}
                        value={lpForm.max_chase_slippage_pct}
                        onChange={(e) => patchLp({ max_chase_slippage_pct: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">每日最大开仓</Label>
                      <Input
                        type="number"
                        min={0}
                        step={1}
                        value={lpForm.daily_max_opens}
                        onChange={(e) => patchLp({ daily_max_opens: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">加仓最小间隔(分)</Label>
                      <Input
                        type="number"
                        min={0}
                        step={1}
                        value={lpForm.add_min_interval_minutes}
                        onChange={(e) => patchLp({ add_min_interval_minutes: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">策略资金权重 (0-1]</Label>
                      <Input
                        type="number"
                        min={0.01}
                        max={1}
                        step={0.05}
                        value={lpForm.capital_weight}
                        onChange={(e) => patchLp({ capital_weight: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">最小上市天数</Label>
                      <Input
                        type="number"
                        min={0}
                        step={1}
                        value={lpForm.min_list_days}
                        onChange={(e) => patchLp({ min_list_days: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">最高价过滤</Label>
                      <Input
                        type="number"
                        min={0}
                        step={0.01}
                        value={lpForm.max_price}
                        onChange={(e) => patchLp({ max_price: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                    <div className="grid gap-1">
                      <Label className="text-[11px]">最低价过滤</Label>
                      <Input
                        type="number"
                        min={0}
                        step={0.01}
                        value={lpForm.min_price}
                        onChange={(e) => patchLp({ min_price: Number(e.target.value) || 0 })}
                        className="h-8"
                      />
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
                    <label className="flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={lpForm.retrigger_cancelled}
                        onChange={(e) => patchLp({ retrigger_cancelled: e.target.checked })}
                        className="size-3.5 accent-[var(--primary)]"
                      />
                      撤单/失败后允许重发
                    </label>
                    <label className="flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={lpForm.requote_enabled}
                        onChange={(e) => patchLp({ requote_enabled: e.target.checked })}
                        className="size-3.5 accent-[var(--primary)]"
                      />
                      过期后允许重新报价
                    </label>
                    <label className="flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={lpForm.exclude_st}
                        onChange={(e) => patchLp({ exclude_st: e.target.checked })}
                        className="size-3.5 accent-[var(--primary)]"
                      />
                      排除 ST
                    </label>
                  </div>
                  <div className="grid gap-1">
                    <Label className="text-[11px]">板块过滤（不选=全部）</Label>
                    <div className="flex flex-wrap gap-3 text-[11px] text-muted-foreground">
                      {BOARD_OPTIONS.map((b) => (
                        <label key={b.value} className="flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={(lpForm.boards ?? []).includes(b.value)}
                            onChange={(e) => toggleLpBoard(b.value, e.target.checked)}
                            className="size-3.5 accent-[var(--primary)]"
                          />
                          {b.label}
                        </label>
                      ))}
                    </div>
                  </div>
                  <details>
                    <summary className="cursor-pointer select-none text-[11px] text-muted-foreground">
                      高级：交易规则 / 仓位 / 费用 JSON（留空沿用回测配置或默认规则）
                    </summary>
                    <Textarea
                      value={configJson}
                      onChange={(e) => setConfigJson(e.target.value)}
                      placeholder='{"version":2,"execution":{"level":"daily"},"rules":[...],"size":{...},"fees":{...}}'
                      className="mt-2 min-h-24 font-mono text-[11px]"
                    />
                  </details>
                </div>
              </details>

              <label className="flex items-center gap-2 text-xs text-muted-foreground">
                <input
                  type="checkbox"
                  checked={configEnabled}
                  onChange={(e) => setConfigEnabled(e.target.checked)}
                  className="size-4 accent-[var(--primary)]"
                />
                保存后立即启用盘中扫描
              </label>
              <div className="flex flex-wrap items-center gap-2">
                <Button type="submit" size="sm" disabled={savingConfig}>
                  {savingConfig ? <Loader2 className="animate-spin" /> : <Play />}
                  保存盘中策略
                </Button>
                <Button type="button" variant="outline" size="sm" disabled={scanning} onClick={() => void onScanNow()}>
                  {scanning ? <Loader2 className="animate-spin" /> : <RefreshCw />}
                  立即扫描一次
                </Button>
                <span className="text-[11px] text-muted-foreground">
                  选择回测记录时复用其规则/仓位/费用；不选则使用默认规则。
                </span>
              </div>
            </form>
            {configs.length > 0 ? (
              <div className="grid gap-1.5 border-t border-border pt-2">
                {configs.map((cfg) => (
                  <div
                    key={cfg.id}
                    className="flex flex-wrap items-center gap-2 rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2 text-xs"
                  >
                    <span className="font-medium text-foreground">{cfg.strategy_name || `策略 #${cfg.strategy_id}`}</span>
                    <span className="text-muted-foreground">{cfg.price_mode === "limit" ? "限价" : "手填价格"}</span>
                    {cfg.backtest_run_id > 0 ? (
                      <span className="text-muted-foreground">回测 #{cfg.backtest_run_id}</span>
                    ) : (
                      <span className="text-muted-foreground">默认规则</span>
                    )}
                    <span className="text-muted-foreground">
                      {cfg.live_params?.eval_mode ?? "snapshot"}
                      {cfg.live_params?.confirm_seconds ? ` · 确认${cfg.live_params.confirm_seconds}s` : ""}
                      {cfg.live_params?.order_ttl_seconds ? ` · TTL${cfg.live_params.order_ttl_seconds}s` : ""}
                      {cfg.live_params?.priority ? ` · 优先级${cfg.live_params.priority}` : ""}
                    </span>
                    <StatusBadge status={cfg.enabled ? "received" : "skipped"} />
                    <span className="ml-auto flex items-center gap-1">
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2 text-xs"
                        onClick={() => onEditConfig(cfg)}
                      >
                        编辑
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2 text-xs"
                        onClick={() => void onToggleConfig(cfg)}
                      >
                        {cfg.enabled ? "停用" : "启用"}
                      </Button>
                    </span>
                  </div>
                ))}
              </div>
            ) : (
              <div className="text-xs text-muted-foreground">尚未配置盘中策略。未启用时不会自动生成执行单。</div>
            )}
          </CardContent>
        </Card>

        <Card size="sm">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Wallet className="size-4" />
              实时持仓账本
            </CardTitle>
            <CardDescription>
              人工确认成交时记录实际成交价与数量，按与回测相同的 FIFO、T+1、费用规则记账。
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3">
            <div className="grid grid-cols-4 gap-2 text-xs max-lg:grid-cols-2">
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">初始资金</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.initial_capital.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">可用现金</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.cash.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">估算权益</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">{account ? equity.toFixed(2) : "—"}</div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">持仓市值</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.market_value.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">已实现盈亏</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.realized_pnl.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">浮动盈亏</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.unrealized_pnl.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">今日已实现</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.today_realized_pnl.toFixed(2) : "—"}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-2">
                <div className="text-muted-foreground">出入金合计</div>
                <div className="mt-0.5 font-mono text-sm text-foreground">
                  {account ? account.cash_flow_total.toFixed(2) : "—"}
                </div>
              </div>
            </div>
            {account && account.positions.length > 0 ? (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="text-muted-foreground">
                    <tr>
                      <th className="py-1 pr-2 font-normal">代码 / 名称</th>
                      <th className="py-1 pr-2 font-normal">持仓 / 可卖</th>
                      <th className="py-1 pr-2 font-normal">成本</th>
                      <th className="py-1 pr-2 font-normal">现价</th>
                      <th className="py-1 font-normal">浮盈</th>
                    </tr>
                  </thead>
                  <tbody>
                    {account.positions.map((p) => {
                      const avg = p.shares > 0 ? p.cost / p.shares : 0
                      return (
                        <tr key={p.code} className="border-t border-border/60">
                          <td className="py-1.5 pr-2">
                            <span className="font-mono text-foreground">{p.code}</span>
                            {p.name ? <span className="ml-1 text-muted-foreground">{p.name}</span> : null}
                          </td>
                          <td className="py-1.5 pr-2 tabular-nums">
                            {p.shares} / {p.available_shares}
                          </td>
                          <td className="py-1.5 pr-2 tabular-nums">{avg.toFixed(3)}</td>
                          <td className="py-1.5 pr-2 tabular-nums">{p.last_price.toFixed(3)}</td>
                          <td className={`py-1.5 tabular-nums ${p.last_price >= avg ? "text-destructive" : "text-info"}`}>
                            {pctChange(p.last_price, avg)}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className="text-xs text-muted-foreground">暂无实时持仓。成交回执或 Web 记录成交后会自动更新。</div>
            )}
            <div className="flex flex-wrap items-end gap-2 border-t border-border pt-2">
              <div className="grid gap-1">
                <Label htmlFor="live-initial">重置初始资金</Label>
                <Input
                  id="live-initial"
                  type="number"
                  min={1}
                  step={1000}
                  value={initialCapital}
                  onChange={(e) => setInitialCapital(e.target.value)}
                  className="h-8 w-36"
                />
              </div>
              <Button type="button" variant="outline" size="sm" disabled={resetting} onClick={() => void onResetAccount()}>
                {resetting ? <Loader2 className="animate-spin" /> : <Wallet />}
                重置账本
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={openSettings}>
                账户风控 / 费率设置
              </Button>
            </div>
            <div className="flex flex-wrap items-end gap-2 border-t border-border pt-2">
              <div className="grid gap-1">
                <Label htmlFor="cash-amount">出入金（正入负出）</Label>
                <Input
                  id="cash-amount"
                  type="number"
                  step={0.01}
                  value={cashAmount}
                  onChange={(e) => setCashAmount(e.target.value)}
                  placeholder="例如 10000 / -5000"
                  className="h-8 w-36"
                />
              </div>
              <div className="grid gap-1">
                <Label htmlFor="cash-note">备注</Label>
                <Input
                  id="cash-note"
                  value={cashNote}
                  onChange={(e) => setCashNote(e.target.value)}
                  placeholder="例如追加资金 / 提取"
                  className="h-8 w-44"
                />
              </div>
              <Button type="button" variant="outline" size="sm" disabled={addingCash} onClick={() => void onAddCashFlow()}>
                {addingCash ? <Loader2 className="animate-spin" /> : null}
                记录资金调整
              </Button>
            </div>
            {settingsOpen ? (
              <form onSubmit={onSaveSettings} className="grid gap-3 rounded-lg border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="text-xs font-medium text-foreground">账户级硬约束（0 或留空 = 不限制）</div>
                <div className="grid grid-cols-3 gap-2.5 max-sm:grid-cols-2">
                  {([
                    ["max_total_pct", "总仓位上限 (0-1)"],
                    ["max_position_pct", "单票上限 (0-1)"],
                    ["min_cash_reserve_pct", "最低现金保留 (0-1)"],
                    ["max_positions", "最大持仓数"],
                    ["daily_max_buy_amount", "每日最大买入额"],
                    ["daily_max_buy_count", "每日最大买入笔数"],
                    ["daily_max_loss", "每日最大亏损额"],
                    ["max_consecutive_losses", "最大连续亏损次数"],
                    ["max_order_amount", "单笔最大金额"],
                    ["max_order_shares", "单笔最大股数"],
                    ["price_deviation_pct", "价格偏离阈值 %"],
                  ] as [keyof LiveRiskConfig, string][]).map(([key, label]) => (
                    <div key={key} className="grid gap-1">
                      <Label className="text-[11px]">{label}</Label>
                      <Input
                        type="number"
                        min={0}
                        step={key.includes("pct") ? 0.05 : 1}
                        value={riskForm[key] as number}
                        onChange={(e) =>
                          setRiskForm((prev) => ({ ...prev, [key]: Number(e.target.value) || 0 }))
                        }
                        className="h-8"
                      />
                    </div>
                  ))}
                </div>
                <div className="grid grid-cols-2 gap-2.5">
                  <div className="grid gap-1">
                    <Label className="text-[11px]">禁止开仓起始</Label>
                    <Input
                      type="time"
                      value={riskForm.no_open_before}
                      onChange={(e) => setRiskForm((prev) => ({ ...prev, no_open_before: e.target.value }))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1">
                    <Label className="text-[11px]">禁止开仓截止</Label>
                    <Input
                      type="time"
                      value={riskForm.no_open_after}
                      onChange={(e) => setRiskForm((prev) => ({ ...prev, no_open_after: e.target.value }))}
                      className="h-8"
                    />
                  </div>
                </div>
                <label className="flex items-center gap-2 text-xs text-muted-foreground">
                  <input
                    type="checkbox"
                    checked={feeEnabled}
                    onChange={(e) => setFeeEnabled(e.target.checked)}
                    className="size-4 accent-[var(--primary)]"
                  />
                  启用账户级费率（覆盖策略配置费率；未勾选则沿用策略/默认费率）
                </label>
                {feeEnabled ? (
                  <div className="grid grid-cols-3 gap-2.5 max-sm:grid-cols-2">
                    {([
                      ["commission_rate", "佣金率 (0.00025=万2.5)"],
                      ["min_commission", "最低佣金 (元)"],
                      ["stamp_rate", "印花税 (卖出)"],
                      ["transfer_rate", "过户费"],
                      ["slippage", "滑点（回测用）"],
                    ] as [keyof LiveFeeConfig, string][]).map(([key, label]) => (
                      <div key={key} className="grid gap-1">
                        <Label className="text-[11px]">{label}</Label>
                        <Input
                          type="number"
                          min={0}
                          step={0.00001}
                          value={feeForm[key]}
                          onChange={(e) => setFeeForm((prev) => ({ ...prev, [key]: Number(e.target.value) || 0 }))}
                          className="h-8"
                        />
                      </div>
                    ))}
                  </div>
                ) : null}
                <div className="flex items-center gap-2">
                  <Button type="submit" size="sm" disabled={savingSettings}>
                    {savingSettings ? <Loader2 className="animate-spin" /> : null}
                    保存账户设置
                  </Button>
                  <Button type="button" variant="ghost" size="sm" onClick={() => setSettingsOpen(false)}>
                    收起
                  </Button>
                </div>
              </form>
            ) : null}
          </CardContent>
        </Card>
      </div>

      <div className="grid gap-4 xl:grid-cols-[360px_minmax(0,1fr)] max-xl:grid-cols-1">
        <Card size="sm" className="h-fit">
          <CardHeader>
            <CardTitle>新建手动执行单</CardTitle>
            <CardDescription>数量由队列给出；限价模式填价格，手填模式由 Agent 留空。</CardDescription>
          </CardHeader>
          <CardContent>
            <form onSubmit={onSubmit} className="grid gap-3">
              <div className="grid grid-cols-2 gap-3">
                <div className="grid gap-1.5">
                  <Label htmlFor="exec-code">股票代码</Label>
                  <Input
                    id="exec-code"
                    value={code}
                    onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                    placeholder="6 位代码"
                    inputMode="numeric"
                    autoComplete="off"
                  />
                </div>
                <div className="grid gap-1.5">
                  <Label htmlFor="exec-name">名称（可选）</Label>
                  <Input
                    id="exec-name"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder="留空可手填"
                    autoComplete="off"
                  />
                </div>
              </div>

              <div className="grid grid-cols-2 gap-3">
                <div className="grid gap-1.5">
                  <Label>方向</Label>
                  <Select value={side} onChange={(v) => setSide(v as ExecutionSide)} options={SIDE_OPTIONS} />
                </div>
                <div className="grid gap-1.5">
                  <Label htmlFor="exec-shares">数量（股）</Label>
                  <Input
                    id="exec-shares"
                    type="number"
                    min={1}
                    step={100}
                    value={shares}
                    onChange={(e) => setShares(e.target.value)}
                  />
                </div>
              </div>

              <div className="grid gap-1.5">
                <Label>价格方式</Label>
                <Select
                  value={priceMode}
                  onChange={(v) => setPriceMode(v as ExecutionPriceMode)}
                  options={PRICE_MODE_OPTIONS}
                />
              </div>

              {priceMode === "limit" ? (
                <div className="grid gap-1.5">
                  <Label htmlFor="exec-price">限价（元）</Label>
                  <Input
                    id="exec-price"
                    type="number"
                    min={0}
                    step={0.001}
                    value={limitPrice}
                    onChange={(e) => setLimitPrice(e.target.value)}
                    placeholder="例如 12.35"
                  />
                </div>
              ) : null}

              <div className="grid gap-1.5">
                <Label htmlFor="exec-reason">原因 / 策略</Label>
                <Input
                  id="exec-reason"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  placeholder="可留空，如：策略名 / 触发条件"
                  autoComplete="off"
                />
              </div>

              <div className="grid gap-1.5">
                <Label htmlFor="exec-note">备注</Label>
                <Input
                  id="exec-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="仅记录在队列中，不自动提交"
                  autoComplete="off"
                />
              </div>

              {formError ? (
                <div className="flex items-start gap-1.5 rounded-lg border border-destructive/30 bg-destructive/10 px-2.5 py-2 text-xs text-destructive">
                  <XCircle className="mt-0.5 size-3.5 shrink-0" />
                  <span>{formError}</span>
                </div>
              ) : null}

              <Button type="submit" disabled={submitting} className="w-full">
                {submitting ? <Loader2 className="animate-spin" /> : <Send />}
                加入执行队列并派发
              </Button>
            </form>
          </CardContent>
        </Card>

        <Card size="sm" className="min-w-0">
          <CardHeader>
            <CardTitle>队列记录</CardTitle>
            <CardDescription>展示最近 100 条；盘中策略信号与手动执行单统一进入此队列。</CardDescription>
          </CardHeader>
          <CardContent>
            {loading ? (
              <ListSkeleton rows={5} />
            ) : loadError ? (
              <EmptyState
                icon={AlertTriangle}
                title="执行队列暂不可用"
                description={loadError}
                action={
                  <Button type="button" variant="outline" onClick={() => void load()}>
                    <RefreshCw />
                    重新加载
                  </Button>
                }
              />
            ) : items.length === 0 ? (
              <EmptyState
                icon={Send}
                title="暂无执行单"
                description="在左侧新建一单，或启用上方盘中策略等待信号。"
              />
            ) : (
              <div className="grid gap-2">
                {items.map((intent) => (
                  <div
                    key={intent.id}
                    className="rounded-[14px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2.5"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <SideBadge side={intent.side} action={intent.action} />
                      {intent.source === "live" ? (
                        <span className="rounded-full bg-primary/10 px-1.5 py-0.5 text-[10px] font-medium text-primary">
                          盘中信号
                        </span>
                      ) : null}
                      <span className="font-mono text-sm font-semibold text-foreground">{intent.code}</span>
                      {intent.name ? <span className="text-sm font-medium text-foreground">{intent.name}</span> : null}
                      <span className="text-xs tabular-nums text-foreground">{intent.shares} 股</span>
                      <span className="text-xs text-muted-foreground">{priceText(intent)}</span>
                      <span className="ml-auto flex items-center gap-2">
                        <StatusBadge status={intent.status} />
                        {isActive(intent.status) ? (
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs text-muted-foreground hover:text-primary"
                            onClick={() => startRecord(intent)}
                          >
                            记录成交
                          </Button>
                        ) : null}
                        {isActive(intent.status) ? (
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs text-muted-foreground hover:text-destructive"
                            disabled={cancelling === intent.id}
                            onClick={() => void onCancel(intent)}
                          >
                            {cancelling === intent.id ? <Loader2 className="animate-spin" /> : <XCircle />}
                            取消
                          </Button>
                        ) : null}
                      </span>
                    </div>
                    {recordingId === intent.id ? (
                      <div className="mt-2 flex flex-wrap items-end gap-2 rounded-lg border border-border bg-background px-2.5 py-2">
                        <div className="grid gap-1">
                          <Label className="text-[11px]">实际成交价</Label>
                          <Input
                            type="number"
                            min={0}
                            step={0.001}
                            value={recordPrice}
                            onChange={(e) => setRecordPrice(e.target.value)}
                            className="h-8 w-28"
                          />
                        </div>
                        <div className="grid gap-1">
                          <Label className="text-[11px]">累计成交数量（支持分笔）</Label>
                          <Input
                            type="number"
                            min={1}
                            step={100}
                            value={recordShares}
                            onChange={(e) => setRecordShares(e.target.value)}
                            className="h-8 w-32"
                          />
                        </div>
                        <div className="grid gap-1">
                          <Label className="text-[11px]">实际费用（可选）</Label>
                          <Input
                            type="number"
                            min={0}
                            step={0.01}
                            value={recordFee}
                            onChange={(e) => setRecordFee(e.target.value)}
                            className="h-8 w-24"
                          />
                        </div>
                        <Button
                          type="button"
                          size="sm"
                          disabled={recordBusy}
                          onClick={() => void onRecordFill(intent)}
                        >
                          {recordBusy ? <Loader2 className="animate-spin" /> : <CheckCircle2 />}
                          确认成交
                        </Button>
                        <Button type="button" variant="ghost" size="sm" onClick={() => setRecordingId(null)}>
                          取消
                        </Button>
                      </div>
                    ) : null}
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                      <span>#{intent.id}</span>
                      <span>创建 {fmtTime(intent.created_at)}</span>
                      {intent.strategy_name ? <span>策略 {intent.strategy_name}</span> : null}
                      {intent.acked_at ? <span>接收 {fmtTime(intent.acked_at)}</span> : null}
                      {intent.completed_at ? <span>完成 {fmtTime(intent.completed_at)}</span> : null}
                      {intent.created_by ? <span>来源 {intent.created_by}</span> : null}
                      {intent.filled_price != null ? (
                        <span className="text-foreground/90">
                          累计成交 {intent.filled_shares || intent.shares} 股 @ 均价 {intent.filled_price}
                          {intent.filled_fee ? ` · 费用 ${intent.filled_fee.toFixed(2)}` : ""}
                        </span>
                      ) : null}
                      {intent.expires_at ? <span>有效期至 {fmtTime(intent.expires_at)}</span> : null}
                      {intent.reason ? <span className="text-foreground/80">{intent.reason}</span> : null}
                      {intent.note ? <span>{intent.note}</span> : null}
                    </div>
                    {intent.message ? (
                      <div className="mt-1 flex items-center gap-1 text-[11px] text-muted-foreground">
                        <CheckCircle2 className="size-3" />
                        {intent.message}
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <div className="grid gap-4 xl:grid-cols-2">
        <Card size="sm">
          <CardHeader>
            <CardTitle>实时成交流水</CardTitle>
            <CardDescription>
              每笔确认成交都会写入流水并按 FIFO/T+1 重放账本；可更正价格/数量/费用，数量填 0 表示冲正作废该笔。
            </CardDescription>
          </CardHeader>
          <CardContent>
            {trades.length === 0 ? (
              <div className="text-xs text-muted-foreground">暂无成交记录。</div>
            ) : (
              <div className="grid max-h-80 gap-2 overflow-y-auto pr-1">
                {trades.map((t) => (
                  <div key={t.id} className="rounded-lg border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-2 text-xs">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className={t.side === "buy" ? "font-semibold text-destructive" : "font-semibold text-info"}>
                        {t.side === "buy" ? "买入" : "卖出"}
                      </span>
                      <span className="font-mono font-medium text-foreground">{t.code}</span>
                      {t.name ? <span className="text-muted-foreground">{t.name}</span> : null}
                      <span className="tabular-nums">
                        {t.shares} 股 @ {t.price.toFixed(3)}
                      </span>
                      <span className="tabular-nums text-muted-foreground">费用 {t.fee.toFixed(2)}</span>
                      {t.side === "sell" ? (
                        <span className={`tabular-nums ${t.realized_pnl >= 0 ? "text-destructive" : "text-info"}`}>
                          已实现 {t.realized_pnl.toFixed(2)}
                        </span>
                      ) : null}
                      {t.reversed ? (
                        <span className="rounded-full bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">已冲正</span>
                      ) : t.corrected ? (
                        <span className="rounded-full bg-primary/10 px-1.5 py-0.5 text-[10px] text-primary">已更正</span>
                      ) : null}
                      {!t.reversed ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          className="ml-auto h-6 px-2 text-[11px]"
                          onClick={() => startCorrect(t)}
                        >
                          更正
                        </Button>
                      ) : null}
                    </div>
                    <div className="mt-1 flex flex-wrap gap-x-3 text-[11px] text-muted-foreground">
                      <span>#{t.id}</span>
                      <span>成交日 {t.trade_date}</span>
                      {t.intent_id ? <span>执行单 #{t.intent_id}</span> : null}
                      {t.note ? <span>{t.note}</span> : null}
                    </div>
                    {correctingId === t.id ? (
                      <div className="mt-2 flex flex-wrap items-end gap-2 rounded-lg border border-border bg-background px-2.5 py-2">
                        <div className="grid gap-1">
                          <Label className="text-[11px]">更正价格</Label>
                          <Input
                            type="number"
                            min={0}
                            step={0.001}
                            value={correctPrice}
                            onChange={(e) => setCorrectPrice(e.target.value)}
                            className="h-8 w-24"
                          />
                        </div>
                        <div className="grid gap-1">
                          <Label className="text-[11px]">更正数量（0=冲正）</Label>
                          <Input
                            type="number"
                            min={0}
                            step={100}
                            value={correctShares}
                            onChange={(e) => setCorrectShares(e.target.value)}
                            className="h-8 w-28"
                          />
                        </div>
                        <div className="grid gap-1">
                          <Label className="text-[11px]">更正费用</Label>
                          <Input
                            type="number"
                            min={0}
                            step={0.01}
                            value={correctFee}
                            onChange={(e) => setCorrectFee(e.target.value)}
                            className="h-8 w-24"
                          />
                        </div>
                        <div className="grid gap-1">
                          <Label className="text-[11px]">原因</Label>
                          <Input
                            value={correctReason}
                            onChange={(e) => setCorrectReason(e.target.value)}
                            placeholder="例如填错成交价"
                            className="h-8 w-36"
                          />
                        </div>
                        <Button type="button" size="sm" disabled={correctBusy} onClick={() => void onCorrectTrade(t)}>
                          {correctBusy ? <Loader2 className="animate-spin" /> : <CheckCircle2 />}
                          提交更正
                        </Button>
                        <Button type="button" variant="ghost" size="sm" onClick={() => setCorrectingId(null)}>
                          取消
                        </Button>
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>

        <Card size="sm">
          <CardHeader>
            <CardTitle>盘中扫描日志</CardTitle>
            <CardDescription>信号生成与跳过原因（数据过期/覆盖率、冷却、资金/仓位上限、冲突等）均留痕，相同跳过原因 60 秒内去重。</CardDescription>
          </CardHeader>
          <CardContent>
            {logs.length === 0 ? (
              <div className="text-xs text-muted-foreground">暂无扫描日志。</div>
            ) : (
              <div className="grid max-h-80 gap-1.5 overflow-y-auto pr-1 text-xs">
                {logs.map((row) => (
                  <div key={row.id} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-md bg-[var(--ui-surface-subtle)] px-2 py-1.5">
                    <span className="font-mono text-[11px] text-muted-foreground">{fmtTime(row.created_at)}</span>
                    <span
                      className={
                        row.outcome === "created"
                          ? "font-medium text-primary"
                          : row.outcome === "error"
                            ? "font-medium text-destructive"
                            : "text-muted-foreground"
                      }
                    >
                      {row.outcome === "created" ? "信号" : row.outcome === "error" ? "异常" : "跳过"}
                    </span>
                    {row.code ? <span className="font-mono text-foreground">{row.code}</span> : null}
                    {row.action ? <span className="text-muted-foreground">{ACTION_LABEL[row.action] ?? row.action}</span> : null}
                    <span className="text-foreground/90">{row.reason}</span>
                    {row.detail ? <span className="text-[11px] text-muted-foreground">{row.detail}</span> : null}
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  )
}

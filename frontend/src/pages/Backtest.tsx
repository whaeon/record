import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  ChartNoAxesCombined,
  FlaskConical,
  History,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
  X,
} from "lucide-react"
import {
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts"
import {
  cancelBacktest,
  createBacktest,
  deleteBacktest,
  getBacktest,
  getBacktestDaily,
  getBacktestOrders,
  listBacktests,
  type BacktestConfig,
  type BacktestDaily,
  type BacktestOrder,
  type BacktestRun,
  type TradeCondition,
} from "@/api/backtests"
import { listRevisions, listStrategies, type Strategy, type StrategyRevision } from "@/api/strategies"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { daysAgoISO, lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"
import { cn } from "cn"

type RuleDraft = {
  logic: "and" | "or"
  conditions: TradeCondition[]
  size?: { type: "pct" | "amount"; value: number }
}

type ReduceDraft = { rule: RuleDraft; fraction: number }
type ClearDraft = { rule: RuleDraft; at: "open" | "close" | "intraday" }

type FieldMeta = {
  value: string
  label: string
  kind: "number" | "bool" | "board"
  exitOnly?: boolean
}

const FIELDS: FieldMeta[] = [
  { value: "holding_days", label: "持有交易日", kind: "number" },
  { value: "prev_sealed", label: "前日封板", kind: "bool" },
  { value: "open_limit", label: "开盘涨停", kind: "bool" },
  { value: "one_word", label: "一字板", kind: "bool", exitOnly: true },
  { value: "touched_limit", label: "触板", kind: "bool" },
  { value: "sealed", label: "收盘封板", kind: "bool", exitOnly: true },
  { value: "consecutive_count", label: "连板数", kind: "number" },
  { value: "price", label: "触发价", kind: "number" },
  { value: "limit_price", label: "涨停价", kind: "number" },
  { value: "limit_up", label: "涨停价（同）", kind: "number" },
  { value: "limit_down", label: "跌停价", kind: "number" },
  { value: "dist_to_up_pct", label: "距涨停（点）", kind: "number" },
  { value: "dist_to_down_pct", label: "距跌停（点）", kind: "number" },
  { value: "at_limit_up", label: "触及涨停价", kind: "bool" },
  { value: "at_limit_down", label: "触及跌停价", kind: "bool" },
  { value: "one_word_up", label: "一字涨停", kind: "bool", exitOnly: true },
  { value: "one_word_down", label: "一字跌停", kind: "bool", exitOnly: true },
  { value: "opened_after_seal", label: "开过板", kind: "bool", exitOnly: true },
  { value: "open", label: "开盘价", kind: "number" },
  { value: "prev_close", label: "昨收", kind: "number" },
  { value: "pct_chg", label: "涨幅（%）", kind: "number" },
  { value: "tranche", label: "买入笔数", kind: "number" },
  { value: "position_return", label: "持仓收益（%）", kind: "number" },
  { value: "board", label: "板块", kind: "board" },
  { value: "is_st", label: "ST", kind: "bool" },
]

const OPS: Record<string, string> = {
  eq: "等于",
  neq: "不等于",
  gt: "大于",
  gte: "大于等于",
  lt: "小于",
  lte: "小于等于",
  between: "区间",
  in: "属于",
}

const BOARDS = [
  ["main", "主板"],
  ["gem", "创业板"],
  ["star", "科创板"],
  ["bse", "北交所"],
] as const

const DEFAULT_ENTRY: RuleDraft = {
  logic: "and",
  conditions: [{ field: "at_limit_up", op: "eq", value: true }],
}
const DEFAULT_ADD: RuleDraft = {
  logic: "and",
  conditions: [
    { field: "holding_days", op: "eq", value: 1 },
    { field: "prev_sealed", op: "eq", value: true },
  ],
}
const DEFAULT_EXIT_OPEN: RuleDraft = {
  logic: "and",
  conditions: [
    { field: "holding_days", op: "gte", value: 2 },
    { field: "open_limit", op: "eq", value: false },
  ],
}
const DEFAULT_EXIT_CLOSE: RuleDraft = {
  logic: "and",
  conditions: [
    { field: "holding_days", op: "gte", value: 2 },
    { field: "sealed", op: "eq", value: false },
  ],
}

function cloneRule(rule: RuleDraft): RuleDraft {
  return {
    logic: rule.logic,
    conditions: rule.conditions.map((c) => ({ ...c })),
    size: rule.size ? { ...rule.size } : undefined,
  }
}

function metaOf(field: string): FieldMeta {
  return FIELDS.find((f) => f.value === field) ?? FIELDS[0]
}

function defaultValue(meta: FieldMeta): unknown {
  if (meta.kind === "bool") return false
  if (meta.kind === "board") return "main"
  if (meta.value === "holding_days") return 1
  return 0
}

function RuleEditor({
  title,
  hint,
  value,
  onChange,
  allowSealed,
  actions,
}: {
  title: string
  hint?: string
  value: RuleDraft
  onChange: (next: RuleDraft) => void
  allowSealed?: boolean
  actions?: ReactNode
}) {
  const fields = FIELDS.filter((f) => allowSealed || !f.exitOnly)
  function update(index: number, patch: Partial<TradeCondition>) {
    const conditions = value.conditions.map((c, i) => (i === index ? { ...c, ...patch } : c))
    onChange({ ...value, conditions })
  }
  function remove(index: number) {
    onChange({ ...value, conditions: value.conditions.filter((_, i) => i !== index) })
  }
  function add() {
    const meta = fields[0]
    onChange({
      ...value,
      conditions: [
        ...value.conditions,
        { field: meta.value, op: "eq", value: defaultValue(meta) },
      ],
    })
  }
  return (
    <div className="rounded-lg border border-border/60 bg-muted/10 p-2.5">
      <div className="mb-2 flex items-center gap-2">
        <span className="text-xs font-medium">{title}</span>
        {actions ? <div className="ml-auto flex items-center gap-0.5">{actions}</div> : null}
        <select
          className={`app-control h-6 px-1 text-[11px] ${actions ? "" : "ml-auto"}`}
          value={value.logic}
          onChange={(e) => onChange({ ...value, logic: e.target.value as "and" | "or" })}
          aria-label={`${title}逻辑`}
        >
          <option value="and">全部满足</option>
          <option value="or">任一满足</option>
        </select>
        <Button type="button" variant="ghost" size="icon-xs" onClick={add} aria-label={`添加${title}条件`}>
          <Plus />
        </Button>
      </div>
      {hint ? <p className="mb-1.5 text-[10px] leading-4 text-muted-foreground">{hint}</p> : null}
      {value.conditions.length === 0 ? (
        <p className="py-1 text-[11px] text-muted-foreground">无额外条件（恒通过）</p>
      ) : (
        <div className="space-y-1">
          {value.conditions.map((cond, index) => {
            const meta = metaOf(cond.field)
            const opOptions = meta.kind === "board" ? ["eq", "neq"] : meta.kind === "bool" ? ["eq", "neq"] : ["eq", "neq", "gt", "gte", "lt", "lte", "between"]
            return (
              <div key={index} className="flex items-center gap-1">
                <select
                  className="app-control h-6 min-w-0 flex-1 px-1 text-[11px]"
                  value={cond.field}
                  onChange={(e) => {
                    const next = metaOf(e.target.value)
                    update(index, { field: next.value, op: "eq", value: defaultValue(next) })
                  }}
                  aria-label={`${title}字段`}
                >
                  {fields.map((f) => (
                    <option key={f.value} value={f.value}>{f.label}</option>
                  ))}
                </select>
                <select
                  className="app-control h-6 w-16 shrink-0 px-0.5 text-[11px]"
                  value={cond.op}
                  onChange={(e) => update(index, { op: e.target.value })}
                  aria-label={`${title}操作符`}
                >
                  {opOptions.map((op) => (
                    <option key={op} value={op}>{OPS[op] ?? op}</option>
                  ))}
                </select>
                {meta.kind === "bool" ? (
                  <select
                    className="app-control h-6 w-14 shrink-0 px-0.5 text-[11px]"
                    value={String(cond.value)}
                    onChange={(e) => update(index, { value: e.target.value === "true" })}
                    aria-label={`${title}值`}
                  >
                    <option value="true">是</option>
                    <option value="false">否</option>
                  </select>
                ) : meta.kind === "board" ? (
                  <select
                    className="app-control h-6 w-16 shrink-0 px-0.5 text-[11px]"
                    value={typeof cond.value === "string" ? cond.value : "main"}
                    onChange={(e) => update(index, { value: e.target.value })}
                    aria-label={`${title}板块`}
                  >
                    {BOARDS.map(([v, label]) => (
                      <option key={v} value={v}>{label}</option>
                    ))}
                  </select>
                ) : cond.op === "between" ? (
                  <div className="flex min-w-0 items-center gap-0.5">
                    <input
                      type="number"
                      className="app-control h-6 w-12 px-1 text-[11px]"
                      value={Array.isArray(cond.value) ? Number(cond.value[0]) : 0}
                      onChange={(e) => {
                        const arr = Array.isArray(cond.value) ? [...cond.value] : [0, 0]
                        arr[0] = Number(e.target.value)
                        update(index, { value: arr })
                      }}
                      aria-label={`${title}下限`}
                    />
                    <span className="text-[10px] text-muted-foreground">~</span>
                    <input
                      type="number"
                      className="app-control h-6 w-12 px-1 text-[11px]"
                      value={Array.isArray(cond.value) ? Number(cond.value[1]) : 0}
                      onChange={(e) => {
                        const arr = Array.isArray(cond.value) ? [...cond.value] : [0, 0]
                        arr[1] = Number(e.target.value)
                        update(index, { value: arr })
                      }}
                      aria-label={`${title}上限`}
                    />
                  </div>
                ) : (
                  <input
                    type="number"
                    className="app-control h-6 w-14 shrink-0 px-1 text-[11px]"
                    value={typeof cond.value === "number" ? cond.value : 0}
                    onChange={(e) => update(index, { value: Number(e.target.value) })}
                    aria-label={`${title}值`}
                  />
                )}
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  className="shrink-0 text-muted-foreground hover:text-destructive"
                  onClick={() => remove(index)}
                  aria-label={`删除${title}条件`}
                >
                  <Trash2 />
                </Button>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

function RuleList({
  title,
  hint,
  rules,
  onChange,
  allowSealed,
  extra,
  emptyText,
}: {
  title: string
  hint?: string
  rules: RuleDraft[]
  onChange: (next: RuleDraft[]) => void
  allowSealed?: boolean
  extra?: (index: number) => ReactNode
  emptyText?: string
}) {
  function move(index: number, delta: number) {
    const next = rules.slice()
    const target = index + delta
    if (target < 0 || target >= next.length) return
    ;[next[index], next[target]] = [next[target], next[index]]
    onChange(next)
  }
  return (
    <div className="space-y-2 rounded-lg border border-border/60 bg-muted/10 p-2.5">
      <div className="flex items-center gap-2">
        <span className="text-xs font-semibold">{title}</span>
        {hint ? <span className="text-[10px] text-muted-foreground">{hint}</span> : null}
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="ml-auto text-muted-foreground"
          onClick={() => onChange([...rules, { logic: "and", conditions: [] }])}
          title={`添加${title}`}
          aria-label={`添加${title}`}
        >
          <Plus />
        </Button>
      </div>
      {rules.length === 0 ? (
        <p className="py-1 text-[11px] text-muted-foreground">{emptyText ?? "空：该动作不执行"}</p>
      ) : (
        rules.map((rule, index) => (
          <div key={index}>
            <RuleEditor
              title={`规则 ${index + 1}`}
              value={rule}
              allowSealed={allowSealed}
              onChange={(next) => onChange(rules.map((r, i) => (i === index ? next : r)))}
              actions={
                <>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    disabled={index === 0}
                    onClick={() => move(index, -1)}
                    aria-label="上移"
                    title="上移"
                  >
                    ↑
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    disabled={index === rules.length - 1}
                    onClick={() => move(index, 1)}
                    aria-label="下移"
                    title="下移"
                  >
                    ↓
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    className="text-muted-foreground"
                    onClick={() => onChange(rules.filter((_, i) => i !== index))}
                    aria-label="删除规则"
                    title="删除规则"
                  >
                    <Trash2 />
                  </Button>
                </>
              }
            />
            {extra ? <div className="mt-1 pl-1">{extra(index)}</div> : null}
          </div>
        ))
      )}
    </div>
  )
}

function sizeExtra(
  rules: RuleDraft[],
  onChange: (next: RuleDraft[]) => void,
  index: number
): ReactNode {
  const size = rules[index]?.size
  return (
    <div className="flex items-center gap-1 text-[11px]">
      <span className="text-muted-foreground">仓位</span>
      <select
        className="app-control h-6 px-1 text-[11px]"
        value={size?.type ?? "default"}
        onChange={(e) => {
          const t = e.target.value
          onChange(
            rules.map((r, j) =>
              j === index
                ? {
                    ...r,
                    size:
                      t === "default"
                        ? undefined
                        : { type: t as "pct" | "amount", value: t === "pct" ? 0.2 : 20000 },
                  }
                : r
            )
          )
        }}
      >
        <option value="default">默认</option>
        <option value="pct">权益比例</option>
        <option value="amount">固定金额</option>
      </select>
      {size ? (
        <>
          <Input
            type="number"
            min={1}
            className="h-6 w-20"
            value={size.type === "pct" ? Math.round(size.value * 100) : size.value}
            onChange={(e) => {
              const v = Number(e.target.value)
              onChange(
                rules.map((r, j) =>
                  j === index
                    ? { ...r, size: { type: size.type, value: size.type === "pct" ? v / 100 : v } }
                    : r
                )
              )
            }}
          />
          <span className="text-muted-foreground">{size.type === "pct" ? "%" : "元"}</span>
        </>
      ) : null}
    </div>
  )
}

const STATUS_LABEL: Record<BacktestRun["status"], string> = {
  pending: "排队中",
  running: "运行中",
  success: "已完成",
  failed: "失败",
  cancelled: "已取消",
}

const SKIP_LABEL: Record<string, string> = {
  open_limit: "开盘涨停/一字",
  max_positions: "达到最大持仓",
  no_cash: "现金不足",
  add_no_cash: "加仓现金不足",
  already_held: "已持有",
  limit_down_sell: "跌停/停牌卖不出",
  t1_locked: "T+1 锁定",
  reduce_too_small: "可减不足一手",
  max_tranches: "达到最大买入笔数",
  max_position: "达到单票上限",
  max_total: "达到总仓上限",
  no_fill: "未触及成交价",
  no_data: "缺少当日数据",
}

const SIDE_LABEL: Record<string, string> = {
  buy: "买入",
  add: "加仓",
  reduce: "减仓",
  clear: "清仓",
  sell: "卖出",
}

function defaultDateRange() {
  const to = lastTradingDayOnOrBefore(todayISO())
  return { from: lastTradingDayOnOrBefore(daysAgoISO(30)), to }
}

function buildConfig(
  form: {
    fillMode: string
    initialCapital: number
    equityPct: number
    maxPositionPct: number
    maxTotalPct: number
    allowAddOnEntryDay: boolean
    slippage: number
    maxTranches: number
    maxPositions: number
    maxHoldingDays: number
    completeness: number
    commission: number
    minCommission: number
    stamp: number
    transfer: number
  },
  rules: {
    entry: RuleDraft[]
    add: RuleDraft[]
    reduce: ReduceDraft[]
    clear: ClearDraft[]
  }
): BacktestConfig {
  const trigger = (r: RuleDraft) => ({ logic: r.logic, conditions: r.conditions })
  return {
    version: 2,
    fill: { mode: form.fillMode },
    rules: [
      ...rules.entry.map((r, i) => ({
        id: `entry_${i + 1}`,
        action: "open" as const,
        trigger: trigger(r),
        size: r.size,
      })),
      ...rules.add.map((r, i) => ({
        id: `add_${i + 1}`,
        action: "add" as const,
        trigger: trigger(r),
        size: r.size,
      })),
      ...rules.reduce.map((r, i) => ({
        id: `reduce_${i + 1}`,
        action: "reduce" as const,
        fraction: r.fraction,
        trigger: trigger(r.rule),
      })),
      ...rules.clear.map((r, i) => ({
        id: `clear_${i + 1}`,
        action: "clear" as const,
        at: r.at === "intraday" ? undefined : r.at,
        trigger: trigger(r.rule),
      })),
    ],
    size: {
      initial_capital: form.initialCapital,
      equity_pct: form.equityPct / 100,
      max_position_pct: form.maxPositionPct / 100,
      max_total_pct: form.maxTotalPct / 100,
      allow_add_on_entry_day: form.allowAddOnEntryDay,
      lot: 100,
      max_tranches: form.maxTranches,
      max_positions: form.maxPositions,
      min_holding_days: 1,
      max_holding_days: form.maxHoldingDays,
    },
    fees: {
      commission_rate: form.commission / 100,
      min_commission: form.minCommission,
      stamp_rate: form.stamp / 100,
      transfer_rate: form.transfer / 100,
      slippage: form.slippage / 100,
    },
    data: {
      completeness_ratio: form.completeness / 100,
      require_limit_pool: true,
    },
  }
}

function fmtMoney(v: number): string {
  return new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 0 }).format(v)
}

function fmtPct(v: number, digits = 2): string {
  if (!Number.isFinite(v)) return "—"
  return `${v > 0 ? "+" : ""}${v.toFixed(digits)}%`
}

function toneClass(v: number): string {
  if (v > 0) return "text-red-600 dark:text-red-400"
  if (v < 0) return "text-green-600 dark:text-green-400"
  return "text-foreground"
}

function statusClass(status: BacktestRun["status"]): string {
  switch (status) {
    case "success":
      return "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
    case "failed":
      return "bg-destructive/10 text-destructive"
    case "cancelled":
      return "bg-muted text-muted-foreground"
    default:
      return "bg-sky-500/10 text-sky-600 dark:text-sky-400"
  }
}

function Metric({
  label,
  value,
  hint,
  className,
}: {
  label: string
  value: string
  hint?: string
  className?: string
}) {
  return (
    <div className="rounded-lg border border-border/60 bg-muted/15 px-3 py-2.5">
      <div className="text-[11px] text-muted-foreground">{label}</div>
      <div className={cn("mt-0.5 text-lg font-semibold tabular-nums tracking-tight", className)}>
        {value}
      </div>
      {hint ? <div className="mt-0.5 text-[10px] text-muted-foreground">{hint}</div> : null}
    </div>
  )
}

export default function BacktestPage() {
  const dates = useMemo(defaultDateRange, [])
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [strategyID, setStrategyID] = useState<number | null>(null)
  const [revisions, setRevisions] = useState<StrategyRevision[]>([])
  const [revisionID, setRevisionID] = useState(0)
  const [from, setFrom] = useState(dates.from)
  const [to, setTo] = useState(dates.to)
  const [runs, setRuns] = useState<BacktestRun[]>([])
  const [selectedID, setSelectedID] = useState<number | null>(null)
  const [run, setRun] = useState<BacktestRun | null>(null)
  const [orders, setOrders] = useState<BacktestOrder[]>([])
  const [daily, setDaily] = useState<BacktestDaily[]>([])
  const [loading, setLoading] = useState(true)
  const [loadingRun, setLoadingRun] = useState(false)
  const [running, setRunning] = useState(false)
  const [loadError, setLoadError] = useState("")

  const [initialCapital, setInitialCapital] = useState(1_000_000)
  const [equityPct, setEquityPct] = useState(33)
  const [maxTranches, setMaxTranches] = useState(2)
  const [maxPositions, setMaxPositions] = useState(3)
  const [maxHoldingDays, setMaxHoldingDays] = useState(5)
  const [fillMode, setFillMode] = useState("touch")
  const [maxPositionPct, setMaxPositionPct] = useState(100)
  const [maxTotalPct, setMaxTotalPct] = useState(100)
  const [allowAddOnEntryDay, setAllowAddOnEntryDay] = useState(false)
  const [slippage, setSlippage] = useState(0)
  const [completeness, setCompleteness] = useState(90)
  const [commission, setCommission] = useState(0.025)
  const [minCommission, setMinCommission] = useState(5)
  const [stamp, setStamp] = useState(0.05)
  const [transfer, setTransfer] = useState(0.001)
  const [entryRules, setEntryRules] = useState<RuleDraft[]>(() => [cloneRule(DEFAULT_ENTRY)])
  const [addRules, setAddRules] = useState<RuleDraft[]>(() => [cloneRule(DEFAULT_ADD)])
  const [reduceRules, setReduceRules] = useState<ReduceDraft[]>([])
  const [clearRules, setClearRules] = useState<ClearDraft[]>(() => [
    { rule: cloneRule(DEFAULT_EXIT_OPEN), at: "open" },
    { rule: cloneRule(DEFAULT_EXIT_CLOSE), at: "close" },
  ])

  const formConfig = useMemo(
    () =>
      buildConfig(
        {
          fillMode,
          initialCapital,
          equityPct,
          maxPositionPct,
          maxTotalPct,
          allowAddOnEntryDay,
          slippage,
          maxTranches,
          maxPositions,
          maxHoldingDays,
          completeness,
          commission,
          minCommission,
          stamp,
          transfer,
        },
        { entry: entryRules, add: addRules, reduce: reduceRules, clear: clearRules }
      ),
    [
      initialCapital,
      equityPct,
      maxTranches,
      maxPositions,
      maxHoldingDays,
      fillMode,
      maxPositionPct,
      maxTotalPct,
      allowAddOnEntryDay,
      slippage,
      completeness,
      commission,
      minCommission,
      stamp,
      transfer,
      entryRules,
      addRules,
      reduceRules,
      clearRules,
    ]
  )

  const loadRun = useCallback(
    async (id: number) => {
      setLoadingRun(true)
      try {
        const next = await getBacktest(id)
        setRun(next)
        if (next.status === "success" || next.status === "failed" || next.status === "cancelled") {
          const [nextOrders, nextDaily] = await Promise.all([
            getBacktestOrders(id),
            getBacktestDaily(id),
          ])
          setOrders(nextOrders)
          setDaily(nextDaily)
        }
      } catch (err) {
        toastApiError(err, "加载回测结果失败")
      } finally {
        setLoadingRun(false)
      }
    },
    []
  )

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [nextStrategies, nextRuns] = await Promise.all([
        listStrategies(),
        listBacktests(50),
      ])
      setStrategies(nextStrategies)
      setRuns(nextRuns)
      setLoadError("")
      const preferred =
        nextStrategies.find((s) => s.name.includes("连板")) ?? nextStrategies[0]
      setStrategyID((prev) => prev ?? preferred?.id ?? null)
      setSelectedID((prev) => prev ?? nextRuns[0]?.id ?? null)
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : "回测记录暂不可用")
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (strategyID == null) {
      setRevisions([])
      setRevisionID(0)
      return
    }
    let cancelled = false
    listRevisions(strategyID)
      .then((list) => {
        if (cancelled) return
        setRevisions(list)
        setRevisionID(list[0]?.id ?? 0)
      })
      .catch((err) => {
        if (!cancelled) toastApiError(err, "加载策略版本失败")
      })
    return () => {
      cancelled = true
    }
  }, [strategyID])

  useEffect(() => {
    if (selectedID == null) {
      setRun(null)
      setOrders([])
      setDaily([])
      return
    }
    void loadRun(selectedID)
  }, [selectedID, loadRun])

  useEffect(() => {
    if (!run || (run.status !== "pending" && run.status !== "running")) return
    const timer = window.setInterval(() => {
      void loadRun(run.id)
      void listBacktests(50)
        .then(setRuns)
        .catch(() => null)
    }, 2000)
    return () => window.clearInterval(timer)
  }, [run, loadRun])

  function resetRules() {
    setEntryRules([cloneRule(DEFAULT_ENTRY)])
    setAddRules([cloneRule(DEFAULT_ADD)])
    setReduceRules([])
    setClearRules([
      { rule: cloneRule(DEFAULT_EXIT_OPEN), at: "open" },
      { rule: cloneRule(DEFAULT_EXIT_CLOSE), at: "close" },
    ])
  }

  async function submit() {
    if (strategyID == null) {
      toast.error("请选择策略")
      return
    }
    if (from > to) {
      toast.error("开始日期不能晚于结束日期")
      return
    }
    setRunning(true)
    try {
      const next = await createBacktest({
        strategy_id: strategyID,
        revision_id: revisionID || undefined,
        from,
        to,
        config: formConfig,
      })
      setRuns((prev) => [next, ...prev.filter((r) => r.id !== next.id)])
      setSelectedID(next.id)
      toast.success("回测已创建，正在后台执行")
    } catch (err) {
      toastApiError(err, "创建回测失败")
    } finally {
      setRunning(false)
    }
  }

  async function cancel() {
    if (!run) return
    try {
      const next = await cancelBacktest(run.id)
      setRun(next)
      setRuns((prev) => prev.map((r) => (r.id === next.id ? next : r)))
      toast.success("已请求取消")
    } catch (err) {
      toastApiError(err, "取消失败")
    }
  }

  async function removeRun(id: number) {
    if (!window.confirm("删除这次回测记录？")) return
    try {
      await deleteBacktest(id)
      setRuns((prev) => prev.filter((r) => r.id !== id))
      if (selectedID === id) {
        setSelectedID(null)
        setRun(null)
        setOrders([])
        setDaily([])
      }
      toast.success("已删除")
    } catch (err) {
      toastApiError(err, "删除失败")
    }
  }

  const summary =
    run && run.status !== "pending" && run.status !== "running" ? run.summary : null
  const equity = useMemo(
    () =>
      daily.map((d) => ({
        date: d.date.slice(5),
        equity: d.equity,
        drawdown: d.drawdown * 100,
      })),
    [daily]
  )

  if (loading) {
    return (
      <div className="space-y-4">
        <ListSkeleton rows={6} />
      </div>
    )
  }

  if (loadError) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
        <PageHeader
          icon={FlaskConical}
          title="策略回测"
          description="可选的历史模拟，不会写入手动或自动指标。"
        />
        <EmptyState
          icon={AlertTriangle}
          title="回测记录暂不可用"
          description={loadError}
          action={
            <Button type="button" variant="outline" onClick={() => void load()}>
              <RefreshCw />
              重新加载
            </Button>
          }
        />
      </div>
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-xl:overflow-y-auto">
      <PageHeader
        icon={FlaskConical}
        title="策略回测"
        description="用历史完整窗口验证交易剧本：打板买入、按权益加仓、按条件卖出。结果是模拟数据，不混入手动或自动指标。"
        actions={
          <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCw />
            刷新记录
          </Button>
        }
      />

      <div className="grid min-h-0 flex-1 gap-4 xl:grid-cols-[360px_minmax(0,1fr)] xl:overflow-hidden max-xl:block max-xl:space-y-4">
        <div className="min-h-0 space-y-4 xl:overflow-y-auto xl:pr-1">
          <div className="rounded-xl border border-border/60 bg-card p-4 shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
            <div className="mb-3 flex items-center gap-2">
              <span className="grid size-7 place-items-center rounded-lg bg-muted text-muted-foreground">
                <ChartNoAxesCombined className="size-3.5" />
              </span>
              <div>
                <div className="text-sm font-semibold">回测配置</div>
                <div className="text-[11px] text-muted-foreground">默认打板加仓模板，首次运行可直接提交</div>
              </div>
            </div>

            <div className="grid gap-3">
              <div className="grid gap-1.5">
                <Label htmlFor="backtest-strategy">候选策略</Label>
                <select
                  id="backtest-strategy"
                  className="app-control w-full"
                  value={strategyID ?? ""}
                  onChange={(e) => setStrategyID(Number(e.target.value))}
                >
                  {strategies.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                      {s.is_active ? "" : "（停用）"}
                    </option>
                  ))}
                </select>
              </div>

              <div className="grid gap-1.5">
                <Label htmlFor="backtest-revision">策略版本</Label>
                <select
                  id="backtest-revision"
                  className="app-control w-full"
                  value={revisionID}
                  onChange={(e) => setRevisionID(Number(e.target.value))}
                >
                  <option value={0}>当前最新 IR</option>
                  {revisions.map((r) => (
                    <option key={r.id} value={r.id}>
                      #{r.id} · {r.changed_at.slice(0, 10)}
                    </option>
                  ))}
                </select>
              </div>

              <div className="grid grid-cols-2 gap-2">
                <div className="grid gap-1.5">
                  <Label>开始日期</Label>
                  <DatePicker value={from} onChange={setFrom} mode="entry" tradingOnly={false} compact />
                </div>
                <div className="grid gap-1.5">
                  <Label>结束日期</Label>
                  <DatePicker value={to} onChange={setTo} mode="entry" tradingOnly={false} compact />
                </div>
              </div>

              <div className="space-y-2 rounded-lg border border-border/60 bg-muted/10 p-2.5">
                <div className="flex items-center gap-2">
                  <span className="text-xs font-semibold">买卖引擎</span>
                  <span className="text-[10px] text-muted-foreground">条件可组合</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    className="ml-auto text-muted-foreground"
                    onClick={resetRules}
                    title="恢复默认买卖条件"
                    aria-label="恢复默认买卖条件"
                  >
                    <RotateCcw />
                  </Button>
                </div>
                <RuleList
                  title="建仓条件"
                  hint="按顺序命中即建仓；打板用「触及涨停价」"
                  rules={entryRules}
                  onChange={setEntryRules}
                  extra={(i) => sizeExtra(entryRules, setEntryRules, i)}
                />
                <RuleList
                  title="加仓条件"
                  hint={`最多 ${maxTranches} 笔`}
                  rules={addRules}
                  onChange={setAddRules}
                  extra={(i) => sizeExtra(addRules, setAddRules, i)}
                />
                <RuleList
                  title="减仓条件"
                  hint="按比例卖出可卖份额"
                  rules={reduceRules.map((r) => r.rule)}
                  onChange={(next) =>
                    setReduceRules(
                      next.map((r, i) => ({ rule: r, fraction: reduceRules[i]?.fraction ?? 0.5 }))
                    )
                  }
                  emptyText="空：不做减仓"
                  extra={(i) => (
                    <div className="flex items-center gap-1 text-[11px]">
                      <span className="text-muted-foreground">减仓比例</span>
                      <Input
                        type="number"
                        min={1}
                        max={100}
                        value={Math.round((reduceRules[i]?.fraction ?? 0.5) * 100)}
                        onChange={(e) =>
                          setReduceRules(
                            reduceRules.map((r, j) =>
                              j === i ? { ...r, fraction: Number(e.target.value) / 100 } : r
                            )
                          )
                        }
                        className="h-6 w-16"
                      />
                      <span className="text-muted-foreground">%</span>
                    </div>
                  )}
                />
                <RuleList
                  title="清仓条件"
                  hint="命中即清掉可卖份额"
                  rules={clearRules.map((r) => r.rule)}
                  onChange={(next) =>
                    setClearRules(
                      next.map((r, i) => ({ rule: r, at: clearRules[i]?.at ?? "intraday" }))
                    )
                  }
                  allowSealed
                  extra={(i) => (
                    <div className="flex items-center gap-1 text-[11px]">
                      <span className="text-muted-foreground">判断时点</span>
                      <select
                        className="app-control h-6 px-1 text-[11px]"
                        value={clearRules[i]?.at ?? "intraday"}
                        onChange={(e) =>
                          setClearRules(
                            clearRules.map((r, j) =>
                              j === i ? { ...r, at: e.target.value as ClearDraft["at"] } : r
                            )
                          )
                        }
                      >
                        <option value="intraday">盘中（按条件反解价格）</option>
                        <option value="open">开盘</option>
                        <option value="close">收盘</option>
                      </select>
                    </div>
                  )}
                />
                <p className="text-[10px] leading-4 text-muted-foreground">
                  组内按顺序首条命中生效；组间顺序：建仓 → 加仓 → 减仓 → 清仓。跌停或停牌卖不出时顺延。
                </p>
              </div>

              <details className="rounded-lg border border-border/60 bg-muted/10 px-3 py-2">
                <summary className="cursor-pointer text-xs font-medium text-muted-foreground">
                  资金、仓位与费用
                </summary>
                <div className="mt-3 grid grid-cols-2 gap-3">
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-capital" className="text-xs">初始资金</Label>
                    <Input
                      id="bt-capital"
                      type="number"
                      min={1}
                      value={initialCapital}
                      onChange={(e) => setInitialCapital(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-pct" className="text-xs">每次权益 %</Label>
                    <Input
                      id="bt-pct"
                      type="number"
                      min={1}
                      max={100}
                      value={equityPct}
                      onChange={(e) => setEquityPct(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-tranches" className="text-xs">同票最多买入</Label>
                    <Input
                      id="bt-tranches"
                      type="number"
                      min={1}
                      max={5}
                      value={maxTranches}
                      onChange={(e) => setMaxTranches(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-positions" className="text-xs">最大持仓数</Label>
                    <Input
                      id="bt-positions"
                      type="number"
                      min={1}
                      max={20}
                      value={maxPositions}
                      onChange={(e) => setMaxPositions(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-hold" className="text-xs">最长持有日</Label>
                    <Input
                      id="bt-hold"
                      type="number"
                      min={1}
                      max={30}
                      value={maxHoldingDays}
                      onChange={(e) => setMaxHoldingDays(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-complete" className="text-xs">完整度阈值 %</Label>
                    <Input
                      id="bt-complete"
                      type="number"
                      min={1}
                      max={100}
                      value={completeness}
                      onChange={(e) => setCompleteness(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-fill" className="text-xs">成交假设（打板）</Label>
                    <select
                      id="bt-fill"
                      value={fillMode}
                      onChange={(e) => setFillMode(e.target.value)}
                      className="app-control h-8"
                    >
                      <option value="touch">触及涨停价即成交</option>
                    </select>
                    <p className="text-[11px] text-muted-foreground">
                      当前仅支持「触及即成交」；开板回封、排队成交等模式后续开放，参数已随回测配置保存。
                    </p>
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-max-pos" className="text-xs">单票上限 %</Label>
                    <Input
                      id="bt-max-pos"
                      type="number"
                      min={1}
                      max={100}
                      value={maxPositionPct}
                      onChange={(e) => setMaxPositionPct(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-max-total" className="text-xs">总仓上限 %</Label>
                    <Input
                      id="bt-max-total"
                      type="number"
                      min={1}
                      max={100}
                      value={maxTotalPct}
                      onChange={(e) => setMaxTotalPct(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-slippage" className="text-xs">滑点 %</Label>
                    <Input
                      id="bt-slippage"
                      type="number"
                      step="0.01"
                      min={0}
                      value={slippage}
                      onChange={(e) => setSlippage(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <label className="col-span-2 flex items-center gap-2 text-xs text-muted-foreground">
                    <input
                      type="checkbox"
                      checked={allowAddOnEntryDay}
                      onChange={(e) => setAllowAddOnEntryDay(e.target.checked)}
                      className="size-3.5"
                    />
                    建仓当天允许加仓（默认关闭）
                  </label>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-commission" className="text-xs">佣金 %（双边）</Label>
                    <Input
                      id="bt-commission"
                      type="number"
                      step="0.001"
                      value={commission}
                      onChange={(e) => setCommission(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-min-commission" className="text-xs">最低佣金（元）</Label>
                    <Input
                      id="bt-min-commission"
                      type="number"
                      min={0}
                      value={minCommission}
                      onChange={(e) => setMinCommission(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-stamp" className="text-xs">印花税 %（卖出）</Label>
                    <Input
                      id="bt-stamp"
                      type="number"
                      step="0.001"
                      value={stamp}
                      onChange={(e) => setStamp(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-transfer" className="text-xs">过户费 %（双边）</Label>
                    <Input
                      id="bt-transfer"
                      type="number"
                      step="0.001"
                      value={transfer}
                      onChange={(e) => setTransfer(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                </div>
              </details>

              <div className="rounded-lg border border-border/60 bg-muted/15 px-3 py-2 text-[11px] leading-5 text-muted-foreground">
                触板且非一字/开盘涨停才成交；T+1 才能卖；跌停或停牌卖不出顺延。
                每次买入按当时权益的 {equityPct}% ，最多 {maxTranches} 笔。
              </div>

              <Button type="button" onClick={() => void submit()} disabled={running || strategies.length === 0}>
                {running ? <Loader2 className="animate-spin" /> : <Play />}
                运行回测
              </Button>
            </div>
          </div>

          <div className="rounded-xl border border-border/60 bg-card p-3 shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
            <div className="mb-2 flex items-center gap-2 text-xs font-medium">
              <History className="size-3.5 text-muted-foreground" />
              运行记录
              <span className="text-[11px] font-normal text-muted-foreground">共 {runs.length} 次</span>
            </div>
            {runs.length === 0 ? (
              <p className="px-1 py-3 text-xs text-muted-foreground">还没有回测记录。</p>
            ) : (
              <div className="max-h-64 space-y-1 overflow-y-auto pr-1">
                {runs.map((item) => (
                  <div
                    key={item.id}
                    className={cn(
                      "group flex items-center gap-2 rounded-lg border px-2.5 py-2 transition-colors",
                      selectedID === item.id
                        ? "border-primary/25 bg-primary/5"
                        : "border-transparent hover:bg-muted/40"
                    )}
                  >
                    <button
                      type="button"
                      className="min-w-0 flex-1 text-left"
                      onClick={() => setSelectedID(item.id)}
                    >
                      <div className="flex items-center gap-2 text-xs">
                        <span className={cn("rounded px-1.5 py-0.5 text-[10px]", statusClass(item.status))}>
                          {STATUS_LABEL[item.status]}
                        </span>
                        <span className="truncate font-medium">{item.strategy_name}</span>
                      </div>
                      <div className="mt-0.5 text-[10px] tabular-nums text-muted-foreground">
                        {item.from} ~ {item.to} · #{item.id}
                      </div>
                    </button>
                    <button
                      type="button"
                      className="rounded p-1 text-muted-foreground opacity-0 transition-opacity hover:bg-muted hover:text-destructive group-hover:opacity-100"
                      aria-label={`删除回测 #${item.id}`}
                      onClick={() => void removeRun(item.id)}
                    >
                      <Trash2 className="size-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>

        <div className="flex min-h-0 min-w-0 flex-col gap-4 xl:overflow-hidden">
          {!run ? (
            <div className="rounded-xl border border-border/60 bg-card py-16">
              <EmptyState
                icon={FlaskConical}
                title="选择或开始一次回测"
                description="左侧配置候选策略、区间与仓位，运行后在右侧查看资金曲线、胜率和交易明细。"
              />
            </div>
          ) : (
            <>
              <div className="shrink-0 rounded-xl border border-border/60 bg-card p-4 shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-semibold">{run.strategy_name}</span>
                      <span className={cn("rounded px-1.5 py-0.5 text-[10px]", statusClass(run.status))}>
                        {STATUS_LABEL[run.status]}
                      </span>
                      <span className="rounded border border-border/60 px-1.5 py-0.5 text-[10px] text-muted-foreground">
                        回测 · 模拟
                      </span>
                    </div>
                    <div className="mt-1 text-[11px] tabular-nums text-muted-foreground">
                      {run.from} ~ {run.to} · 修订 #{run.revision_id || "当前"} · 记录于{" "}
                      {run.created_at.replace("T", " ").slice(0, 16)}
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    {run.status === "pending" || run.status === "running" ? (
                      <Button type="button" variant="outline" size="sm" onClick={() => void cancel()}>
                        <X />
                        取消
                      </Button>
                    ) : null}
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void loadRun(run.id)}
                      disabled={loadingRun}
                    >
                      <RefreshCw className={loadingRun ? "animate-spin" : ""} />
                      刷新
                    </Button>
                  </div>
                </div>

                {run.status === "pending" || run.status === "running" ? (
                  <div className="mt-4 space-y-2">
                    <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                      <span>{run.current_step || "准备回测"}</span>
                      <span className="tabular-nums">
                        {run.progress_done}/{run.progress_total || "—"}
                      </span>
                    </div>
                    <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                      <div
                        className="h-full rounded-full bg-primary transition-all"
                        style={{
                          width: `${run.progress_total ? Math.min(100, (run.progress_done / run.progress_total) * 100) : 4}%`,
                        }}
                      />
                    </div>
                  </div>
                ) : null}

                {run.error ? (
                  <p className="mt-3 rounded-lg border border-destructive/25 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                    {run.error}
                  </p>
                ) : null}
                {summary?.warnings?.length ? (
                  <div className="mt-3 rounded-lg border border-amber-500/25 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400">
                    {summary.warnings.map((w) => (
                      <div key={w}>{w}</div>
                    ))}
                  </div>
                ) : null}

                <div className="mt-4 grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
                  <Metric
                    label="总收益"
                    value={summary ? fmtPct(summary.total_return * 100) : "—"}
                    className={summary ? toneClass(summary.total_return) : undefined}
                  />
                  <Metric
                    label="最大回撤"
                    value={summary ? `${(summary.max_drawdown * 100).toFixed(2)}%` : "—"}
                    className="text-amber-600 dark:text-amber-400"
                  />
                  <Metric
                    label="胜率"
                    value={summary ? `${summary.win_rate.toFixed(1)}%` : "—"}
                    hint={summary ? `${summary.win_count} 胜 / ${summary.loss_count} 负` : undefined}
                  />
                  <Metric
                    label="交易数"
                    value={summary ? String(summary.trade_count) : "—"}
                    hint={summary ? `信号 ${summary.signal_count}` : undefined}
                  />
                  <Metric
                    label="盈亏比"
                    value={summary ? summary.profit_factor.toFixed(2) : "—"}
                    hint={summary ? `平均持有 ${summary.avg_holding_days.toFixed(1)} 天` : undefined}
                  />
                  <Metric
                    label="期末权益"
                    value={summary ? `¥${fmtMoney(summary.final_equity)}` : "—"}
                    hint={summary ? `初始 ¥${fmtMoney(summary.initial_capital)}` : undefined}
                  />
                </div>

                {summary ? (
                  <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-muted-foreground">
                    <span>买入 {summary.buy_count}</span>
                    <span>加仓 {summary.add_count}</span>
                    <span>卖出 {summary.sell_count}</span>
                    <span>
                      封板延续 T+1 {summary.seal_continue_1}/{summary.seal_continue_1_total}
                    </span>
                    <span>
                      T+2 {summary.seal_continue_2}/{summary.seal_continue_2_total}
                    </span>
                    <span>平均收益 {fmtPct(summary.avg_return)}</span>
                    <span>中位收益 {fmtPct(summary.median_return)}</span>
                  </div>
                ) : null}
              </div>

              <div className="shrink-0 rounded-xl border border-border/60 bg-card p-4 shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
                <div className="mb-3 flex items-center justify-between gap-3">
                  <div className="text-sm font-semibold">资金曲线</div>
                  <div className="text-[11px] text-muted-foreground">
                    {daily.length > 0 ? `${daily.length} 个交易日` : "暂无数据"}
                  </div>
                </div>
                {equity.length === 0 ? (
                  <div className="flex min-h-40 items-center justify-center rounded-lg border border-dashed text-xs text-muted-foreground">
                    {run.status === "success"
                      ? "没有完整的 T/T+1/T+2 数据窗口，未产生权益曲线。"
                      : "回测运行中，完成后显示资金曲线。"}
                  </div>
                ) : (
                  <div className="h-64 w-full">
                    <ResponsiveContainer width="100%" height="100%">
                      <LineChart data={equity} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                        <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                        <XAxis dataKey="date" tick={{ fontSize: 10, fill: "var(--muted-foreground)" }} tickLine={false} axisLine={false} />
                        <YAxis
                          tick={{ fontSize: 10, fill: "var(--muted-foreground)" }}
                          tickLine={false}
                          axisLine={false}
                          tickFormatter={(v: number) => `${Math.round(v / 10000)}万`}
                          width={46}
                        />
                        <Tooltip
                          contentStyle={{
                            background: "var(--card)",
                            border: "1px solid var(--border)",
                            borderRadius: 8,
                            fontSize: 12,
                          }}
                          formatter={(value) => [`¥${fmtMoney(Number(value))}`, "权益"]}
                          labelFormatter={(label) => `交易日 ${String(label)}`}
                        />
                        <Line type="monotone" dataKey="equity" stroke="var(--chart-1)" strokeWidth={2} dot={false} />
                      </LineChart>
                    </ResponsiveContainer>
                  </div>
                )}
              </div>

              <div className="flex min-h-0 flex-1 flex-col rounded-xl border border-border/60 bg-card p-4 shadow-[0_1px_2px_rgb(0_0_0/0.03)]">
                <div className="mb-3 flex shrink-0 items-center justify-between gap-3">
                  <div className="text-sm font-semibold">成交明细</div>
                  <div className="text-[11px] text-muted-foreground">{orders.length} 条</div>
                </div>
                {orders.length === 0 ? (
                  <div className="flex min-h-0 flex-1 items-center justify-center rounded-lg border border-dashed py-8 text-center text-xs text-muted-foreground">
                    {run.status === "success" ? "没有成交。" : "暂无成交，等待回测完成。"}
                  </div>
                ) : (
                  <div className="min-h-0 flex-1 overflow-auto max-xl:max-h-[60vh]">
                    <table className="w-full min-w-[680px] text-sm">
                      <thead className="sticky top-0 z-10 bg-muted text-left text-[11px] uppercase text-muted-foreground">
                        <tr>
                          <th className="px-2.5 py-2 font-medium">日期</th>
                          <th className="px-2.5 py-2 font-medium">代码 / 名称</th>
                          <th className="px-2.5 py-2 font-medium">方向</th>
                          <th className="px-2.5 py-2 text-right font-medium">价格</th>
                          <th className="px-2.5 py-2 text-right font-medium">股数</th>
                          <th className="px-2.5 py-2 text-right font-medium">盈亏</th>
                          <th className="px-2.5 py-2 font-medium">原因</th>
                        </tr>
                      </thead>
                      <tbody>
                        {orders.map((o) => (
                          <tr key={o.id} className="border-b border-border/40 last:border-0">
                            <td className="px-2.5 py-2 tabular-nums text-muted-foreground">{o.date}</td>
                            <td className="px-2.5 py-2">
                              <span className="font-medium tabular-nums">{o.code}</span>
                              <span className="ml-2 text-muted-foreground">{o.name}</span>
                            </td>
                            <td className="px-2.5 py-2">
                              <span
                                className={cn(
                                  "rounded px-1.5 py-0.5 text-[11px]",
                                  o.side === "sell"
                                    ? "bg-amber-500/10 text-amber-600 dark:text-amber-400"
                                    : o.side === "add"
                                      ? "bg-sky-500/10 text-sky-600 dark:text-sky-400"
                                      : "bg-red-500/10 text-red-600 dark:text-red-400"
                                )}
                              >
                                {SIDE_LABEL[o.side] ?? o.side}
                              </span>
                            </td>
                            <td className="px-2.5 py-2 text-right tabular-nums">{o.price.toFixed(2)}</td>
                            <td className="px-2.5 py-2 text-right tabular-nums">{o.shares}</td>
                            <td className={cn("px-2.5 py-2 text-right tabular-nums", o.side === "sell" ? toneClass(o.pnl) : "text-muted-foreground")}>
                              {o.side === "sell" ? `${o.pnl >= 0 ? "+" : ""}${fmtMoney(o.pnl)}` : "—"}
                            </td>
                            <td className="px-2.5 py-2 text-[11px] text-muted-foreground">{o.reason}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                {summary && Object.keys(summary.skipped).length > 0 ? (
                  <div className="mt-3 flex shrink-0 flex-wrap items-center gap-1.5 border-t border-border/50 pt-3">
                    <span className="mr-1 text-[11px] text-muted-foreground">跳过</span>
                    {Object.entries(summary.skipped).map(([key, value]) => (
                      <span key={key} className="rounded border border-border/60 px-1.5 py-0.5 text-[10px] text-muted-foreground">
                        {SKIP_LABEL[key] ?? key} {value}
                      </span>
                    ))}
                  </div>
                ) : null}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  )
}

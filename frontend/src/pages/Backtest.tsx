import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import {
  AlertTriangle,
  ChartNoAxesCombined,
  ChevronDown,
  CircleHelp,
  FlaskConical,
  History,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Star,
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
  createBacktestVariants,
  createBacktestWalkForward,
  deleteBacktest,
  getBacktest,
  getBacktestDaily,
  getBacktestOrders,
  listBacktests,
  starBacktest,
  type BacktestConfig,
  type BacktestDaily,
  type BacktestOrder,
  type BacktestRun,
  type TradeActionRule,
  type TradeCondition,
  type TradeRule,
} from "@/api/backtests"
import { listRevisions, listStrategies, type Strategy, type StrategyRevision } from "@/api/strategies"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { StockDetailDialog } from "@/components/stock-detail-dialog"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select } from "@/components/ui/select"
import { daysAgoISO, lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { useIRSchema } from "@/hooks/use-ir-schema"
import {
  TRADE_OP_LABELS,
  boardLabel,
  defaultOpFor,
  defaultValueFor,
  defaultWindowFor,
  fieldKind,
  fieldOptionLabel,
  fieldsForDomain,
  findFieldMeta,
  normalizeValueForOp,
  type IRFieldMeta,
  type IRSchema,
} from "@/lib/condition-meta"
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

function fallbackFieldMeta(field: string): IRFieldMeta {
  return {
    id: field,
    label: field,
    value_type: "number",
    ops: ["eq", "neq"],
    domains: ["trade_trigger"],
    known_at: "intraday",
    window: false,
    window2: false,
    missing: "exclude",
    explain: "",
  }
}

function metaOf(schema: IRSchema | null | undefined, field: string): IRFieldMeta {
  return findFieldMeta(schema, field) ?? fallbackFieldMeta(field)
}

const DEFAULT_ENTRY: RuleDraft = {
  logic: "and",
  conditions: [{ field: "at_limit_up", op: "eq", value: true }],
}
const DEFAULT_ADD: RuleDraft = {
  logic: "and",
  conditions: [
    { field: "holding_days", op: "eq", value: 1 },
    { field: "prev_sealed", op: "eq", value: true },
    { field: "at_limit_up", op: "eq", value: true },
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
  const { schema, loading, error, reload } = useIRSchema()
  if (!schema) {
    return (
      <div className="flex flex-wrap items-center gap-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5 text-[11px] text-muted-foreground">
        <span>{loading ? "加载条件字段…" : `条件字段加载失败：${error || "未知错误"}`}</span>
        {!loading ? (
          <Button type="button" variant="outline" size="xs" onClick={() => void reload()}>
            重试
          </Button>
        ) : null}
      </div>
    )
  }
  const fields = fieldsForDomain(schema, "trade_trigger", { allowCloseOnly: Boolean(allowSealed) })
  const boards = schema.boards
  function update(index: number, patch: Partial<TradeCondition>) {
    const conditions = value.conditions.map((c, i) => (i === index ? { ...c, ...patch } : c))
    onChange({ ...value, conditions })
  }
  function remove(index: number) {
    onChange({ ...value, conditions: value.conditions.filter((_, i) => i !== index) })
  }
  function add() {
    const meta = fields.find((f) => f.id === "holding_days") ?? fields[0]
    if (!meta) return
    const op = defaultOpFor(meta, "trade")
    const cond: TradeCondition = {
      field: meta.id,
      op,
      value: defaultValueFor(meta, op, "trade", schema),
    }
    if (meta.window) cond.window = defaultWindowFor(meta, false)
    if (meta.window2) cond.window2 = defaultWindowFor(meta, true)
    onChange({ ...value, conditions: [...value.conditions, cond] })
  }
  return (
    <div className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <span className="text-xs font-medium">{title}</span>
        {actions ? <div className="ml-auto flex items-center gap-0.5">{actions}</div> : null}
        <Select
          size="xs"
          width="auto"
          className={actions ? "" : "ml-auto"}
          value={value.logic}
          onChange={(v) => onChange({ ...value, logic: v as "and" | "or" })}
          options={[
            { value: "and", label: "全部满足" },
            { value: "or", label: "任一满足" },
          ]}
          aria-label={`${title}逻辑`}
        />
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
            const meta = metaOf(schema, cond.field)
            const fieldOptions = fields.some((f) => f.id === meta.id) ? fields : [meta, ...fields]
            const kind = fieldKind(meta)
            const opOptions = meta.ops.map((op) => ({
              value: op,
              label: op === "between" ? "~" : op === "in" ? "∈" : (OPS_SHORT[op] ?? TRADE_OP_LABELS[op] ?? op),
            }))
            const valueControl =
              kind === "bool" ? (
                <Select
                  size="xs"
                  width="auto"
                  className="w-10 shrink-0"
                  value={String(cond.value)}
                  onChange={(v) => update(index, { value: v === "true" })}
                  options={[
                    { value: "true", label: "是" },
                    { value: "false", label: "否" },
                  ]}
                  aria-label={`${title}值`}
                />
              ) : kind === "board" ? (
                cond.op === "in" ? (
                  <div className="flex flex-wrap gap-1">
                    {boards.map((b) => {
                      const list = Array.isArray(cond.value) ? (cond.value as string[]) : []
                      const checked = list.includes(b.value)
                      return (
                        <label key={b.value} className="inline-flex items-center gap-0.5 text-[11px]">
                          <input
                            type="checkbox"
                            className="size-3 accent-primary"
                            checked={checked}
                            onChange={() => {
                              const next = checked ? list.filter((x) => x !== b.value) : [...list, b.value]
                              update(index, { value: next })
                            }}
                          />
                          {b.label}
                        </label>
                      )
                    })}
                  </div>
                ) : (
                  <Select
                    size="xs"
                    width="auto"
                    className="w-16 shrink-0"
                    value={typeof cond.value === "string" ? cond.value : boards[0]?.value ?? "main"}
                    onChange={(v) => update(index, { value: v })}
                    options={boards.map((b) => ({ value: b.value, label: b.label }))}
                    aria-label={`${title}板块`}
                  />
                )
              ) : kind === "enum" ? (
                <Select
                  size="xs"
                  width="auto"
                  className="w-20 shrink-0"
                  value={typeof cond.value === "string" ? cond.value : meta.options?.[0]?.value ?? ""}
                  onChange={(v) => update(index, { value: v })}
                  options={(meta.options ?? []).map((o) => ({ value: o.value, label: o.label }))}
                  aria-label={`${title}状态`}
                />
              ) : cond.op === "between" ? (
                <div className="flex min-w-0 items-center gap-0.5">
                  <input
                    type="number"
                    className="app-control h-6 w-10 shrink-0 px-0.5 text-center text-[11px] max-md:h-8"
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
                    className="app-control h-6 w-10 shrink-0 px-0.5 text-center text-[11px] max-md:h-8"
                    value={Array.isArray(cond.value) ? Number(cond.value[1]) : 0}
                    onChange={(e) => {
                      const arr = Array.isArray(cond.value) ? [...cond.value] : [0, 0]
                      arr[1] = Number(e.target.value)
                      update(index, { value: arr })
                    }}
                    aria-label={`${title}上限`}
                  />
                </div>
              ) : cond.op === "in" ? (
                <input
                  type="text"
                  className="app-control h-6 w-24 shrink-0 px-1 text-[11px] max-md:h-8 max-md:w-28"
                  placeholder="5,10"
                  value={(Array.isArray(cond.value) ? (cond.value as unknown[]) : []).join(",")}
                  onChange={(e) => {
                    const nums = e.target.value
                      .split(/[,，\s]+/)
                      .map((s) => Number(s))
                      .filter((n) => Number.isFinite(n))
                    update(index, { value: nums })
                  }}
                  aria-label={`${title}值`}
                />
              ) : (
                <input
                  type="number"
                  className="app-control h-6 w-10 shrink-0 px-0.5 text-center text-[11px] max-md:h-8"
                  value={typeof cond.value === "number" ? cond.value : 0}
                  onChange={(e) => update(index, { value: Number(e.target.value) })}
                  aria-label={`${title}值`}
                />
              )
            const fieldPicker = (
                <div
                  className={cn("flex shrink-0 items-center gap-0.5", meta.help ? "w-28" : "w-24")}
                  title={meta.help || meta.explain || meta.label}
                >
                  <Select
                    size="xs"
                    width="auto"
                    className="min-w-0 flex-1 px-1"
                    value={cond.field}
                    onChange={(v) => {
                      const next = metaOf(schema, v)
                      const op = defaultOpFor(next, "trade")
                      const patch: Partial<TradeCondition> = {
                        field: next.id,
                        op,
                        value: defaultValueFor(next, op, "trade", schema),
                      }
                      patch.window = next.window ? defaultWindowFor(next, false) : undefined
                      patch.window2 = next.window2 ? defaultWindowFor(next, true) : undefined
                      update(index, patch)
                    }}
                    options={fieldOptions.map((f) => ({ value: f.id, label: f.label }))}
                    valueLabel={fieldValueLabel(meta)}
                    aria-label={`${title}字段`}
                  />
                  {meta.help ? (
                    <span
                      className="inline-flex shrink-0 cursor-help items-center text-muted-foreground"
                      title={meta.help}
                      aria-label={meta.help}
                      role="img"
                    >
                      <CircleHelp className="size-3.5 max-md:size-5" />
                    </span>
                  ) : null}
                </div>
            )
            const windowPicker = (
              <>
                {meta.window ? (
                  meta.windows && meta.windows.length > 0 ? (
                    <span className="shrink-0" title={meta.window2 ? "短周期（例如 5日线）" : "均线周期"}>
                      <Select
                        size="xs"
                        width="auto"
                        className="shrink-0 px-1"
                        value={String(cond.window ?? defaultWindowFor(meta, false))}
                        onChange={(v) => update(index, { window: Number(v) })}
                        options={meta.windows.map((w) => ({ value: String(w), label: compactWindowLabel(w) }))}
                        aria-label={`${title}周期`}
                      />
                    </span>
                  ) : (
                    <input
                      type="number"
                      className="app-control h-6 w-12 shrink-0 px-1 text-[11px] max-md:h-8"
                      title="窗口交易日数"
                      value={cond.window ?? 10}
                      onChange={(e) => update(index, { window: Math.max(1, Math.min(250, Number(e.target.value) || 10)) })}
                      aria-label={`${title}窗口`}
                    />
                  )
                ) : null}
              </>
            )
            const window2Picker = (
              <>
                {meta.window2 ? (
                  meta.windows && meta.windows.length > 0 ? (
                    <span className="shrink-0" title="长周期（与短周期比较）">
                      <Select
                        size="xs"
                        width="auto"
                        className="shrink-0 px-1"
                        value={String(cond.window2 ?? defaultWindowFor(meta, true))}
                        onChange={(v) => update(index, { window2: Number(v) })}
                        options={meta.windows.map((w) => ({ value: String(w), label: compactWindowLabel(w) }))}
                        aria-label={`${title}第二周期`}
                      />
                    </span>
                  ) : (
                    <input
                      type="number"
                      className="app-control h-6 w-12 shrink-0 px-1 text-[11px] max-md:h-8"
                      title="第二个窗口交易日数"
                      value={cond.window2 ?? 20}
                      onChange={(e) => update(index, { window2: Math.max(1, Math.min(250, Number(e.target.value) || 20)) })}
                      aria-label={`${title}第二窗口`}
                    />
                  )
                ) : null}
              </>
            )
            const opPicker = (
                <Select
                  size="xs"
                  width="auto"
                  className="w-9 shrink-0 px-1"
                  value={cond.op}
                  onChange={(v) => update(index, { op: v, value: normalizeValueForOp(meta, v, cond.value, schema) })}
                  options={opOptions}
                  aria-label={`${title}操作符`}
                />
            )
            return (
              <div key={index} className="flex items-start gap-1">
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5">
                  {meta.window2 ? windowPicker : null}
                  {fieldPicker}
                  {!meta.window2 ? windowPicker : null}
                  {window2Picker}
                  {opPicker}
                {valueControl}
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  className="size-6 shrink-0 text-muted-foreground hover:text-destructive"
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
    <div className="space-y-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
      <div className="flex items-center gap-2">
        <span className="shrink-0 text-xs font-semibold">{title}</span>
        {hint ? (
          <span className="min-w-0 flex-1 truncate text-[10px] text-muted-foreground" title={hint}>
            {hint}
          </span>
        ) : null}
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="ml-auto shrink-0 text-muted-foreground"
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
      <Select
        size="xs"
        width="auto"
        value={size?.type ?? "default"}
        onChange={(t) => {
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
        options={[
          { value: "default", label: "默认" },
          { value: "pct", label: "权益比例" },
          { value: "amount", label: "固定金额" },
        ]}
      />
      {size ? (
        <>
          <Input
            type="number"
            min={1}
            className="h-6 w-20 max-md:h-8"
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

const ACTION_LABEL: Record<string, string> = {
  open: "建仓",
  add: "加仓",
  reduce: "减仓",
  clear: "清仓",
}

const AT_LABEL: Record<string, string> = {
  open: "开盘",
  close: "收盘",
}

const OPS_SHORT: Record<string, string> = {
  eq: "=",
  neq: "≠",
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  between: "介于",
  in: "属于",
}

function fmtCondValue(meta: IRFieldMeta, value: unknown, schema?: IRSchema | null): string {
  const kind = fieldKind(meta)
  if (kind === "bool") return value ? "是" : "否"
  if (kind === "board") return boardLabel(schema, String(value))
  if (kind === "enum") return fieldOptionLabel(meta, value)
  return String(value)
}

// describeTrigger renders a rule's conditions in the same words the editor
// uses, so the order list reads like a sentence instead of a rule id.
function describeTrigger(trigger: TradeRule | undefined, schema?: IRSchema | null): string {
  const conditions = trigger?.conditions ?? []
  if (conditions.length === 0) return "无额外条件"
  const parts = conditions.map((c) => {
    const meta = metaOf(schema, c.field)
    let label = meta.label
    if (c.field === "close_vs_ma_pct" && c.window) label = `股价相对${c.window}日均线(%)`
    else if (c.field === "ma_compare_pct" && c.window && c.window2) label = `${c.window}日线相对${c.window2}日线(%)`
    else if (c.field === "ma_vs_prev_ma_pct" && c.window) label = `${c.window}日均线相对昨日${c.window}日均线(%)`
    else if (c.field === "price_cross_up_ma" && c.window) label = `股价上穿${c.window}日均线`
    else if (c.field === "price_cross_down_ma" && c.window) label = `股价下穿${c.window}日均线`
    else if (c.field === "ma_cross_up" && c.window && c.window2) label = `${c.window}日线上穿${c.window2}日线`
    else if (c.field === "ma_cross_down" && c.window && c.window2) label = `${c.window}日线下穿${c.window2}日线`
    const op = OPS_SHORT[c.op] ?? TRADE_OP_LABELS[c.op] ?? c.op
    if (
      c.field === "ma_vs_prev_ma_pct" &&
      c.window &&
      ["gt", "gte", "lt", "lte"].includes(c.op) &&
      c.value === 0
    ) {
      return `${c.window}日均线 ${op} 昨日${c.window}日均线`
    }
    if (c.op === "between" && Array.isArray(c.value)) {
      return `${label} ${op} ${c.value[0]}~${c.value[1]}`
    }
    if (c.op === "in" && Array.isArray(c.value)) {
      return `${label} ${op} ${c.value.map((v) => fmtCondValue(meta, v, schema)).join("/")}`
    }
    return `${label} ${op} ${fmtCondValue(meta, c.value, schema)}`
  })
  return parts.join(trigger?.logic === "or" ? " 或 " : " 且 ")
}

function describeOrderReason(reason: string, rules: TradeActionRule[], schema?: IRSchema | null): string {
  const legacy: Record<string, string> = {
    entry_limit: "打板建仓",
    add_limit: "涨停加仓",
    exit_open: "开盘卖出",
    exit_close: "收盘卖出",
    range_end: "回测结束平仓",
    max_holding: "超过最长持有天数",
    stop_loss: "固定止损",
    take_profit: "固定止盈",
    trailing_stop: "移动止损（回撤）",
    time_stop: "时间止损",
    drawdown_stop: "账户回撤止损",
  }
  if (legacy[reason]) return legacy[reason]
  const m = /^rule:(.+?)(?:@(daily|minute))?$/.exec(reason)
  if (!m) return reason
  const rule = rules.find((r) => r.id === m[1])
  if (!rule) return reason
  const mode = m[2] === "minute" ? "（分钟）" : m[2] === "daily" ? "（日线）" : ""
  const at = rule.at ? ` · ${AT_LABEL[rule.at] ?? rule.at}` : ""
  return `${ACTION_LABEL[rule.action] ?? rule.action}${at}：${describeTrigger(rule.trigger, schema)}${mode}`
}

const VARIANT_LABEL: Record<string, string> = {
  fees_x2: "费用 ×2",
  slippage_x2: "滑点 ×2",
  delay_1d: "信号延迟 1 日",
  probability_discount: "成交概率 ×0.5",
  walk_forward: "滚动验证",
}

const WF_OBJECTIVE_LABEL: Record<string, string> = {
  total_return: "总收益",
  sharpe_ratio: "夏普比率",
  calmar_ratio: "卡玛比率",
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
  sold_today: "当日已卖出",
  limit_down_sell: "跌停/停牌卖不出",
  t1_locked: "T+1 锁定",
  reduce_too_small: "可减不足一手",
  max_tranches: "达到最大买入笔数",
  max_position: "达到单票上限",
  max_total: "达到总仓上限",
  no_fill: "未触及成交价",
  no_data: "缺少当日数据",
  day_broken_board: "当日炸板熔断",
  board_unfilled: "打板未成交",
  queue_timeout: "排队超时/撤单",
  liquidity_cap: "成交量参与率不足",
  max_order_amount: "超过单笔最大金额",
  max_order_shares: "超过单笔最大股数",
  capacity: "容量不足一手",
  daily_max_loss: "达到每日最大亏损",
  consecutive_losses: "达到最大连续亏损",
  daily_max_buy_amount: "达到每日买入金额上限",
  daily_max_buy_count: "达到每日买入笔数上限",
  min_cash_reserve: "低于最低现金保留",
  outside_entry_window: "不在开仓时间窗",
  price_deviation: "价格偏离过大",
  risk_per_trade_cap: "单笔风险仓位上限",
  missing_stop_distance: "缺少止损距离",
  missing_atr: "缺少 ATR 数据",
  volatility_target_cap: "波动率目标仓位上限",
  risk_sizing_invalid: "风险仓位参数无效",
  drawdown_stop: "账户回撤止损",
  stop_loss: "止损",
  take_profit: "止盈",
  trailing_stop: "移动止损",
  time_stop: "时间止损",
}

const SIDE_LABEL: Record<string, string> = {
  buy: "建仓",
  add: "加仓",
  reduce: "减仓",
  clear: "清仓",
  sell: "卖出",
}

const SIDE_TONE: Record<string, string> = {
  buy: "bg-error/10 text-error",
  add: "bg-info/10 text-info",
  reduce: "bg-warning/10 text-warning",
  clear: "bg-[var(--ui-surface-hover)] text-foreground",
  sell: "bg-[var(--ui-surface-hover)] text-foreground",
}

function defaultDateRange() {
  const to = lastTradingDayOnOrBefore(todayISO())
  return { from: lastTradingDayOnOrBefore(daysAgoISO(30)), to }
}

function buildConfig(
  form: {
    adjust: "none" | "qfq" | "hfq"
    benchmark: "none" | "hs300" | "zz500" | "zz1000" | "equal_weight"
    fillMode: string
    fillProbability: number
    queueMaxAttempts: number
    queueTimeoutMinutes: number
    queueMinTurnoverPct: number
    queueMaxTurnoverPct: number
    execLevel: "daily" | "minute" | "auto"
    execSignalMode: "next_day" | "minute_replay"
    initialCapital: number
    equityPct: number
    maxPositionPct: number
    maxTotalPct: number
    allowAddOnEntryDay: boolean
    slippage: number
    maxTranches: number
    maxPositions: number
    maxHoldingDays: number
    maxVolumeParticipationPct: number
    maxOrderAmount: number
    maxOrderShares: number
    partialFillMode: "allow" | "retry" | "cancel"
    impactCoef: number
    completeness: number
    minCoverage: number
    minuteFallback: "allow" | "forbid"
    commission: number
    minCommission: number
    stamp: number
    transfer: number
    failedBoardStop: boolean
    minBoardFills: number
    riskMaxTotal: number
    riskMaxPosition: number
    riskMaxPositions: number
    riskMinCashReserve: number
    riskDailyMaxBuyAmount: number
    riskDailyMaxBuyCount: number
    riskDailyMaxLoss: number
    riskMaxConsecutiveLosses: number
    riskMaxOrderAmount: number
    riskMaxOrderShares: number
    riskPriceDeviation: number
    riskNoOpenBefore: string
    riskNoOpenAfter: string
    posRiskPerTrade: number
    posStopLoss: number
    posTakeProfit: number
    posTrailingStop: number
    posTrailingActivation: number
    posATRPeriod: number
    posATRStopMultiplier: number
    posVolatilityTarget: number
    posTimeStopDays: number
    posDrawdownStop: number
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
    adjust: form.adjust,
    benchmark: form.benchmark,
    fill: {
      mode: form.fillMode,
      fill_probability: form.fillProbability / 100,
      queue_max_attempts: form.queueMaxAttempts,
      queue_timeout_minutes: form.queueTimeoutMinutes,
      queue_min_turnover_pct: form.queueMinTurnoverPct,
      queue_max_turnover_pct: form.queueMaxTurnoverPct,
    },
    execution: {
      level: form.execLevel,
      signal_mode: form.execSignalMode,
      max_volume_participation_pct: form.maxVolumeParticipationPct / 100,
      max_order_amount: form.maxOrderAmount,
      max_order_shares: form.maxOrderShares,
      partial_fill_mode: form.partialFillMode,
    },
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
      impact_coef: form.impactCoef / 100,
    },
    data: {
      completeness_ratio: form.completeness / 100,
      min_coverage_ratio: form.minCoverage / 100,
      minute_fallback: form.minuteFallback,
      require_limit_pool: true,
    },
    position_risk: {
      risk_per_trade_pct: form.posRiskPerTrade / 100,
      stop_loss_pct: form.posStopLoss / 100,
      take_profit_pct: form.posTakeProfit / 100,
      trailing_stop_pct: form.posTrailingStop / 100,
      trailing_activation_pct: form.posTrailingActivation / 100,
      atr_period: form.posATRPeriod,
      atr_stop_multiplier: form.posATRStopMultiplier,
      volatility_target_pct: form.posVolatilityTarget / 100,
      time_stop_days: form.posTimeStopDays,
      drawdown_stop_pct: form.posDrawdownStop / 100,
    },
    risk_config: {
      max_total_pct: form.riskMaxTotal / 100,
      max_position_pct: form.riskMaxPosition / 100,
      max_positions: form.riskMaxPositions,
      min_cash_reserve_pct: form.riskMinCashReserve / 100,
      daily_max_buy_amount: form.riskDailyMaxBuyAmount,
      daily_max_buy_count: form.riskDailyMaxBuyCount,
      daily_max_loss: form.riskDailyMaxLoss,
      max_consecutive_losses: form.riskMaxConsecutiveLosses,
      max_order_amount: form.riskMaxOrderAmount,
      max_order_shares: form.riskMaxOrderShares,
      price_deviation_pct: form.riskPriceDeviation,
      no_open_before: form.riskNoOpenBefore,
      no_open_after: form.riskNoOpenAfter,
    },
    intraday_guard: {
      failed_board_stop: form.failedBoardStop,
      min_board_fills: form.minBoardFills,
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

function compactWindowLabel(v: number): string {
  return `${v}日`
}

function shortFieldLabel(label: string, max = 5): string {
  const chars = Array.from(label)
  return chars.length > max ? `${chars.slice(0, max).join("")}...` : label
}

function fieldValueLabel(meta: IRFieldMeta): string {
  const plain = meta.label
    .replace(/[（(]%[）)]/g, "")
    .replace(/[（(]金叉[）)]/g, "")
    .replace(/[（(]死叉[）)]/g, "")
  // Dual-period MA fields put the period box first, so the middle field can
  // show its plain semantic name (e.g. 5日 均线相对均线 10日). Every actual
  // first condition box (including single-period fields) is capped at 5 chars.
  return meta.window2 ? plain : shortFieldLabel(plain)
}

function toneClass(v: number): string {
  if (v > 0) return "text-error"
  if (v < 0) return "text-success"
  return "text-foreground"
}

function statusClass(status: BacktestRun["status"]): string {
  switch (status) {
    case "success":
      return "bg-success/10 text-success"
    case "failed":
      return "bg-destructive/10 text-destructive"
    case "cancelled":
      return "bg-muted text-muted-foreground"
    default:
      return "bg-info/10 text-info"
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
    <div className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-1.5 md:px-3 md:py-2.5">
      <div className="text-[10px] text-muted-foreground md:text-[11px]">{label}</div>
      <div className={cn("mt-0.5 text-base font-semibold tabular-nums tracking-tight md:text-lg", className)}>
        {value}
      </div>
      {hint ? <div className="mt-0.5 hidden text-[9px] text-muted-foreground md:block md:text-[10px]">{hint}</div> : null}
    </div>
  )
}

function sortRuns(list: BacktestRun[]): BacktestRun[] {
  return [...list].sort((a, b) => Number(b.starred) - Number(a.starred) || b.id - a.id)
}

export default function BacktestPage() {
  const { schema: irSchema } = useIRSchema()
  const dates = useMemo(defaultDateRange, [])
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [strategyID, setStrategyID] = useState<number | null>(null)
  const [revisions, setRevisions] = useState<StrategyRevision[]>([])
  const [revisionID, setRevisionID] = useState(0)
  const [from, setFrom] = useState(dates.from)
  const [to, setTo] = useState(dates.to)
  const [runs, setRuns] = useState<BacktestRun[]>([])
  const [selectedID, setSelectedID] = useState<number | null>(null)
  const [mobilePanel, setMobilePanel] = useState<"config" | "history" | null>(null)
  const [mobileOrderLimit, setMobileOrderLimit] = useState(12)
  const [expandedOrderId, setExpandedOrderId] = useState<number | null>(null)
  const [run, setRun] = useState<BacktestRun | null>(null)
  const [variantBase, setVariantBase] = useState<BacktestRun | null>(null)
  const [creatingVariants, setCreatingVariants] = useState(false)
  const [walkForwardOpen, setWalkForwardOpen] = useState(false)
  const [wfTrainDays, setWfTrainDays] = useState(60)
  const [wfTestDays, setWfTestDays] = useState(20)
  const [wfStepDays, setWfStepDays] = useState(20)
  const [wfObjective, setWfObjective] = useState<"total_return" | "sharpe_ratio" | "calmar_ratio">("total_return")
  const [creatingWalkForward, setCreatingWalkForward] = useState(false)
  const [orders, setOrders] = useState<BacktestOrder[]>([])
  const [daily, setDaily] = useState<BacktestDaily[]>([])
  const [chartMode, setChartMode] = useState<"return" | "equity">("return")
  const [ruleTab, setRuleTab] = useState<"entry" | "add" | "reduce" | "clear">("entry")
  const [loading, setLoading] = useState(true)
  const [loadingRun, setLoadingRun] = useState(false)
  const [running, setRunning] = useState(false)
  const [deletingRun, setDeletingRun] = useState(false)
  const [starringRunID, setStarringRunID] = useState<number | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<BacktestRun | null>(null)
  const [loadError, setLoadError] = useState("")
  const [stock, setStock] = useState<{ code: string; date: string } | null>(null)

  const [initialCapital, setInitialCapital] = useState(100_000)
  const [equityPct, setEquityPct] = useState(33)
  const [maxTranches, setMaxTranches] = useState(2)
  const [maxPositions, setMaxPositions] = useState(3)
  const [maxHoldingDays, setMaxHoldingDays] = useState(5)
  const [adjustMode, setAdjustMode] = useState<"none" | "qfq" | "hfq">("qfq")
  const [benchmark, setBenchmark] = useState<"none" | "hs300" | "zz500" | "zz1000" | "equal_weight">("hs300")
  const [fillMode, setFillMode] = useState("probability")
  const [fillProbability, setFillProbability] = useState(70)
  const [queueMaxAttempts, setQueueMaxAttempts] = useState(1)
  const [queueTimeoutMinutes, setQueueTimeoutMinutes] = useState(30)
  const [queueMinTurnoverPct, setQueueMinTurnoverPct] = useState(0)
  const [queueMaxTurnoverPct, setQueueMaxTurnoverPct] = useState(0)
  const [execLevel, setExecLevel] = useState<"daily" | "minute" | "auto">("auto")
  const [execSignalMode, setExecSignalMode] = useState<"next_day" | "minute_replay">("next_day")
  const [maxPositionPct, setMaxPositionPct] = useState(100)
  const [maxTotalPct, setMaxTotalPct] = useState(100)
  const [allowAddOnEntryDay, setAllowAddOnEntryDay] = useState(false)
  const [failedBoardStop, setFailedBoardStop] = useState(false)
  const [minBoardFills, setMinBoardFills] = useState(1)
  const [riskMaxTotal, setRiskMaxTotal] = useState(0)
  const [riskMaxPosition, setRiskMaxPosition] = useState(0)
  const [riskMaxPositions, setRiskMaxPositions] = useState(0)
  const [riskMinCashReserve, setRiskMinCashReserve] = useState(0)
  const [riskDailyMaxBuyAmount, setRiskDailyMaxBuyAmount] = useState(0)
  const [riskDailyMaxBuyCount, setRiskDailyMaxBuyCount] = useState(0)
  const [riskDailyMaxLoss, setRiskDailyMaxLoss] = useState(0)
  const [riskMaxConsecutiveLosses, setRiskMaxConsecutiveLosses] = useState(0)
  const [riskMaxOrderAmount, setRiskMaxOrderAmount] = useState(0)
  const [riskMaxOrderShares, setRiskMaxOrderShares] = useState(0)
  const [riskPriceDeviation, setRiskPriceDeviation] = useState(0)
  const [riskNoOpenBefore, setRiskNoOpenBefore] = useState("")
  const [riskNoOpenAfter, setRiskNoOpenAfter] = useState("")
  const [posRiskPerTrade, setPosRiskPerTrade] = useState(0)
  const [posStopLoss, setPosStopLoss] = useState(0)
  const [posTakeProfit, setPosTakeProfit] = useState(0)
  const [posTrailingStop, setPosTrailingStop] = useState(0)
  const [posTrailingActivation, setPosTrailingActivation] = useState(0)
  const [posATRPeriod, setPosATRPeriod] = useState(14)
  const [posATRStopMultiplier, setPosATRStopMultiplier] = useState(0)
  const [posVolatilityTarget, setPosVolatilityTarget] = useState(0)
  const [posTimeStopDays, setPosTimeStopDays] = useState(0)
  const [posDrawdownStop, setPosDrawdownStop] = useState(0)
  const [slippage, setSlippage] = useState(0)
  const [impactCoef, setImpactCoef] = useState(0)
  const [maxVolumeParticipationPct, setMaxVolumeParticipationPct] = useState(0)
  const [maxOrderAmount, setMaxOrderAmount] = useState(0)
  const [maxOrderShares, setMaxOrderShares] = useState(0)
  const [partialFillMode, setPartialFillMode] = useState<"allow" | "retry" | "cancel">("allow")
  const [completeness, setCompleteness] = useState(90)
  const [minCoverage, setMinCoverage] = useState(0)
  const [minuteFallback, setMinuteFallback] = useState<"allow" | "forbid">("forbid")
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

  const runRules = useMemo<TradeActionRule[]>(() => run?.config?.rules ?? [], [run])

  // B/S/T marks for the stock opened from the order list: buy-only → B,
  // sell-only → S, both on the same day → T.
  const stockMarkers = useMemo(() => {
    if (!stock) return []
    const byDate = new Map<string, { buy: boolean; sell: boolean }>()
    for (const o of orders) {
      if (o.code !== stock.code) continue
      const hit = byDate.get(o.date) ?? { buy: false, sell: false }
      if (o.side === "buy" || o.side === "add") hit.buy = true
      if (o.side === "sell" || o.side === "reduce" || o.side === "clear") hit.sell = true
      byDate.set(o.date, hit)
    }
    return Array.from(byDate.entries()).map(([date, v]) => ({
      date,
      label: v.buy && v.sell ? ("T" as const) : v.buy ? ("B" as const) : ("S" as const),
    }))
  }, [stock, orders])

  const formConfig = useMemo(
    () =>
      buildConfig(
        {
          adjust: adjustMode,
          benchmark,
          fillMode,
          fillProbability,
          queueMaxAttempts,
          queueTimeoutMinutes,
          queueMinTurnoverPct,
          queueMaxTurnoverPct,
          execLevel,
          execSignalMode,
          initialCapital,
          equityPct,
          maxPositionPct,
          maxTotalPct,
          allowAddOnEntryDay,
          slippage,
          maxTranches,
          maxPositions,
          maxHoldingDays,
          maxVolumeParticipationPct,
          maxOrderAmount,
          maxOrderShares,
          partialFillMode,
          impactCoef,
          completeness,
          minCoverage,
          minuteFallback,
          commission,
          minCommission,
          stamp,
          transfer,
          failedBoardStop,
          minBoardFills,
          riskMaxTotal,
          riskMaxPosition,
          riskMaxPositions,
          riskMinCashReserve,
          riskDailyMaxBuyAmount,
          riskDailyMaxBuyCount,
          riskDailyMaxLoss,
          riskMaxConsecutiveLosses,
          riskMaxOrderAmount,
          riskMaxOrderShares,
          riskPriceDeviation,
          riskNoOpenBefore,
          riskNoOpenAfter,
          posRiskPerTrade,
          posStopLoss,
          posTakeProfit,
          posTrailingStop,
          posTrailingActivation,
          posATRPeriod,
          posATRStopMultiplier,
          posVolatilityTarget,
          posTimeStopDays,
          posDrawdownStop,
        },
        { entry: entryRules, add: addRules, reduce: reduceRules, clear: clearRules }
      ),
    [
      initialCapital,
      equityPct,
      maxTranches,
      maxPositions,
      maxHoldingDays,
      maxVolumeParticipationPct,
      maxOrderAmount,
      maxOrderShares,
      partialFillMode,
      impactCoef,
      fillMode,
      fillProbability,
      queueMaxAttempts,
      queueTimeoutMinutes,
      queueMinTurnoverPct,
      queueMaxTurnoverPct,
      execLevel,
      execSignalMode,
      maxPositionPct,
      maxTotalPct,
      allowAddOnEntryDay,
      slippage,
      completeness,
      minCoverage,
      minuteFallback,
      commission,
      minCommission,
      stamp,
      transfer,
      failedBoardStop,
      minBoardFills,
      adjustMode,
      benchmark,
      riskMaxTotal,
      riskMaxPosition,
      riskMaxPositions,
      riskMinCashReserve,
      riskDailyMaxBuyAmount,
      riskDailyMaxBuyCount,
      riskDailyMaxLoss,
      riskMaxConsecutiveLosses,
      riskMaxOrderAmount,
      riskMaxOrderShares,
      riskPriceDeviation,
      riskNoOpenBefore,
      riskNoOpenAfter,
      posRiskPerTrade,
      posStopLoss,
      posTakeProfit,
      posTrailingStop,
      posTrailingActivation,
      posATRPeriod,
      posATRStopMultiplier,
      posVolatilityTarget,
      posTimeStopDays,
      posDrawdownStop,
      entryRules,
      addRules,
      reduceRules,
      clearRules,
    ]
  )

  const loadSeq = useRef(0)
  const loadedRunID = useRef<number | null>(null)

  const loadRun = useCallback(
    async (id: number) => {
      const seq = ++loadSeq.current
      // Switching records must not keep showing the previous run's curve while
      // the new result loads, and a pending/running run has no daily rows yet.
      if (loadedRunID.current !== id) {
        loadedRunID.current = id
        setOrders([])
        setDaily([])
      }
      setLoadingRun(true)
      try {
        const next = await getBacktest(id)
        let nextBase: BacktestRun | null = null
        if (next.parent_run_id && next.variant_kind !== "walk_forward") {
          try {
            nextBase = await getBacktest(next.parent_run_id)
          } catch {
            nextBase = null
          }
        }
        if (seq !== loadSeq.current) return
        let nextOrders: BacktestOrder[] = []
        let nextDaily: BacktestDaily[] = []
        if (next.status === "success" || next.status === "failed" || next.status === "cancelled") {
          ;[nextOrders, nextDaily] = await Promise.all([
            getBacktestOrders(id),
            getBacktestDaily(id),
          ])
          if (seq !== loadSeq.current) return
        }
        setRun(next)
        setVariantBase(nextBase)
        setOrders(nextOrders)
        setDaily(nextDaily)
      } catch (err) {
        if (seq === loadSeq.current) toastApiError(err, "加载回测结果失败")
      } finally {
        if (seq === loadSeq.current) setLoadingRun(false)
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
    setMobileOrderLimit(12)
    setExpandedOrderId(null)
  }, [run?.id])

  useEffect(() => {
    if (selectedID == null) {
      loadedRunID.current = null
      setRun(null)
      setVariantBase(null)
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

  async function toggleStar(item: BacktestRun) {
    if (starringRunID != null) return
    setStarringRunID(item.id)
    try {
      const next = await starBacktest(item.id, !item.starred)
      setRuns((prev) => sortRuns(prev.map((r) => (r.id === next.id ? next : r))))
      setRun((prev) => (prev && prev.id === next.id ? next : prev))
      toast.success(next.starred ? "已收藏回测" : "已取消收藏")
    } catch (err) {
      toastApiError(err, "更新星标失败")
    } finally {
      setStarringRunID(null)
    }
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
    if (execSignalMode === "minute_replay" && execLevel === "daily") {
      toast.error("分钟逐分钟重放必须选择分钟或自动撮合级别")
      return
    }
    if (!Number.isFinite(minCoverage) || minCoverage < 0 || minCoverage > 100) {
      toast.error("最低覆盖比例必须在 0～100% 之间")
      return
    }
    if (!Number.isFinite(maxVolumeParticipationPct) || maxVolumeParticipationPct < 0 || maxVolumeParticipationPct > 100) {
      toast.error("成交量参与率上限必须在 0～100% 之间")
      return
    }
    if (!Number.isFinite(maxOrderAmount) || maxOrderAmount < 0 || !Number.isFinite(maxOrderShares) || maxOrderShares < 0) {
      toast.error("单笔最大金额/股数不能为负")
      return
    }
    if (!Number.isFinite(impactCoef) || impactCoef < 0 || impactCoef > 100) {
      toast.error("冲击成本系数必须在 0～100% 之间")
      return
    }
    if (!Number.isFinite(fillProbability) || fillProbability < 0 || fillProbability > 100) {
      toast.error("成交概率必须在 0～100% 之间")
      return
    }
    if (!Number.isFinite(queueMaxAttempts) || queueMaxAttempts < 1 || queueMaxAttempts > 100) {
      toast.error("排队最大尝试次数必须在 1～100 之间")
      return
    }
    if (!Number.isFinite(queueTimeoutMinutes) || queueTimeoutMinutes < 0 || queueTimeoutMinutes > 1440) {
      toast.error("排队超时时间必须在 0～1440 分钟之间")
      return
    }
    for (const [label, value] of [
      ["账户总仓上限", riskMaxTotal],
      ["账户单票上限", riskMaxPosition],
      ["最低现金保留", riskMinCashReserve],
      ["价格偏离阈值", riskPriceDeviation],
    ] as const) {
      if (!Number.isFinite(value) || value < 0 || value > 100) {
        toast.error(`${label}必须在 0～100% 之间`)
        return
      }
    }
    if (
      !Number.isFinite(riskMaxPositions) || riskMaxPositions < 0 ||
      !Number.isFinite(riskDailyMaxBuyAmount) || riskDailyMaxBuyAmount < 0 ||
      !Number.isFinite(riskDailyMaxBuyCount) || riskDailyMaxBuyCount < 0 ||
      !Number.isFinite(riskDailyMaxLoss) || riskDailyMaxLoss < 0 ||
      !Number.isFinite(riskMaxConsecutiveLosses) || riskMaxConsecutiveLosses < 0 ||
      !Number.isFinite(riskMaxOrderAmount) || riskMaxOrderAmount < 0 ||
      !Number.isFinite(riskMaxOrderShares) || riskMaxOrderShares < 0
    ) {
      toast.error("账户风控次数与金额不能为负")
      return
    }
    const hhmmRe = /^([01]\d|2[0-3]):[0-5]\d$/
    if ((riskNoOpenBefore && !hhmmRe.test(riskNoOpenBefore)) || (riskNoOpenAfter && !hhmmRe.test(riskNoOpenAfter))) {
      toast.error("开仓时间窗格式必须为 HH:MM")
      return
    }
    if (riskNoOpenBefore && riskNoOpenAfter && riskNoOpenAfter < riskNoOpenBefore) {
      toast.error("开仓结束时间不能早于开始时间")
      return
    }
    for (const [label, value] of [
      ["单笔风险比例", posRiskPerTrade],
      ["固定止损", posStopLoss],
      ["固定止盈", posTakeProfit],
      ["移动止损", posTrailingStop],
      ["移动止损激活", posTrailingActivation],
      ["波动率目标", posVolatilityTarget],
      ["账户回撤止损", posDrawdownStop],
    ] as const) {
      if (!Number.isFinite(value) || value < 0 || value > 100) {
        toast.error(`${label}必须在 0～100% 之间`)
        return
      }
    }
    if (
      !Number.isFinite(posATRPeriod) || posATRPeriod < 0 || posATRPeriod > 250 ||
      !Number.isFinite(posATRStopMultiplier) || posATRStopMultiplier < 0 || posATRStopMultiplier > 100 ||
      !Number.isFinite(posTimeStopDays) || posTimeStopDays < 0 || posTimeStopDays > 1000
    ) {
      toast.error("ATR 周期/止损倍数或时间止损天数不合法")
      return
    }
    if (
      !Number.isFinite(queueMinTurnoverPct) ||
      !Number.isFinite(queueMaxTurnoverPct) ||
      queueMinTurnoverPct < 0 ||
      queueMaxTurnoverPct < 0 ||
      queueMinTurnoverPct > 100 ||
      queueMaxTurnoverPct > 100 ||
      (queueMaxTurnoverPct > 0 && queueMinTurnoverPct > queueMaxTurnoverPct)
    ) {
      toast.error("排队换手率区间必须合法且下限不大于上限")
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
      setRuns((prev) => sortRuns([next, ...prev.filter((r) => r.id !== next.id)]))
      setSelectedID(next.id)
      setMobilePanel(null)
      toast.success("回测已创建，正在后台执行")
    } catch (err) {
      toastApiError(err, "创建回测失败")
    } finally {
      setRunning(false)
    }
  }

  async function createVariants() {
    if (!run || run.status !== "success" || creatingVariants) return
    setCreatingVariants(true)
    try {
      const res = await createBacktestVariants(run.id)
      const list = await listBacktests(50)
      setRuns(list)
      toast.success(`已创建 ${res.items.length} 个压力变体，后台顺序执行`)
    } catch (err) {
      toastApiError(err, "创建压力变体失败")
    } finally {
      setCreatingVariants(false)
    }
  }

  async function createWalkForward() {
    if (!run || run.status !== "success" || creatingWalkForward) return
    if (
      !Number.isInteger(wfTrainDays) || wfTrainDays < 1 ||
      !Number.isInteger(wfTestDays) || wfTestDays < 1 ||
      !Number.isInteger(wfStepDays) || wfStepDays < 1
    ) {
      toast.error("训练、测试与步长必须为正整数交易日")
      return
    }
    if (wfStepDays < wfTestDays) {
      toast.error("步长不能小于测试窗口（避免样本外窗口重叠）")
      return
    }
    setCreatingWalkForward(true)
    try {
      const next = await createBacktestWalkForward(run.id, {
        train_days: wfTrainDays,
        test_days: wfTestDays,
        step_days: wfStepDays,
        objective: wfObjective,
      })
      setRuns((prev) => sortRuns([next, ...prev.filter((r) => r.id !== next.id)]))
      setSelectedID(next.id)
      setWalkForwardOpen(false)
      toast.success("滚动验证已创建，正在后台执行")
    } catch (err) {
      toastApiError(err, "创建滚动验证失败")
    } finally {
      setCreatingWalkForward(false)
    }
  }

  async function cancel() {
    if (!run) return
    try {
      const next = await cancelBacktest(run.id)
      setRun(next)
      setRuns((prev) => sortRuns(prev.map((r) => (r.id === next.id ? next : r))))
      toast.success("已请求取消")
    } catch (err) {
      toastApiError(err, "取消失败")
    }
  }

  async function removeRun(id: number) {
    setDeletingRun(true)
    try {
      await deleteBacktest(id)
      setRuns((prev) => prev.filter((r) => r.id !== id))
      if (selectedID === id) {
        loadedRunID.current = null
        setSelectedID(null)
        setRun(null)
        setOrders([])
        setDaily([])
      }
      setDeleteTarget(null)
      toast.success("已删除")
    } catch (err) {
      toastApiError(err, "删除失败")
    } finally {
      setDeletingRun(false)
    }
  }

  const summary =
    run && run.status !== "pending" && run.status !== "running" ? run.summary : null
  const equity = useMemo(() => {
    // Only the selected record's window: a stale response or an older run's
    // rows must never stretch the curve beyond from~to.
    const fromDate = run?.from?.slice(0, 10) ?? ""
    const toDate = run?.to?.slice(0, 10) ?? ""
    const base = summary?.initial_capital ?? run?.config?.size?.initial_capital ?? 0
    return daily
      .filter((d) => (!fromDate || d.date >= fromDate) && (!toDate || d.date <= toDate))
      .map((d) => ({
        date: d.date,
        equity: d.equity,
        return_pct: base > 0 ? ((d.equity - base) / base) * 100 : 0,
        benchmark_return_pct: typeof d.benchmark_return === "number" ? d.benchmark_return * 100 : undefined,
        benchmark_equity: typeof d.benchmark_equity === "number" ? d.benchmark_equity : undefined,
        excess_return_pct: typeof d.excess_return === "number" ? d.excess_return * 100 : undefined,
        drawdown: d.drawdown * 100,
      }))
  }, [daily, run, summary])
  const hasBenchmarkCurve = useMemo(
    () => equity.some((e) => typeof e.benchmark_return_pct === "number" || typeof e.benchmark_equity === "number"),
    [equity]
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
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-xl:overflow-y-auto max-md:flex-none max-md:gap-3 max-md:overflow-visible">
      <PageHeader
        icon={FlaskConical}
        title="策略回测"
        description="用历史完整窗口验证交易剧本：打板买入、按权益加仓、按条件卖出。结果是模拟数据，不混入手动或自动指标。"
        hideOnMobile
        actions={
          <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCw />
            刷新记录
          </Button>
        }
      />

      <div className="grid grid-cols-2 gap-2 md:hidden">
        <Button type="button" className="h-9" onClick={() => setMobilePanel("config")}>
          <Play />
          新建回测
        </Button>
        <Button
          type="button"
          variant="outline"
          className="h-9"
          onClick={() => setMobilePanel("history")}
        >
          <History />
          运行记录{runs.length > 0 ? ` · ${runs.length}` : ""}
        </Button>
      </div>

      <div className="grid min-h-0 flex-1 gap-4 xl:grid-cols-[360px_minmax(0,1fr)] xl:overflow-hidden max-xl:block max-xl:space-y-4 max-md:flex-none max-md:space-y-3">
        <div className="min-h-0 min-w-0 space-y-4 xl:overflow-x-hidden xl:overflow-y-auto xl:pr-1 max-md:contents">
          <div
            className={cn(
              mobilePanel === "config"
                ? "max-md:fixed max-md:inset-0 max-md:z-30 max-md:block max-md:h-dvh max-md:overflow-y-auto max-md:bg-[var(--ui-bg)] max-md:p-3 max-md:pb-[calc(env(safe-area-inset-bottom)+1rem)]"
                : "max-md:hidden"
            )}
          >
            <div className="sticky top-0 z-10 -mx-3 mb-3 flex items-center justify-between border-b bg-background px-3 py-2 md:hidden">
              <span className="text-sm font-semibold">新建回测</span>
              <Button type="button" variant="ghost" size="sm" onClick={() => setMobilePanel(null)}>
                关闭
              </Button>
            </div>
          <div className="rounded-[20px] border border-border bg-card backdrop-blur-xl p-3 shadow-[var(--gx-shadow-xs)] max-md:rounded-none max-md:border-0 max-md:bg-transparent max-md:p-0 max-md:shadow-none">
            <div className="mb-3 hidden items-center gap-2 md:flex">
              <span className="grid size-7 place-items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] text-muted-foreground">
                <ChartNoAxesCombined className="size-3.5 max-md:size-5" />
              </span>
              <div>
                <div className="text-sm font-semibold">回测配置</div>
                <div className="text-[11px] text-muted-foreground">默认打板加仓模板，首次运行可直接提交</div>
              </div>
            </div>

            <div className="grid gap-3">
              <div className="grid grid-cols-2 gap-2">
                <div className="grid min-w-0 gap-1.5">
                  <Label htmlFor="backtest-strategy" className="text-xs">候选策略</Label>
                  <Select
                    id="backtest-strategy"
                    value={strategyID == null ? "" : String(strategyID)}
                    onChange={(v) => setStrategyID(Number(v))}
                    placeholder="选择策略"
                    options={strategies.map((s) => ({
                      value: String(s.id),
                      label: `${s.name}${s.is_active ? "" : "（停用）"}`,
                    }))}
                  />
                </div>

                <div className="grid min-w-0 gap-1.5">
                  <Label htmlFor="backtest-revision" className="text-xs">策略版本</Label>
                  <Select
                    id="backtest-revision"
                    value={String(revisionID)}
                    onChange={(v) => setRevisionID(Number(v))}
                    options={[
                      { value: "0", label: "当前最新 IR" },
                      ...revisions.map((r) => ({
                        value: String(r.id),
                        label: `#${r.id} · ${r.changed_at.slice(0, 10)}`,
                      })),
                    ]}
                  />
                </div>
              </div>

              <div className="grid gap-1.5">
                <Label className="text-xs">回测区间</Label>
                <div
                  className="flex h-8 max-md:h-9 w-full items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] px-0.5"
                  role="group"
                  aria-label="回测日期范围"
                >
                  <DatePicker
                    id="backtest-from"
                    value={from}
                    onChange={setFrom}
                    mode="entry"
                    tradingOnly={false}
                    compact
                    bare
                    displayValue={from}
                    className="h-8 max-md:h-9 min-w-0 flex-1 px-2 tabular-nums"
                  />
                  <span className="px-0.5 text-xs text-muted-foreground" aria-hidden>
                    –
                  </span>
                  <DatePicker
                    id="backtest-to"
                    value={to}
                    onChange={setTo}
                    mode="entry"
                    tradingOnly={false}
                    compact
                    bare
                    displayValue={to}
                    className="h-8 max-md:h-9 min-w-0 flex-1 px-2 tabular-nums"
                  />
                </div>
              </div>

              <div className="space-y-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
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
                <div
                  className="grid grid-cols-4 gap-0.5 rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5"
                  role="tablist"
                  aria-label="买卖条件分组"
                >
                  {([
                    { key: "entry", label: "建仓" },
                    { key: "add", label: "加仓" },
                    { key: "reduce", label: "减仓" },
                    { key: "clear", label: "清仓" },
                  ] as const).map((tab) => (
                    <Button
                      key={tab.key}
                      type="button"
                      size="xs"
                      variant={ruleTab === tab.key ? "default" : "ghost"}
                      className="h-7 w-full px-0 max-md:h-9"
                      role="tab"
                      aria-selected={ruleTab === tab.key}
                      onClick={() => setRuleTab(tab.key)}
                    >
                      {tab.label}
                    </Button>
                  ))}
                </div>
                {ruleTab === "entry" ? (
                  <RuleList
                    title="建仓条件"
                    hint="按顺序命中即建仓；打板用「触及涨停价」"
                    rules={entryRules}
                    onChange={setEntryRules}
                    extra={(i) => sizeExtra(entryRules, setEntryRules, i)}
                  />
                ) : null}
                {ruleTab === "add" ? (
                  <RuleList
                    title="加仓条件"
                    hint={`最多 ${maxTranches} 笔`}
                    rules={addRules}
                    onChange={setAddRules}
                    extra={(i) => sizeExtra(addRules, setAddRules, i)}
                  />
                ) : null}
                {ruleTab === "reduce" ? (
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
                          className="h-6 w-16 max-md:h-8"
                        />
                        <span className="text-muted-foreground">%</span>
                      </div>
                    )}
                  />
                ) : null}
                {ruleTab === "clear" ? (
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
                    emptyText="空：不做清仓"
                    extra={(i) => (
                      <div className="flex items-center gap-1 text-[11px]">
                        <span className="text-muted-foreground">判断时点</span>
                        <Select
                          size="xs"
                          width="auto"
                          value={clearRules[i]?.at ?? "intraday"}
                          onChange={(v) =>
                            setClearRules(
                              clearRules.map((r, j) =>
                                j === i ? { ...r, at: v as ClearDraft["at"] } : r
                              )
                            )
                          }
                          options={[
                            { value: "intraday", label: "盘中（按条件反解价格）" },
                            { value: "open", label: "开盘" },
                            { value: "close", label: "收盘" },
                          ]}
                        />
                      </div>
                    )}
                  />
                ) : null}
                <p className="text-[10px] leading-4 text-muted-foreground">
                  组内按顺序首条命中生效；组间顺序：建仓 → 加仓 → 减仓 → 清仓。跌停或停牌卖不出时顺延。
                </p>
              </div>

              <div className="space-y-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="text-xs font-semibold">日内风控：打板炸板熔断</div>
                    <p className="mt-0.5 text-[10px] leading-4 text-muted-foreground">
                      当日建仓/加仓的打板成交达到 N 笔后，若当日已成交打板股炸板，停止后续买入/建仓；减仓、清仓仍允许。
                    </p>
                  </div>
                  <input
                    type="checkbox"
                    aria-label="开启当日打板炸板熔断"
                    checked={failedBoardStop}
                    onChange={(e) => setFailedBoardStop(e.target.checked)}
                    className="mt-0.5 size-3.5 shrink-0 max-md:size-5"
                  />
                </div>
                <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                  <Label htmlFor="bt-board-fills" className="text-xs text-muted-foreground">
                    允许打板成交
                  </Label>
                  <Input
                    id="bt-board-fills"
                    type="number"
                    min={1}
                    max={99}
                    value={minBoardFills}
                    disabled={!failedBoardStop}
                    onChange={(e) => setMinBoardFills(Math.max(1, Number(e.target.value) || 1))}
                    className="h-7 w-16 max-md:h-8"
                  />
                  <span className="text-muted-foreground">笔后启用炸板停止</span>
                </div>
              </div>

              <details className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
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
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-adjust" className="text-xs">复权口径</Label>
                    <Select
                      id="bt-adjust"
                      value={adjustMode}
                      onChange={(v) => setAdjustMode(v as "none" | "qfq" | "hfq")}
                      options={[
                        { value: "qfq", label: "前复权（以回测结束日为锚点）" },
                        { value: "hfq", label: "后复权" },
                        { value: "none", label: "不复权（原始价）" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      复权按公司行为（分红送转）调整价格、均线、区间与成交；缺失的公司行为不推断、不伪造。历史运行记录未记录复权口径时按原结果展示。
                    </p>
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-benchmark" className="text-xs">业绩基准</Label>
                    <Select
                      id="bt-benchmark"
                      value={benchmark}
                      onChange={(v) => setBenchmark(v as "none" | "hs300" | "zz500" | "zz1000" | "equal_weight")}
                      options={[
                        { value: "hs300", label: "沪深300" },
                        { value: "zz500", label: "中证500" },
                        { value: "zz1000", label: "中证1000" },
                        { value: "equal_weight", label: "等权市场（全市场平均涨幅）" },
                        { value: "none", label: "不比较基准" },
                      ]}
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-complete" className="text-xs" title="低于该覆盖率的交易日仅在结果中告警">完整度告警阈值 %</Label>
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
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-min-coverage" className="text-xs" title="低于该覆盖率的交易日直接跳过不交易；0 表示不跳过仅告警">最低覆盖比例 %</Label>
                    <Input
                      id="bt-min-coverage"
                      type="number"
                      min={0}
                      max={100}
                      value={minCoverage}
                      onChange={(e) => setMinCoverage(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-minute-fallback" className="text-xs">分钟缺失处理</Label>
                    <Select
                      id="bt-minute-fallback"
                      value={minuteFallback}
                      onChange={(v) => setMinuteFallback(v as "allow" | "forbid")}
                      options={[
                        { value: "forbid", label: "跳过缺分钟标的（不回退日线，默认）" },
                        { value: "allow", label: "回退日线近似并告警（旧口径）" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      最低覆盖 0 表示只告警不跳过；非 0 时低于阈值的交易日整日跳过。分钟逐分钟重放始终跳过缺分钟标的。
                    </p>
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-signal-mode" className="text-xs">信号时点</Label>
                    <Select
                      id="bt-signal-mode"
                      value={execSignalMode}
                      onChange={(v) => setExecSignalMode(v as "next_day" | "minute_replay")}
                      options={[
                        { value: "next_day", label: "收盘信号，下一交易日执行" },
                        { value: "minute_replay", label: "分钟逐分钟重放（不使用未来数据）" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      下一交易日执行：T 日收盘后命中池最早 T+1 才可买入；分钟重放：逐分钟重算策略条件，信号成立后才允许成交，缺少分钟数据时跳过并标注，不回落日线。
                    </p>
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-exec" className="text-xs">撮合级别</Label>
                    <Select
                      id="bt-exec"
                      value={execLevel}
                      onChange={(v) => setExecLevel(v as "daily" | "minute" | "auto")}
                      options={[
                        { value: "auto", label: "自动（有分钟数据用分钟，否则按分钟缺失配置）" },
                        { value: "minute", label: "分钟（缺数据按分钟缺失配置）" },
                        { value: "daily", label: "日线" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      分钟级按当日逐分钟路径判断触发顺序与封板；缺少分钟数据时按上方「分钟缺失处理」跳过或回退，并在结果中标注。
                    </p>
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-fill" className="text-xs">打板成交模型</Label>
                    <Select
                      id="bt-fill"
                      value={fillMode}
                      onChange={setFillMode}
                      options={[
                        { value: "probability", label: "成交概率（同一回测可复现）" },
                        { value: "queue", label: "涨停排队（开板回封 / 换手约束 / 超时撤单）" },
                        { value: "touch", label: "旧口径：触及涨停价即成交" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      概率模型按 run/日期/标的/规则确定性抽样；排队模型首次触板不成交，等待后续开板回封且满足换手率约束，超时或尝试耗尽撤单。所有模型下打板买入与加仓共用。
                    </p>
                  </div>
                  {fillMode === "probability" ? (
                    <div className="grid gap-1.5">
                      <Label htmlFor="bt-fill-prob" className="text-xs">成交概率 %</Label>
                      <Input
                        id="bt-fill-prob"
                        type="number"
                        min={0}
                        max={100}
                        value={fillProbability}
                        onChange={(e) => setFillProbability(Number(e.target.value))}
                        className="h-8"
                      />
                    </div>
                  ) : null}
                  {fillMode === "queue" ? (
                    <>
                      <div className="grid gap-1.5">
                        <Label htmlFor="bt-q-attempts" className="text-xs">排队最大尝试次数</Label>
                        <Input
                          id="bt-q-attempts"
                          type="number"
                          min={1}
                          max={100}
                          value={queueMaxAttempts}
                          onChange={(e) => setQueueMaxAttempts(Number(e.target.value))}
                          className="h-8"
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label htmlFor="bt-q-timeout" className="text-xs">排队超时（分钟）</Label>
                        <Input
                          id="bt-q-timeout"
                          type="number"
                          min={0}
                          max={1440}
                          value={queueTimeoutMinutes}
                          onChange={(e) => setQueueTimeoutMinutes(Number(e.target.value))}
                          className="h-8"
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label htmlFor="bt-q-min-turn" className="text-xs">最低换手率 %（0 不限）</Label>
                        <Input
                          id="bt-q-min-turn"
                          type="number"
                          min={0}
                          max={100}
                          value={queueMinTurnoverPct}
                          onChange={(e) => setQueueMinTurnoverPct(Number(e.target.value))}
                          className="h-8"
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label htmlFor="bt-q-max-turn" className="text-xs">最高换手率 %（0 不限）</Label>
                        <Input
                          id="bt-q-max-turn"
                          type="number"
                          min={0}
                          max={100}
                          value={queueMaxTurnoverPct}
                          onChange={(e) => setQueueMaxTurnoverPct(Number(e.target.value))}
                          className="h-8"
                        />
                      </div>
                    </>
                  ) : null}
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
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-impact" className="text-xs" title="额外滑点 = 冲击系数 × 成交量参与率；0 关闭">冲击成本 %</Label>
                    <Input
                      id="bt-impact"
                      type="number"
                      step="0.01"
                      min={0}
                      max={100}
                      value={impactCoef}
                      onChange={(e) => setImpactCoef(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-part" className="text-xs" title="单笔/单分钟最多成交该时段成交量的比例；0 不限">成交量参与率 %</Label>
                    <Input
                      id="bt-part"
                      type="number"
                      step="0.1"
                      min={0}
                      max={100}
                      value={maxVolumeParticipationPct}
                      onChange={(e) => setMaxVolumeParticipationPct(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-max-amount" className="text-xs">单笔最大金额（元）</Label>
                    <Input
                      id="bt-max-amount"
                      type="number"
                      min={0}
                      value={maxOrderAmount}
                      onChange={(e) => setMaxOrderAmount(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="grid gap-1.5">
                    <Label htmlFor="bt-max-shares" className="text-xs">单笔最大股数</Label>
                    <Input
                      id="bt-max-shares"
                      type="number"
                      min={0}
                      value={maxOrderShares}
                      onChange={(e) => setMaxOrderShares(Number(e.target.value))}
                      className="h-8"
                    />
                  </div>
                  <div className="col-span-2 grid gap-1.5">
                    <Label htmlFor="bt-partial-mode" className="text-xs">部分成交处理</Label>
                    <Select
                      id="bt-partial-mode"
                      value={partialFillMode}
                      onChange={(v) => setPartialFillMode(v as "allow" | "retry" | "cancel")}
                      options={[
                        { value: "allow", label: "允许部分成交，剩余未成交" },
                        { value: "retry", label: "按分钟重试剩余（仅分钟数据）" },
                        { value: "cancel", label: "不能全成则撤整单" },
                      ]}
                    />
                    <p className="text-[11px] text-muted-foreground">
                      容量上限与参与率 (0=不限) 限制单笔/单分钟成交量；每笔部分成交独立计费。冲击成本按参与率叠加在滑点上。
                    </p>
                  </div>
                  <label className="col-span-2 flex items-center gap-2 text-xs text-muted-foreground">
                    <input
                      type="checkbox"
                      checked={allowAddOnEntryDay}
                      onChange={(e) => setAllowAddOnEntryDay(e.target.checked)}
                      className="size-3.5 max-md:size-5"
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

              <details className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
                <summary className="cursor-pointer text-xs font-medium text-muted-foreground">
                  账户级风控（与盘中实时共用）
                </summary>
                <div className="mt-3 grid grid-cols-2 gap-2.5">
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-total" className="text-[11px]">总仓上限 %</Label>
                    <Input id="bt-r-total" type="number" min={0} max={100} value={riskMaxTotal} onChange={(e) => setRiskMaxTotal(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-pos" className="text-[11px]">单票上限 %</Label>
                    <Input id="bt-r-pos" type="number" min={0} max={100} value={riskMaxPosition} onChange={(e) => setRiskMaxPosition(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-positions" className="text-[11px]">最大持仓数（0 不限）</Label>
                    <Input id="bt-r-positions" type="number" min={0} value={riskMaxPositions} onChange={(e) => setRiskMaxPositions(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-cash" className="text-[11px]">最低现金保留 %</Label>
                    <Input id="bt-r-cash" type="number" min={0} max={100} value={riskMinCashReserve} onChange={(e) => setRiskMinCashReserve(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-buy-amt" className="text-[11px]">每日最大买入金额（元）</Label>
                    <Input id="bt-r-buy-amt" type="number" min={0} value={riskDailyMaxBuyAmount} onChange={(e) => setRiskDailyMaxBuyAmount(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-buy-cnt" className="text-[11px]">每日最大买入笔数</Label>
                    <Input id="bt-r-buy-cnt" type="number" min={0} value={riskDailyMaxBuyCount} onChange={(e) => setRiskDailyMaxBuyCount(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-loss" className="text-[11px]">每日最大亏损（元）</Label>
                    <Input id="bt-r-loss" type="number" min={0} value={riskDailyMaxLoss} onChange={(e) => setRiskDailyMaxLoss(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-consec" className="text-[11px]">最大连续亏损次数</Label>
                    <Input id="bt-r-consec" type="number" min={0} value={riskMaxConsecutiveLosses} onChange={(e) => setRiskMaxConsecutiveLosses(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-amt" className="text-[11px]">单笔最大金额（元）</Label>
                    <Input id="bt-r-amt" type="number" min={0} value={riskMaxOrderAmount} onChange={(e) => setRiskMaxOrderAmount(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-shares" className="text-[11px]">单笔最大股数</Label>
                    <Input id="bt-r-shares" type="number" min={0} value={riskMaxOrderShares} onChange={(e) => setRiskMaxOrderShares(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-dev" className="text-[11px]">价格偏离阈值 %</Label>
                    <Input id="bt-r-dev" type="number" min={0} max={100} value={riskPriceDeviation} onChange={(e) => setRiskPriceDeviation(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-before" className="text-[11px]">开仓开始 HH:MM</Label>
                    <Input id="bt-r-before" value={riskNoOpenBefore} placeholder="09:30" onChange={(e) => setRiskNoOpenBefore(e.target.value)} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-r-after" className="text-[11px]">开仓结束 HH:MM</Label>
                    <Input id="bt-r-after" value={riskNoOpenAfter} placeholder="14:55" onChange={(e) => setRiskNoOpenAfter(e.target.value)} className="h-8" />
                  </div>
                  <p className="col-span-2 text-[10px] leading-4 text-muted-foreground">
                    0/空表示不限；与盘中实时执行使用同一套 LiveRiskConfig 校验，拒绝原因写入跳过统计。日线撮合的开仓时间按 09:30 判定，分钟/分钟重放按实际成交分钟判定。
                  </p>
                </div>
              </details>

              <details className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
                <summary className="cursor-pointer text-xs font-medium text-muted-foreground">
                  仓位管理、止损止盈与移动止损（共享引擎）
                </summary>
                <div className="mt-3 grid grid-cols-2 gap-2.5">
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-risk" className="text-[11px]">单笔风险比例 %</Label>
                    <Input id="bt-p-risk" type="number" min={0} max={100} step="0.1" value={posRiskPerTrade} onChange={(e) => setPosRiskPerTrade(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-stop" className="text-[11px]">固定止损 %</Label>
                    <Input id="bt-p-stop" type="number" min={0} max={100} step="0.1" value={posStopLoss} onChange={(e) => setPosStopLoss(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-tp" className="text-[11px]">固定止盈 %</Label>
                    <Input id="bt-p-tp" type="number" min={0} max={100} step="0.1" value={posTakeProfit} onChange={(e) => setPosTakeProfit(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-trail" className="text-[11px]">移动止损（回撤）%</Label>
                    <Input id="bt-p-trail" type="number" min={0} max={100} step="0.1" value={posTrailingStop} onChange={(e) => setPosTrailingStop(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-trail-act" className="text-[11px]">移动止损激活盈利 %</Label>
                    <Input id="bt-p-trail-act" type="number" min={0} max={100} step="0.1" value={posTrailingActivation} onChange={(e) => setPosTrailingActivation(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-atr-period" className="text-[11px]">ATR 周期</Label>
                    <Input id="bt-p-atr-period" type="number" min={0} max={250} value={posATRPeriod} onChange={(e) => setPosATRPeriod(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-atr-mult" className="text-[11px]">ATR 止损倍数</Label>
                    <Input id="bt-p-atr-mult" type="number" min={0} max={100} step="0.1" value={posATRStopMultiplier} onChange={(e) => setPosATRStopMultiplier(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-vol" className="text-[11px]">波动率目标 %</Label>
                    <Input id="bt-p-vol" type="number" min={0} max={100} step="0.1" value={posVolatilityTarget} onChange={(e) => setPosVolatilityTarget(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-time" className="text-[11px]">时间止损（交易日，0 关闭）</Label>
                    <Input id="bt-p-time" type="number" min={0} max={1000} value={posTimeStopDays} onChange={(e) => setPosTimeStopDays(Number(e.target.value))} className="h-8" />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="bt-p-dd" className="text-[11px]">账户回撤止损 %</Label>
                    <Input id="bt-p-dd" type="number" min={0} max={100} step="0.1" value={posDrawdownStop} onChange={(e) => setPosDrawdownStop(Number(e.target.value))} className="h-8" />
                  </div>
                  <p className="col-span-2 text-[10px] leading-4 text-muted-foreground">
                    单笔风险 = 权益×风险比例 ÷ 止损距离（ATR×倍数优先，否则固定止损%）；波动率目标按 目标÷(ATR/价格) 折算仓位。止损/止盈/移动止损/时间止损按 跳空开盘价→盘中触发价→T+1 可卖 执行，优先级高于交易规则；账户回撤达到阈值时次日开盘强平并停止新开仓。
                  </p>
                </div>
              </details>

              <div className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2 text-[11px] leading-5 text-muted-foreground">
                触板且非一字/开盘涨停才成交；T+1 才能卖；跌停或停牌卖不出顺延。
                每次买入按当时权益的 {equityPct}% ，最多 {maxTranches} 笔。
              </div>

              <Button
                type="button"
                className="max-md:h-9 max-md:w-full"
                onClick={() => void submit()}
                disabled={running || strategies.length === 0}
              >
                {running ? <Loader2 className="animate-spin" /> : <Play />}
                运行回测
              </Button>
            </div>
          </div>
          </div>

          <div
            className={cn(
              mobilePanel === "history"
                ? "max-md:fixed max-md:inset-0 max-md:z-30 max-md:block max-md:h-dvh max-md:overflow-y-auto max-md:bg-[var(--ui-bg)] max-md:p-3 max-md:pb-[calc(env(safe-area-inset-bottom)+1rem)]"
                : "max-md:hidden"
            )}
          >
            <div className="sticky top-0 z-10 -mx-3 mb-3 flex items-center justify-between border-b bg-background px-3 py-2 md:hidden">
              <span className="text-sm font-semibold">运行记录</span>
              <Button type="button" variant="ghost" size="sm" onClick={() => setMobilePanel(null)}>
                关闭
              </Button>
            </div>
          <div className="rounded-[20px] border border-border bg-card backdrop-blur-xl p-3 shadow-[var(--gx-shadow-xs)] max-md:rounded-none max-md:border-0 max-md:bg-transparent max-md:p-0 max-md:shadow-none">
            <div className="mb-2 hidden items-center gap-2 text-xs font-medium md:flex">
              <History className="size-3.5 text-muted-foreground" />
              运行记录
              <span className="text-[11px] font-normal text-muted-foreground">共 {runs.length} 次</span>
            </div>
            {runs.length === 0 ? (
              <p className="px-1 py-3 text-xs text-muted-foreground">还没有回测记录。</p>
            ) : (
              <div className="max-h-64 space-y-1 overflow-y-auto pr-1 max-md:max-h-none max-md:space-y-2 max-md:overflow-visible max-md:pr-0">
                {runs.map((item) => (
                  <div
                    key={item.id}
                    className={cn(
                      "group flex items-center gap-2 rounded-lg border px-2.5 py-2 transition-colors max-md:px-3 max-md:py-3",
                      selectedID === item.id
                        ? "border-border bg-[var(--ui-surface-hover)]"
                        : "border-transparent hover:bg-[var(--ui-surface-subtle)] max-md:border-border"
                    )}
                  >
                    <button
                      type="button"
                      className="min-w-0 flex-1 text-left"
                      onClick={() => {
                        setSelectedID(item.id)
                        setMobilePanel(null)
                      }}
                    >
                      <div className="flex items-center gap-2 text-xs">
                        <span className={cn("rounded px-1.5 py-0.5 text-[10px]", statusClass(item.status))}>
                          {STATUS_LABEL[item.status]}
                        </span>
                        <span className="truncate font-medium">{item.strategy_name}</span>
                        {item.variant_kind === "walk_forward" ? (
                          <span className="shrink-0 rounded bg-info/10 px-1 py-0.5 text-[9px] text-info">
                            滚动验证
                          </span>
                        ) : item.variant_kind ? (
                          <span className="shrink-0 rounded bg-info/10 px-1 py-0.5 text-[9px] text-info">
                            变体·{VARIANT_LABEL[item.variant_kind] ?? item.variant_kind}
                          </span>
                        ) : null}
                      </div>
                      <div className="mt-0.5 text-[10px] tabular-nums text-muted-foreground">
                        {item.from} ~ {item.to} · #{item.id}
                        {item.parent_run_id ? ` · 基准 #${item.parent_run_id}` : ""}
                      </div>
                    </button>
                    <button
                      type="button"
                      className={cn(
                        "rounded p-2 transition-colors hover:bg-[var(--ui-surface-hover)] disabled:opacity-50 md:p-1",
                        item.starred
                          ? "text-warning"
                          : "text-muted-foreground opacity-60 group-hover:opacity-100"
                      )}
                      aria-label={item.starred ? `取消收藏回测 #${item.id}` : `收藏回测 #${item.id}`}
                      title={item.starred ? "取消收藏" : "收藏"}
                      disabled={starringRunID === item.id}
                      onClick={() => void toggleStar(item)}
                    >
                      <Star className={cn("size-3.5", item.starred && "fill-current")} />
                    </button>
                    <button
                      type="button"
                      className="rounded p-2 text-muted-foreground opacity-0 transition-opacity hover:bg-[var(--ui-surface-hover)] hover:text-destructive group-hover:opacity-100 max-md:opacity-100 md:p-1"
                      aria-label={`删除回测 #${item.id}`}
                      onClick={() => setDeleteTarget(item)}
                    >
                      <Trash2 className="size-3.5 max-md:size-5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
          </div>
        </div>

        <div className="flex min-h-0 min-w-0 flex-col gap-4 xl:overflow-y-auto xl:pr-1">
          {!run ? (
            <div className="rounded-[20px] border border-border bg-card backdrop-blur-xl py-16">
              <EmptyState
                icon={FlaskConical}
                title="选择或开始一次回测"
                description="点击「新建回测」配置候选策略、区间与仓位；运行完成后在这里查看收益曲线、胜率和成交明细。"
              />
            </div>
          ) : (
            <>
              <div className="shrink-0 rounded-[20px] border border-border bg-card backdrop-blur-xl p-4 shadow-[var(--gx-shadow-xs)] max-md:p-3">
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
                      {run.variant_kind === "walk_forward" ? (
                        <span className="rounded bg-info/10 px-1.5 py-0.5 text-[10px] text-info">
                          滚动验证 · 样本外{summary?.walk_forward?.unstable ? " · 不稳定" : ""}
                        </span>
                      ) : run.variant_kind ? (
                        <span className="rounded bg-info/10 px-1.5 py-0.5 text-[10px] text-info">
                          压力变体 · {VARIANT_LABEL[run.variant_kind] ?? run.variant_kind}
                        </span>
                      ) : null}
                    </div>
                    <div className="mt-1 text-[11px] tabular-nums text-muted-foreground">
                      {run.from} ~ {run.to} · 修订 #{run.revision_id || "当前"} · 记录于{" "}
                      {run.created_at.replace("T", " ").slice(0, 16)}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 max-md:w-full">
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
                      className={run.starred ? "text-warning" : undefined}
                      onClick={() => void toggleStar(run)}
                      disabled={starringRunID === run.id}
                      title={run.starred ? "取消收藏" : "收藏该回测记录"}
                    >
                      <Star className={cn("size-3.5", run.starred && "fill-current")} />
                      {run.starred ? "已收藏" : "收藏"}
                    </Button>
                    {run.status === "success" && !run.parent_run_id ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => void createVariants()}
                        disabled={creatingVariants}
                        title="费用×2、滑点×2、信号延迟1日、成交概率×0.5 各生成一条独立回测"
                      >
                        {creatingVariants ? <Loader2 className="animate-spin" /> : <ChartNoAxesCombined />}
                        生成压力变体
                      </Button>
                    ) : null}
                    {run.status === "success" && run.variant_kind !== "walk_forward" ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => setWalkForwardOpen(true)}
                        title="按训练窗口选择参数，再在紧邻未参与选择的测试窗口验证"
                      >
                        <ChartNoAxesCombined />
                        滚动验证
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
                    <div className="h-1.5 overflow-hidden rounded-full bg-[var(--ui-surface-hover)]">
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
                  <div className="mt-3 rounded-lg border border-destructive/25 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                    <p>{run.error}</p>
                    {run.status === "failed" && run.current_step ? (
                      <p className="mt-1 tabular-nums opacity-80">
                        执行到 {run.current_step} · 进度 {run.progress_done}/{run.progress_total || "—"}
                      </p>
                    ) : null}
                  </div>
                ) : null}
                {run.parent_run_id && run.variant_kind !== "walk_forward" && variantBase && summary ? (() => {
                  const rows: Array<[string, number, number, "pct" | "ratio" | "int" | "num"]> = [
                    ["总收益", variantBase.summary.total_return ?? 0, summary.total_return ?? 0, "pct"],
                    ["年化收益", variantBase.summary.annualized_return ?? 0, summary.annualized_return ?? 0, "pct"],
                    ["最大回撤", variantBase.summary.max_drawdown ?? 0, summary.max_drawdown ?? 0, "pct"],
                    ["胜率", variantBase.summary.win_rate ?? 0, summary.win_rate ?? 0, "pct"],
                    ["盈亏比", variantBase.summary.profit_factor ?? 0, summary.profit_factor ?? 0, "ratio"],
                    ["交易数", variantBase.summary.trade_count ?? 0, summary.trade_count ?? 0, "int"],
                    ["夏普", variantBase.summary.sharpe_ratio ?? 0, summary.sharpe_ratio ?? 0, "ratio"],
                    ["基准收益", variantBase.summary.benchmark_return ?? 0, summary.benchmark_return ?? 0, "pct"],
                    ["超额收益", variantBase.summary.excess_return ?? 0, summary.excess_return ?? 0, "pct"],
                    ["未成交股数", variantBase.summary.unfilled_shares ?? 0, summary.unfilled_shares ?? 0, "int"],
                    ["费用拖累", variantBase.summary.fee_drag_pct ?? 0, summary.fee_drag_pct ?? 0, "num"],
                  ]
                  const fmtVal = (v: number, kind: string) =>
                    kind === "pct" ? fmtPct(v * 100) : kind === "ratio" ? v.toFixed(2) : kind === "int" ? String(Math.round(v)) : `${v.toFixed(2)}%`
                  const fmtDiff = (d: number, kind: string) =>
                    kind === "pct" ? `${d >= 0 ? "+" : ""}${(d * 100).toFixed(2)}%` : kind === "int" ? `${d >= 0 ? "+" : ""}${Math.round(d)}` : `${d >= 0 ? "+" : ""}${d.toFixed(2)}`
                  return (
                    <div className="mt-3 rounded-[16px] border border-info/30 bg-info/5 px-3 py-2">
                      <div className="flex flex-wrap items-center gap-2 text-xs font-medium">
                        压力变体对照
                        <span className="text-[10px] font-normal text-muted-foreground">
                          基准 #{variantBase.id} vs 变体 #{run.id} · {VARIANT_LABEL[run.variant_kind ?? ""] ?? run.variant_kind}
                        </span>
                      </div>
                      <div className="mt-1.5 overflow-x-auto">
                        <table className="w-full min-w-[420px] text-[11px]">
                          <thead className="text-left text-[10px] text-muted-foreground">
                            <tr><th className="py-0.5 pr-2 font-medium">指标</th><th className="py-0.5 pr-2 text-right font-medium">基准</th><th className="py-0.5 pr-2 text-right font-medium">变体</th><th className="py-0.5 text-right font-medium">差异</th></tr>
                          </thead>
                          <tbody>
                            {rows.map(([label, baseVal, varVal, kind]) => {
                              const diff = varVal - baseVal
                              return (
                                <tr key={label} className="border-t border-border/40">
                                  <td className="py-0.5 pr-2 text-muted-foreground">{label}</td>
                                  <td className="py-0.5 pr-2 text-right tabular-nums">{fmtVal(baseVal, kind)}</td>
                                  <td className="py-0.5 pr-2 text-right tabular-nums">{fmtVal(varVal, kind)}</td>
                                  <td className={cn("py-0.5 text-right tabular-nums", diff > 0 ? "text-error" : diff < 0 ? "text-success" : "text-muted-foreground")}>{fmtDiff(diff, kind)}</td>
                                </tr>
                              )
                            })}
                          </tbody>
                        </table>
                      </div>
                    </div>
                  )
                })() : null}

                {summary?.warnings?.length ? (
                  <>
                    <div className="mt-3 hidden rounded-lg border border-warning/25 bg-warning/10 px-3 py-2 text-xs text-warning md:block">
                      {summary.warnings.map((w) => (
                        <div key={w}>{w}</div>
                      ))}
                    </div>
                    <details className="mt-2 rounded-lg border border-warning/25 bg-warning/10 px-2.5 py-1.5 text-[11px] text-warning md:hidden">
                      <summary className="cursor-pointer font-medium">
                        数据提示（{summary.warnings.length}）
                      </summary>
                      <div className="mt-1 space-y-0.5">
                        {summary.warnings.map((w) => (
                          <div key={w}>{w}</div>
                        ))}
                      </div>
                    </details>
                  </>
                ) : null}

                {summary?.walk_forward ? (() => {
                  const wf = summary.walk_forward
                  const windows = wf.windows ?? []
                  return (
                    <div className="mt-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2 text-xs font-medium">
                          <span>滚动验证（Walk-forward）</span>
                          <span className="rounded bg-info/10 px-1.5 py-0.5 text-[10px] text-info">样本外</span>
                          {wf.unstable ? (
                            <span className="rounded bg-warning/10 px-1.5 py-0.5 text-[10px] text-warning">不稳定</span>
                          ) : (
                            <span className="rounded bg-success/10 px-1.5 py-0.5 text-[10px] text-success">稳定</span>
                          )}
                        </div>
                        <div className="text-[10px] tabular-nums text-muted-foreground">
                          {wf.oos_window_count} 窗口 · 训练 {wf.train_days} / 测试 {wf.test_days} / 步长 {wf.step_days} 日 · 选择目标 {WF_OBJECTIVE_LABEL[wf.objective] ?? wf.objective}
                        </div>
                      </div>
                      {wf.unstable && wf.stability_note ? (
                        <div className="mt-1.5 rounded-lg border border-warning/25 bg-warning/10 px-2.5 py-1.5 text-[11px] text-warning">
                          {wf.stability_note}
                        </div>
                      ) : null}
                      <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1.5 text-[11px] sm:grid-cols-4 lg:grid-cols-6">
                        {[
                          ["样本外累计收益", fmtPct(wf.oos_compounded_return * 100), toneClass(wf.oos_compounded_return)],
                          ["平均窗口收益", fmtPct(wf.oos_average_window_return * 100), toneClass(wf.oos_average_window_return)],
                          ["样本外最大回撤", `${(wf.oos_max_drawdown * 100).toFixed(2)}%`, "text-warning"],
                          ["样本外夏普", wf.oos_sharpe_ratio.toFixed(2), "text-foreground"],
                          ["正收益窗口", `${wf.oos_positive_windows}/${wf.oos_window_count} (${(wf.oos_positive_rate * 100).toFixed(0)}%)`, "text-foreground"],
                          ["窗口收益标准差", `${(wf.oos_return_std_dev * 100).toFixed(2)}%`, "text-foreground"],
                          ["最差窗口", fmtPct(wf.oos_worst_window_return * 100), toneClass(wf.oos_worst_window_return)],
                          ["最好窗口", fmtPct(wf.oos_best_window_return * 100), toneClass(wf.oos_best_window_return)],
                        ].map(([label, value, tone]) => (
                          <div key={label} className="min-w-0">
                            <div className="truncate text-[10px] text-muted-foreground">{label}</div>
                            <div className={`mt-0.5 truncate font-medium tabular-nums ${tone}`}>{value}</div>
                          </div>
                        ))}
                      </div>
                      {windows.length > 0 ? (
                        <>
                          <div className="mt-2 overflow-x-auto">
                            <table className="w-full min-w-[780px] text-[11px]">
                              <thead className="text-left text-[10px] text-muted-foreground">
                                <tr>
                                  <th className="py-1 pr-2 font-medium">窗口</th>
                                  <th className="py-1 pr-2 font-medium">训练区间</th>
                                  <th className="py-1 pr-2 font-medium">测试区间（样本外）</th>
                                  <th className="py-1 pr-2 font-medium">选中参数</th>
                                  <th className="py-1 pr-2 text-right font-medium">训练收益</th>
                                  <th className="py-1 pr-2 text-right font-medium">测试收益</th>
                                  <th className="py-1 pr-2 text-right font-medium">测试回撤</th>
                                  <th className="py-1 pr-2 text-right font-medium">测试夏普</th>
                                  <th className="py-1 pr-2 text-right font-medium">交易数</th>
                                  <th className="py-1 text-right font-medium">测试胜率</th>
                                </tr>
                              </thead>
                              <tbody>
                                {windows.map((w) => (
                                  <tr key={w.index} className="border-t border-border/40">
                                    <td className="py-1 pr-2 tabular-nums text-muted-foreground">#{w.index}</td>
                                    <td className="py-1 pr-2 whitespace-nowrap tabular-nums">{w.train_from} ~ {w.train_to}</td>
                                    <td className="py-1 pr-2 whitespace-nowrap tabular-nums">{w.test_from} ~ {w.test_to}</td>
                                    <td className="py-1 pr-2">{w.best_candidate}</td>
                                    <td className={`py-1 pr-2 text-right tabular-nums ${toneClass(w.train_return)}`}>{fmtPct(w.train_return * 100)}</td>
                                    <td className={`py-1 pr-2 text-right tabular-nums ${toneClass(w.test_return)}`}>{fmtPct(w.test_return * 100)}</td>
                                    <td className="py-1 pr-2 text-right tabular-nums">{(w.test_max_drawdown * 100).toFixed(2)}%</td>
                                    <td className="py-1 pr-2 text-right tabular-nums">{w.test_sharpe.toFixed(2)}</td>
                                    <td className="py-1 pr-2 text-right tabular-nums">{w.test_trade_count}</td>
                                    <td className="py-1 text-right tabular-nums">{w.test_win_rate.toFixed(1)}%</td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          </div>
                          {windows.some((w) => w.candidates?.length) ? (
                            <details className="mt-1.5">
                              <summary className="cursor-pointer text-[11px] font-medium text-muted-foreground">各窗口候选训练得分</summary>
                              <div className="mt-1 space-y-1 text-[11px]">
                                {windows.map((w) => (
                                  <div key={`cand-${w.index}`} className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                                    <span className="text-muted-foreground">窗口 #{w.index}</span>
                                    {(w.candidates ?? []).map((c) => (
                                      <span key={c.name} className={c.selected ? "text-info" : "text-muted-foreground"}>
                                        {c.name}{c.selected ? "（选中）" : ""} 收益 {fmtPct(c.train_return * 100)} / 夏普 {c.train_sharpe.toFixed(2)}
                                      </span>
                                    ))}
                                  </div>
                                ))}
                              </div>
                            </details>
                          ) : null}
                        </>
                      ) : null}
                    </div>
                  )
                })() : null}

                {summary &&
                (summary.benchmark_name ||
                  summary.benchmark_return != null ||
                  summary.sharpe_ratio != null ||
                  summary.max_drawdown_days != null ||
                  summary.turnover_rate != null ||
                  summary.cash_utilization_pct != null ||
                  summary.monthly_returns?.length ||
                  summary.yearly_returns?.length) ? (
                  <div className="mt-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
                    <div className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-[11px] sm:grid-cols-4 lg:grid-cols-6">
                      {[
                        ["基准", summary.benchmark_name ?? "—"],
                        ["基准收益", typeof summary.benchmark_return === "number" ? fmtPct(summary.benchmark_return * 100) : "—"],
                        ["超额收益", typeof summary.excess_return === "number" ? fmtPct(summary.excess_return * 100) : "—"],
                        ["Alpha（年化）", typeof summary.alpha === "number" ? fmtPct(summary.alpha * 100) : "—"],
                        ["Beta", typeof summary.beta === "number" ? summary.beta.toFixed(2) : "—"],
                        ["夏普比率", typeof summary.sharpe_ratio === "number" ? summary.sharpe_ratio.toFixed(2) : "—"],
                        ["索提诺比率", typeof summary.sortino_ratio === "number" ? summary.sortino_ratio.toFixed(2) : "—"],
                        ["卡玛比率", typeof summary.calmar_ratio === "number" ? summary.calmar_ratio.toFixed(2) : "—"],
                        ["最大回撤持续", typeof summary.max_drawdown_days === "number" ? `${summary.max_drawdown_days} 天` : "—"],
                        ["年化换手率", typeof summary.turnover_rate === "number" ? `${summary.turnover_rate.toFixed(2)}x` : "—"],
                        ["现金利用率", typeof summary.cash_utilization_pct === "number" ? `${summary.cash_utilization_pct.toFixed(1)}%` : "—"],
                        ["费用拖累", typeof summary.fee_drag_pct === "number" ? `${summary.fee_drag_pct.toFixed(2)}%` : "—"],
                      ].map(([label, value]) => (
                        <div key={label} className="min-w-0">
                          <div className="truncate text-[10px] text-muted-foreground" title={label}>{label}</div>
                          <div className={`mt-0.5 truncate font-medium tabular-nums ${label === "超额收益" && typeof summary.excess_return === "number" ? toneClass(summary.excess_return) : "text-foreground"}`}>
                            {value}
                          </div>
                        </div>
                      ))}
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border/60 pt-1.5 text-[10px] text-muted-foreground">
                      <span>交易样本 {summary.trade_count ?? 0} 笔</span>
                      {summary.sample_note ? <span className="text-warning">{summary.sample_note}</span> : null}
                      {typeof summary.avg_return_ci95_low === "number" && typeof summary.avg_return_ci95_high === "number" ? (
                        <span>平均收益 95% 区间 {fmtPct(summary.avg_return_ci95_low)} ~ {fmtPct(summary.avg_return_ci95_high)}</span>
                      ) : null}
                    </div>
                    {summary.monthly_returns?.length || summary.yearly_returns?.length ? (
                      <details className="mt-2">
                        <summary className="cursor-pointer text-[11px] font-medium text-muted-foreground">月度 / 年度收益</summary>
                        <div className="mt-1.5 space-y-1.5 text-[11px]">
                          {summary.monthly_returns?.length ? (
                            <div className="flex flex-wrap gap-1">
                              {summary.monthly_returns.map((p) => (
                                <span key={`m-${p.period}`} className="rounded bg-[var(--ui-surface-hover)] px-1.5 py-0.5 tabular-nums">
                                  {p.period} <span className={toneClass(p.return)}>{fmtPct(p.return * 100)}</span>
                                </span>
                              ))}
                            </div>
                          ) : null}
                          {summary.yearly_returns?.length ? (
                            <div className="flex flex-wrap gap-1">
                              {summary.yearly_returns.map((p) => (
                                <span key={`y-${p.period}`} className="rounded bg-[var(--ui-surface-hover)] px-1.5 py-0.5 tabular-nums">
                                  {p.period} <span className={toneClass(p.return)}>{fmtPct(p.return * 100)}</span>
                                </span>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      </details>
                    ) : null}
                  </div>
                ) : null}

                {summary &&
                (summary.participating_days != null ||
                  summary.skipped_days != null ||
                  summary.low_coverage_days != null ||
                  summary.minute_missing_skipped_days != null ||
                  summary.minute_missing_fallback_days != null ||
                  summary.risk_exit_reasons != null) ? (
                  <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                    <span>参与交易日 {summary.participating_days ?? 0}</span>
                    <span>跳过 {summary.skipped_days ?? 0}</span>
                    <span>低覆盖 {summary.low_coverage_days ?? 0}</span>
                    <span>分钟缺失跳过 {summary.minute_missing_skipped_days ?? 0}</span>
                    <span>分钟缺失回退 {summary.minute_missing_fallback_days ?? 0}</span>
                    {summary.data_skipped_reasons
                      ? Object.entries(summary.data_skipped_reasons).map(([key, value]) => (
                          <span key={key} className="text-warning">
                            {key} {value}
                          </span>
                        ))
                      : null}
                    {summary.risk_exit_reasons
                      ? Object.entries(summary.risk_exit_reasons).map(([key, value]) => (
                          <span key={`risk-${key}`} className="text-info">
                            风控退出 {key} {value}
                          </span>
                        ))
                      : null}
                  </div>
                ) : null}

                {summary &&
                (summary.unfilled_shares != null ||
                  summary.unfilled_orders != null ||
                  summary.slippage_cost != null ||
                  summary.total_fee != null) ? (
                  <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                    <span>未成交 {summary.unfilled_orders ?? 0} 单 / {summary.unfilled_shares ?? 0} 股</span>
                    <span>滑点成本 ¥{fmtMoney(summary.slippage_cost ?? 0)}</span>
                    <span>费用合计 ¥{fmtMoney(summary.total_fee ?? 0)}</span>
                    <span>费用拖累 {(summary.fee_drag_pct ?? 0).toFixed(2)}%</span>
                  </div>
                ) : null}

                <div className="mt-3 grid grid-cols-3 gap-1.5 sm:gap-2 lg:grid-cols-6">
                  <Metric
                    label="总收益"
                    value={summary ? fmtPct(summary.total_return * 100) : "—"}
                    className={summary ? toneClass(summary.total_return) : undefined}
                  />
                  <Metric
                    label="最大回撤"
                    value={summary ? `${(summary.max_drawdown * 100).toFixed(2)}%` : "—"}
                    className="text-warning"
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

                {run ? (
                  <details className="mt-2 rounded-[16px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-1.5 md:mt-3 md:py-2">
                    <summary className="cursor-pointer text-xs font-medium text-muted-foreground">
                      本次配置（可回溯）
                    </summary>
                    <div className="mt-2 grid gap-1 text-[11px] text-muted-foreground">
                      <div>
                        撮合{" "}
                        {({ daily: "日线", minute: "分钟", auto: "自动" } as Record<string, string>)[
                          run.config?.execution?.level ?? "daily"
                        ] ?? run.config?.execution?.level}{" "}
                        · 信号时点{" "}
                        {({ next_day: "收盘信号，次日执行", minute_replay: "分钟逐分钟重放" } as Record<string, string>)[
                          run.config?.execution?.signal_mode ?? "next_day"
                        ] ?? run.config?.execution?.signal_mode}{" "}
                        {run.config?.execution?.signal_delay_days
                          ? `（额外延迟 ${run.config.execution.signal_delay_days} 个交易日）`
                          : ""}
                        · 复权{" "}
                        {run.config?.adjust
                          ? ({ none: "不复权", qfq: "前复权（锚定结束日）", hfq: "后复权" } as Record<string, string>)[
                              run.config.adjust
                            ] ?? run.config.adjust
                          : "未记录（旧口径不复权）"}{" "}
                        · 基准{" "}
                        {({ none: "不比较", hs300: "沪深300", zz500: "中证500", zz1000: "中证1000", equal_weight: "等权市场" } as Record<string, string>)[
                          run.config?.benchmark ?? "hs300"
                        ] ?? run.config?.benchmark}{" "}
                        · 成交模型{" "}
                        {({ touch: "触板即成交(旧)", probability: "成交概率", queue: "涨停排队" } as Record<string, string>)[
                          run.config?.fill?.mode ?? "probability"
                        ] ?? run.config?.fill?.mode}{" "}
                        {run.config?.fill?.mode === "probability"
                          ? `(${Math.round((run.config.fill.fill_probability ?? 1) * 100)}%) `
                          : run.config?.fill?.mode === "queue"
                            ? `(尝试${run.config.fill.queue_max_attempts ?? 1}/超时${run.config.fill.queue_timeout_minutes ?? 30}分/换手${run.config.fill.queue_min_turnover_pct ?? 0}~${run.config.fill.queue_max_turnover_pct ?? 0}%) `
                            : ""}
                        · 初始资金{" "}
                        {run.config?.size?.initial_capital != null
                          ? `¥${fmtMoney(run.config.size.initial_capital)}`
                          : "—"}
                        {run.config?.size?.max_position_pct != null
                          ? ` · 单票上限 ${Math.round(run.config.size.max_position_pct * 100)}%`
                          : ""}
                        {run.config?.size?.max_total_pct != null
                          ? ` · 总仓上限 ${Math.round(run.config.size.max_total_pct * 100)}%`
                          : ""}
                        {run.config?.intraday_guard?.failed_board_stop
                          ? ` · 日内炸板熔断：打板成交≥${run.config.intraday_guard.min_board_fills ?? 1}笔后若炸板停止后续买入/加仓`
                          : ""}
                        {` · 分钟缺失：${run.config?.data?.minute_fallback === "allow" ? "回退日线并告警" : "跳过缺分钟标的"}`}
                        {run.config?.data?.min_coverage_ratio
                          ? ` · 最低覆盖 ${Math.round(run.config.data.min_coverage_ratio * 100)}%`
                          : ""}
                        {run.config?.execution?.max_volume_participation_pct
                          ? ` · 成交量参与率上限 ${Math.round(run.config.execution.max_volume_participation_pct * 100)}%`
                          : ""}
                        {run.config?.execution?.max_order_amount
                          ? ` · 单笔最大金额 ¥${fmtMoney(run.config.execution.max_order_amount)}`
                          : ""}
                        {run.config?.execution?.max_order_shares
                          ? ` · 单笔最大股数 ${run.config.execution.max_order_shares}`
                          : ""}
                        {run.config?.execution?.partial_fill_mode
                          ? ` · 部分成交：${({ allow: "允许", retry: "分钟重试", cancel: "整单撤销" } as Record<string, string>)[run.config.execution.partial_fill_mode] ?? run.config.execution.partial_fill_mode}`
                          : ""}
                        {run.config?.fees?.impact_coef
                          ? ` · 冲击成本 ${(run.config.fees.impact_coef * 100).toFixed(2)}%`
                          : ""}
                      </div>
                      {runRules.length > 0 ? (
                        <ul className="mt-1 space-y-0.5">
                          {runRules.map((r) => (
                            <li key={r.id}>
                              <span className="text-foreground">{ACTION_LABEL[r.action] ?? r.action}</span>
                              {r.at ? ` · ${AT_LABEL[r.at] ?? r.at}` : ""}
                              {r.action === "reduce" && r.fraction
                                ? ` · 减 ${Math.round(r.fraction * 100)}%`
                                : ""}
                              ：{describeTrigger(r.trigger, irSchema)}
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <div>旧版配置（无规则列表）</div>
                      )}
                    </div>
                  </details>
                ) : null}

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

              <div className="shrink-0 rounded-[20px] border border-border bg-card backdrop-blur-xl p-4 shadow-[var(--gx-shadow-xs)] max-md:p-3">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <div className="text-sm font-semibold">收益曲线</div>
                    <div
                      className="inline-flex h-6 items-center rounded-full border border-border bg-[var(--ui-surface-subtle)] p-0.5"
                      role="group"
                      aria-label="曲线口径"
                    >
                      <Button
                        type="button"
                        size="xs"
                        variant={chartMode === "return" ? "default" : "ghost"}
                        onClick={() => setChartMode("return")}
                      >
                        收益率
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant={chartMode === "equity" ? "default" : "ghost"}
                        onClick={() => setChartMode("equity")}
                      >
                        资金
                      </Button>
                    </div>
                  </div>
                  <div className="text-[11px] tabular-nums text-muted-foreground">
                    {equity.length > 0
                      ? `${run.from} ~ ${run.to} · ${equity.length} 个交易日`
                      : "暂无数据"}
                  </div>
                </div>
                {equity.length === 0 ? (
                  <div className="flex min-h-40 items-center justify-center rounded-lg border border-dashed text-xs text-muted-foreground">
                    {run.status === "success"
                      ? "没有完整的 T/T+1/T+2 数据窗口，未产生权益曲线。"
                      : "回测运行中，完成后显示收益曲线。"}
                  </div>
                ) : (
                  <div className="h-64 w-full max-md:h-48">
                    <ResponsiveContainer width="100%" height="100%">
                      <LineChart data={equity} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                        <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
                        <XAxis
                          dataKey="date"
                          tickFormatter={(v: string) => v.slice(5)}
                          tick={{ fontSize: 10, fill: "var(--muted-foreground)" }}
                          tickLine={false}
                          axisLine={false}
                        />
                        <YAxis
                          tick={{ fontSize: 10, fill: "var(--muted-foreground)" }}
                          tickLine={false}
                          axisLine={false}
                          tickFormatter={(v: number) =>
                            chartMode === "return"
                              ? `${Math.abs(v) >= 10 ? Math.round(v) : Number(v.toFixed(2))}%`
                              : `${Math.round(v / 10000)}万`
                          }
                          width={chartMode === "return" ? 52 : 46}
                        />
                        <Tooltip
                          contentStyle={{
                            background: "var(--card)",
                            border: "1px solid var(--border)",
                            borderRadius: 8,
                            fontSize: 12,
                          }}
                          formatter={(value, name) => {
                            const isBench = String(name) === "基准"
                            if (chartMode === "return") {
                              return [
                                `${Number(value) >= 0 ? "+" : ""}${Number(value).toFixed(2)}%`,
                                isBench ? "基准" : "策略",
                              ]
                            }
                            return [`¥${fmtMoney(Number(value))}`, isBench ? "基准" : "权益"]
                          }}
                          labelFormatter={(label, payload) => {
                            const item = Array.isArray(payload) ? payload[0] : undefined
                            const full = (item?.payload as { date?: string } | undefined)?.date
                            return `交易日 ${full ?? String(label)}`
                          }}
                        />
                        <Line
                          type="monotone"
                          dataKey={chartMode === "return" ? "return_pct" : "equity"}
                          name="策略"
                          stroke="var(--chart-1)"
                          strokeWidth={2}
                          dot={false}
                        />
                        {hasBenchmarkCurve ? (
                          <Line
                            type="monotone"
                            dataKey={chartMode === "return" ? "benchmark_return_pct" : "benchmark_equity"}
                            name="基准"
                            stroke="var(--chart-2)"
                            strokeWidth={1.5}
                            strokeDasharray="4 4"
                            dot={false}
                          />
                        ) : null}
                      </LineChart>
                    </ResponsiveContainer>
                  </div>
                )}
              </div>

              <div className="flex shrink-0 flex-col rounded-[20px] border border-border bg-card backdrop-blur-xl p-4 shadow-[var(--gx-shadow-xs)] max-md:p-3 xl:h-[420px]">
                <div className="mb-3 flex shrink-0 items-center justify-between gap-3">
                  <div className="text-sm font-semibold">成交明细</div>
                  <div className="text-[11px] text-muted-foreground">{orders.length} 条</div>
                </div>
                {orders.length === 0 ? (
                  <div className="flex min-h-0 flex-1 items-center justify-center rounded-lg border border-dashed py-8 text-center text-xs text-muted-foreground">
                    {run.status === "success" ? "没有成交。" : "暂无成交，等待回测完成。"}
                  </div>
                ) : (
                  <>
                  <div className="hidden min-h-0 flex-1 overflow-auto max-xl:max-h-[60vh] md:block">
                    <table className="w-full min-w-[900px] text-xs">
                      <thead className="sticky top-0 z-10 border-b border-border bg-[var(--ui-bg)]/90 text-left font-mono text-[10px] uppercase tracking-[0.08em] text-muted-foreground backdrop-blur-xl">
                        <tr>
                          <th className="whitespace-nowrap px-2 py-2 font-medium">日期</th>
                          <th
                            className="whitespace-nowrap px-2 py-2 font-medium"
                            title="分钟撮合成交所在分钟；日线路径为空"
                          >
                            成交分钟
                          </th>
                          <th className="whitespace-nowrap px-2 py-2 font-medium">代码 / 名称</th>
                          <th className="whitespace-nowrap px-2 py-2 font-medium">方向</th>
                          <th className="whitespace-nowrap px-2 py-2 text-right font-medium">价格</th>
                          <th className="whitespace-nowrap px-2 py-2 text-right font-medium">股数</th>
                          <th
                            className="whitespace-nowrap px-2 py-2 text-right font-medium"
                            title="成交时点累计实际换手率（自由流通口径）：分钟路径按截至该分钟累计成交量，日线/回退路径为全天近似"
                          >
                            实际换手率
                          </th>
                          <th
                            className="whitespace-nowrap px-2 py-2 text-right font-medium"
                            title="清仓时整票累计收益率（含加仓与费用）"
                          >
                            收益率
                          </th>
                          <th className="px-2 py-2 font-medium">原因</th>
                        </tr>
                      </thead>
                      <tbody>
                        {orders.map((o) => (
                          <tr
                            key={o.id}
                            className="cursor-pointer border-b border-border/50 transition-colors last:border-0 hover:bg-[var(--ui-surface-hover)]"
                            onClick={() => setStock({ code: o.code, date: o.date })}
                            title="点击查看该日 K 线"
                          >
                            <td className="whitespace-nowrap px-2 py-1.5 tabular-nums text-muted-foreground">{o.date}</td>
                            <td className="whitespace-nowrap px-2 py-1.5 tabular-nums text-muted-foreground">{o.minute || "—"}</td>
                            <td className="whitespace-nowrap px-2 py-1.5">
                              <span className="font-medium tabular-nums">{o.code}</span>
                              <span className="ml-1.5 text-muted-foreground">{o.name}</span>
                            </td>
                            <td className="whitespace-nowrap px-2 py-1.5">
                              <span
                                className={cn(
                                  "whitespace-nowrap rounded px-1.5 py-0.5 text-[11px] font-medium",
                                  SIDE_TONE[o.side] ?? "bg-muted text-muted-foreground"
                                )}
                              >
                                {SIDE_LABEL[o.side] ?? o.side}
                              </span>
                            </td>
                            <td className="whitespace-nowrap px-2 py-1.5 text-right tabular-nums">{o.price.toFixed(2)}</td>
                            <td
                              className="whitespace-nowrap px-2 py-1.5 text-right tabular-nums"
                              title={
                                o.unfilled_shares
                                  ? `计划 ${o.planned_shares ?? o.shares} 股，未成交 ${o.unfilled_shares} 股${o.unfilled_reason ? `（${o.unfilled_reason}）` : ""}${o.slippage_cost ? `，滑点成本 ¥${o.slippage_cost.toFixed(2)}` : ""}`
                                  : o.slippage_cost
                                    ? `滑点成本 ¥${o.slippage_cost.toFixed(2)}`
                                    : undefined
                              }
                            >
                              {o.shares}
                              {o.unfilled_shares ? (
                                <span className="ml-1 text-[10px] text-warning">缺{o.unfilled_shares}</span>
                              ) : null}
                            </td>
                            <td
                              className="whitespace-nowrap px-2 py-1.5 text-right tabular-nums"
                              title={
                                typeof o.free_float_turnover === "number"
                                  ? "成交时点累计实际换手率（自由流通股本口径）"
                                  : "旧记录未保存成交时点换手率"
                              }
                            >
                              {typeof o.free_float_turnover === "number"
                                ? `${o.free_float_turnover.toFixed(2)}%`
                                : "—"}
                            </td>
                            <td
                              className={cn(
                                "whitespace-nowrap px-2 py-1.5 text-right tabular-nums",
                                typeof o.pnl_rate === "number" ? toneClass(o.pnl_rate) : "text-muted-foreground"
                              )}
                              title={typeof o.pnl_rate === "number" ? "清仓时整票累计收益率（含加仓与费用）" : undefined}
                            >
                              {typeof o.pnl_rate === "number" ? fmtPct(o.pnl_rate) : "—"}
                            </td>
                            <td className="px-2 py-1.5 text-[11px] leading-4 text-muted-foreground">
                              {describeOrderReason(o.reason, runRules, irSchema)}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                  <div className="divide-y divide-border rounded-[16px] border border-border md:hidden">
                    {orders.slice(0, mobileOrderLimit).map((o) => {
                      const expanded = expandedOrderId === o.id
                      const sellSide = o.side === "sell" || o.side === "reduce" || o.side === "clear"
                      return (
                        <div key={o.id} className="flex flex-wrap items-center gap-x-1.5 gap-y-0 px-2.5 py-1.5">
                          <button
                            type="button"
                            onClick={() => setStock({ code: o.code, date: o.date })}
                            className="flex min-w-0 flex-1 items-center justify-between gap-2 py-1 text-left active:opacity-70"
                          >
                            <div className="min-w-0">
                              <div className="flex items-center gap-1.5">
                                <span
                                  className={cn(
                                    "shrink-0 rounded px-1 py-0.5 text-[10px] font-medium",
                                    SIDE_TONE[o.side] ?? "bg-muted text-muted-foreground"
                                  )}
                                >
                                  {SIDE_LABEL[o.side] ?? o.side}
                                </span>
                                <span className="font-medium text-[13px] tabular-nums">{o.code}</span>
                                <span className="truncate text-[13px]">{o.name}</span>
                              </div>
                              <div className="mt-0.5 truncate text-[11px] text-muted-foreground">
                                {o.date.slice(5)}
                                {o.minute ? ` ${o.minute}` : ""} · {o.shares}股
                                {typeof o.free_float_turnover === "number"
                                  ? ` · 换手 ${o.free_float_turnover.toFixed(2)}%`
                                  : ""}
                              </div>
                            </div>
                            <div className="shrink-0 text-right">
                              <div className="text-[13px] font-medium tabular-nums">{o.price.toFixed(2)}</div>
                              {sellSide ? (
                                <div
                                  className={cn(
                                    "text-[11px] tabular-nums",
                                    typeof o.pnl_rate === "number" ? toneClass(o.pnl_rate) : "text-muted-foreground"
                                  )}
                                >
                                  {typeof o.pnl_rate === "number" ? fmtPct(o.pnl_rate) : "—"}
                                </div>
                              ) : null}
                            </div>
                          </button>
                          <button
                            type="button"
                            onClick={() => setExpandedOrderId(expanded ? null : o.id)}
                            className="grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground active:bg-[var(--ui-surface-hover)]"
                            aria-label={expanded ? `收起 ${o.name} 成交详情` : `展开 ${o.name} 成交详情`}
                            aria-expanded={expanded}
                          >
                            <ChevronDown className={cn("size-4 transition-transform", expanded && "rotate-180")} />
                          </button>
                          {expanded ? (
                            <div className="order-last mt-1 w-full basis-full space-y-1.5 rounded-lg bg-[var(--ui-surface-subtle)] p-2 text-[11px]">
                              <div className="grid grid-cols-3 gap-1.5">
                                <div>
                                  <div className="text-muted-foreground">金额</div>
                                  <div className="tabular-nums">¥{fmtMoney(o.amount)}</div>
                                </div>
                                <div>
                                  <div className="text-muted-foreground">费用</div>
                                  <div className="tabular-nums">¥{fmtMoney(o.fee)}</div>
                                </div>
                                <div>
                                  <div className="text-muted-foreground">收益率</div>
                                  <div
                                    className={cn(
                                      "tabular-nums",
                                      typeof o.pnl_rate === "number" ? toneClass(o.pnl_rate) : "text-muted-foreground"
                                    )}
                                  >
                                    {typeof o.pnl_rate === "number" ? fmtPct(o.pnl_rate) : "—"}
                                  </div>
                                </div>
                              </div>
                              {o.unfilled_shares || o.slippage_cost ? (
                                <div className="flex flex-wrap gap-x-2 gap-y-0.5 text-warning">
                                  {o.unfilled_shares ? (
                                    <span>
                                      计划 {o.planned_shares ?? o.shares} 股，未成交 {o.unfilled_shares} 股
                                      {o.unfilled_reason ? `（${o.unfilled_reason}）` : ""}
                                    </span>
                                  ) : null}
                                  {o.slippage_cost ? <span>滑点成本 ¥{o.slippage_cost.toFixed(2)}</span> : null}
                                </div>
                              ) : null}
                              <div className="text-muted-foreground">
                                {describeOrderReason(o.reason, runRules, irSchema)}
                              </div>
                            </div>
                          ) : null}
                        </div>
                      )
                    })}
                    {orders.length > mobileOrderLimit ? (
                      <div className="p-2">
                        <Button
                          type="button"
                          variant="outline"
                          className="h-8 w-full"
                          onClick={() => setMobileOrderLimit((n) => n + 12)}
                        >
                          加载更多（剩余 {orders.length - mobileOrderLimit} 条）
                        </Button>
                      </div>
                    ) : null}
                  </div>
                  </>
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

      <StockDetailDialog
        code={stock?.code ?? null}
        date={stock?.date}
        markers={stockMarkers}
        onClose={() => setStock(null)}
      />
      <Dialog open={walkForwardOpen} onOpenChange={(open) => !creatingWalkForward && setWalkForwardOpen(open)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>滚动验证（Walk-forward）</DialogTitle>
            <DialogDescription>
              每个训练窗口只用训练区间生成并选择参数，再在紧邻的测试窗口验证；测试数据不会参与参数选择。
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-3">
            <div className="grid gap-2 sm:grid-cols-3">
              <div className="grid gap-1.5">
                <Label htmlFor="bt-wf-train" className="text-xs text-muted-foreground">训练窗口（交易日）</Label>
                <Input
                  id="bt-wf-train"
                  type="number"
                  min={1}
                  step={1}
                  value={wfTrainDays}
                  onChange={(e) => setWfTrainDays(Number(e.target.value))}
                  className="h-8"
                />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="bt-wf-test" className="text-xs text-muted-foreground">测试窗口（交易日）</Label>
                <Input
                  id="bt-wf-test"
                  type="number"
                  min={1}
                  step={1}
                  value={wfTestDays}
                  onChange={(e) => setWfTestDays(Number(e.target.value))}
                  className="h-8"
                />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="bt-wf-step" className="text-xs text-muted-foreground">滚动步长（交易日）</Label>
                <Input
                  id="bt-wf-step"
                  type="number"
                  min={1}
                  step={1}
                  value={wfStepDays}
                  onChange={(e) => setWfStepDays(Number(e.target.value))}
                  className="h-8"
                />
              </div>
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="bt-wf-objective" className="text-xs text-muted-foreground">参数选择目标</Label>
              <Select
                id="bt-wf-objective"
                value={wfObjective}
                onChange={(v) => setWfObjective(v as "total_return" | "sharpe_ratio" | "calmar_ratio")}
                options={[
                  { value: "total_return", label: "总收益" },
                  { value: "sharpe_ratio", label: "夏普比率" },
                  { value: "calmar_ratio", label: "卡玛比率" },
                ]}
                aria-label="滚动验证参数选择目标"
              />
            </div>
            <p className="rounded-lg border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-2 text-[11px] leading-5 text-muted-foreground">
              候选参数自动沿基准配置首个已启用的风险/仓位轴生成 0.5× / 1.0× / 1.5× 三档（优先止损、止盈、单笔风险、波动率目标，否则每次权益仓位）。
              步长必须不小于测试窗口；每窗口结果标记为样本外，窗口不足 2 个、正收益窗口占比低于 60% 或样本外累计收益不为正时标记为不稳定。
            </p>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setWalkForwardOpen(false)} disabled={creatingWalkForward}>
              取消
            </Button>
            <Button type="button" onClick={() => void createWalkForward()} disabled={creatingWalkForward}>
              {creatingWalkForward ? <Loader2 className="animate-spin" /> : <ChartNoAxesCombined />}
              开始滚动验证
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && !deletingRun && setDeleteTarget(null)}
      >
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>删除回测记录</AlertDialogTitle>
            <AlertDialogDescription>
              {deleteTarget
                ? `将删除 #${deleteTarget.id}（${deleteTarget.strategy_name}，${deleteTarget.from} ~ ${deleteTarget.to}）的回测结果、收益曲线与成交明细，删除后不可恢复。`
                : "删除后不可恢复。"}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingRun}>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingRun}
              onClick={(event) => {
                event.preventDefault()
                if (deleteTarget) void removeRun(deleteTarget.id)
              }}
            >
              {deletingRun ? <Loader2 className="animate-spin" /> : <Trash2 />}
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

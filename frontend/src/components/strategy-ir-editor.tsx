import { useEffect, useState } from "react"
import { Loader2, Plus, Trash2 } from "lucide-react"
import {
  previewSelection,
  type PreviewResult,
  type StrategyCondition,
  type StrategyIR,
} from "@/api/strategies"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import { toastApiError } from "@/lib/notify"

type FieldKind = "number" | "bool" | "board"

type FieldOption = { field: string; label: string; kind: FieldKind }

const FIELDS: FieldOption[] = [
  { field: "pct_chg", label: "涨幅(%)", kind: "number" },
  { field: "amplitude", label: "振幅(%)", kind: "number" },
  { field: "open_pct", label: "开盘涨幅(%)", kind: "number" },
  { field: "high_ratio", label: "最高/昨收", kind: "number" },
  { field: "close", label: "股价(元)", kind: "number" },
  { field: "free_float_mktcap", label: "自由流通市值(亿)", kind: "number" },
  { field: "consecutive_count", label: "连板数", kind: "number" },
  { field: "list_days", label: "上市天数", kind: "number" },
  { field: "window_range_pct", label: "区间高低差(%)", kind: "number" },
  { field: "window_amplitude_pct", label: "区间振幅(%)", kind: "number" },
  { field: "prev_limit_up", label: "昨日涨停", kind: "bool" },
  { field: "is_st", label: "ST", kind: "bool" },
  { field: "open_limit", label: "开盘涨停", kind: "bool" },
  { field: "board", label: "板块", kind: "board" },
]

const OPS: Record<FieldKind, Array<{ op: string; label: string }>> = {
  number: [
    { op: "gt", label: ">" },
    { op: "gte", label: "≥" },
    { op: "lt", label: "<" },
    { op: "lte", label: "≤" },
    { op: "eq", label: "=" },
    { op: "neq", label: "≠" },
    { op: "between", label: "区间" },
  ],
  bool: [
    { op: "eq", label: "是/等于" },
    { op: "neq", label: "否/不等于" },
  ],
  board: [
    { op: "in", label: "属于" },
    { op: "eq", label: "等于" },
    { op: "neq", label: "不等于" },
  ],
}

const BOARDS = [
  { value: "main", label: "主板" },
  { value: "gem", label: "创业板" },
  { value: "star", label: "科创板" },
  { value: "bse", label: "北交所" },
]

function kindOf(field: string): FieldKind {
  return FIELDS.find((f) => f.field === field)?.kind ?? "number"
}

function defaultCondition(field = "pct_chg"): StrategyCondition {
  const kind = kindOf(field)
  if (kind === "bool") return { field, op: "eq", value: true }
  if (kind === "board") return { field, op: "in", value: ["main"] }
  return { field, op: "gt", value: 0 }
}

function toNumber(raw: string): number {
  const n = Number(raw)
  return Number.isFinite(n) ? n : 0
}

export function StrategyIREditor({
  value,
  onChange,
  previewDate,
}: {
  value: StrategyIR
  onChange: (next: StrategyIR) => void
  previewDate: string
}) {
  const [previewing, setPreviewing] = useState(false)
  const [preview, setPreview] = useState<PreviewResult | null>(null)
  const [previewError, setPreviewError] = useState("")

  useEffect(() => {
    setPreview(null)
    setPreviewError("")
  }, [previewDate])

  const conditions = value.conditions ?? []

  function update(index: number, patch: Partial<StrategyCondition>) {
    const next = conditions.map((c, i) => (i === index ? { ...c, ...patch } : c))
    onChange({ ...value, conditions: next })
    setPreview(null)
  }

  function changeField(index: number, field: string) {
    const kind = kindOf(field)
    const first = OPS[kind][0]
    const value =
      kind === "bool" ? true : kind === "board" ? ["main"] : first.op === "between" ? [0, 0] : 0
    update(index, { field, op: first.op, value })
  }

  function changeOp(index: number, op: string) {
    const kind = kindOf(conditions[index].field)
    let nextValue = conditions[index].value
    if (kind === "number") {
      nextValue = op === "between" ? [0, 0] : 0
    }
    update(index, { op, value: nextValue })
  }

  function renderValue(c: StrategyCondition, index: number) {
    const kind = kindOf(c.field)
    if (kind === "bool") {
      return (
        <Select
          size="sm"
          width="auto"
          value={String(c.value)}
          onChange={(v) => update(index, { value: v === "true" })}
          options={[
            { value: "true", label: "是（满足）" },
            { value: "false", label: "否（不满足）" },
          ]}
        />
      )
    }
    if (kind === "board") {
      const list = Array.isArray(c.value) ? (c.value as string[]) : [String(c.value)]
      return (
        <div className="flex flex-wrap gap-1">
          {BOARDS.map((b) => {
            const checked = list.includes(b.value)
            return (
              <label key={b.value} className="inline-flex items-center gap-1 text-xs">
                <input
                  type="checkbox"
                  className="size-3.5 accent-primary"
                  checked={checked}
                  onChange={() => {
                    const next = checked
                      ? list.filter((x) => x !== b.value)
                      : [...list, b.value]
                    update(index, { value: next })
                  }}
                />
                {b.label}
              </label>
            )
          })}
        </div>
      )
    }
    if (c.field === "window_range_pct" || c.field === "window_amplitude_pct") {
      return (
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">近</span>
          <Input
            type="number"
            value={String(c.window ?? 10)}
            onChange={(e) => update(index, { window: Math.max(1, Math.min(250, Number(e.target.value) || 10)) })}
            className="h-8 w-20"
          />
          <span className="text-xs text-muted-foreground">个交易日 &gt;</span>
          <Input
            type="number"
            value={String(c.value ?? 0)}
            onChange={(e) => update(index, { value: toNumber(e.target.value) })}
            className="h-8 w-24"
          />
          <span className="text-xs text-muted-foreground">%</span>
          <span className="text-[10px] text-muted-foreground">
            {c.field === "window_amplitude_pct" ? "（最高-最低）/区间前收" : "（最高-最低）/最低"}
          </span>
        </div>
      )
    }
    if (c.op === "between") {
      const pair = Array.isArray(c.value) ? (c.value as unknown[]) : [0, 0]
      return (
        <div className="flex items-center gap-1">
          <Input
            type="number"
            value={String(pair[0] ?? 0)}
            onChange={(e) => update(index, { value: [toNumber(e.target.value), toNumber(String(pair[1] ?? 0))] })}
            className="h-8 w-24"
          />
          <span className="text-xs text-muted-foreground">~</span>
          <Input
            type="number"
            value={String(pair[1] ?? 0)}
            onChange={(e) => update(index, { value: [toNumber(String(pair[0] ?? 0)), toNumber(e.target.value)] })}
            className="h-8 w-24"
          />
        </div>
      )
    }
    return (
      <Input
        type="number"
        value={String(c.value ?? 0)}
        onChange={(e) => update(index, { value: toNumber(e.target.value) })}
        className="h-8 w-28"
      />
    )
  }

  async function runPreview() {
    setPreviewing(true)
    setPreviewError("")
    try {
      const res = await previewSelection(previewDate, value)
      setPreview(res)
    } catch (err) {
      setPreview(null)
      setPreviewError(err instanceof Error ? err.message : "预览失败")
      toastApiError(err, "预览失败")
    } finally {
      setPreviewing(false)
    }
  }

  return (
    <div className="grid gap-3 rounded-lg border p-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs font-medium">筛选条件（IR）</span>
        <span className="text-[11px] text-muted-foreground">
          引擎只执行这些条件；所有条件同时满足才命中。
        </span>
        <div className="flex-1" />
        <Button
          type="button"
          variant="outline"
          size="xs"
          onClick={() => void runPreview()}
          disabled={previewing || conditions.length === 0}
          title={conditions.length === 0 ? "先添加至少一个条件再预览" : undefined}
        >
          {previewing ? <Loader2 className="animate-spin" /> : null}
          预览命中（{previewDate}）
        </Button>
      </div>

      <div className="space-y-2">
        {conditions.map((c, i) => {
          const kind = kindOf(c.field)
          return (
            <div key={i} className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/20 px-2 py-1.5">
              <Select
                size="sm"
                width="auto"
                value={c.field}
                onChange={(v) => changeField(i, v)}
                options={FIELDS.map((f) => ({ value: f.field, label: f.label }))}
              />
              <Select
                size="sm"
                width="auto"
                value={c.op}
                onChange={(v) => changeOp(i, v)}
                options={OPS[kind].map((o) => ({ value: o.op, label: o.label }))}
              />
              {renderValue(c, i)}
              <div className="flex-1" />
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="删除条件"
                onClick={() => {
                  onChange({ ...value, conditions: conditions.filter((_, j) => j !== i) })
                  setPreview(null)
                }}
              >
                <Trash2 />
              </Button>
            </div>
          )
        })}
        {conditions.length === 0 ? (
          <p className="text-xs text-muted-foreground">还没有条件，至少加一条才能保存。</p>
        ) : null}
      </div>

      <div>
        <Button
          type="button"
          variant="outline"
          size="xs"
          onClick={() => onChange({ ...value, conditions: [...conditions, defaultCondition()] })}
        >
          <Plus />
          添加条件
        </Button>
      </div>

      {preview ? (
        (() => {
          const picks = preview.picks ?? []
          return (
            <div className="rounded-md border bg-muted/30 px-2.5 py-2 text-xs">
              <div className="flex flex-wrap items-center gap-3">
                <span className="text-muted-foreground">预览 {preview.date}</span>
                <span>
                  命中 <span className="font-semibold tabular-nums">{preview.total_picks}</span> 只
                </span>
                <span className="text-red-600 dark:text-red-400">涨停 {preview.limit_up_count}</span>
                <span className="text-amber-600 dark:text-amber-400">炸板 {preview.failed_limit_count}</span>
              </div>
              {picks.length > 0 ? (
                <p className="mt-1 text-muted-foreground">
                  {picks
                    .slice(0, 10)
                    .map((p) => `${p.name}(${p.code})`)
                    .join("、")}
                  {picks.length > 10 ? "…" : ""}
                </p>
              ) : null}
            </div>
          )
        })()
      ) : null}
      {previewError ? <p className="text-xs text-destructive">{previewError}</p> : null}
    </div>
  )
}

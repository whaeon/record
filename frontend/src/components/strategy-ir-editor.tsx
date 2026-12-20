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
import { useIRSchema } from "@/hooks/use-ir-schema"
import {
  SELECTION_OP_LABELS,
  defaultOpFor,
  defaultValueFor,
  defaultWindowFor,
  fieldKind,
  fieldsForDomain,
  findFieldMeta,
  normalizeValueForOp,
  windowOptionLabel,
  type IRFieldMeta,
} from "@/lib/condition-meta"
import { toastApiError } from "@/lib/notify"

function toNumber(raw: string): number {
  const n = Number(raw)
  return Number.isFinite(n) ? n : 0
}

function fallbackMeta(field: string): IRFieldMeta {
  return {
    id: field,
    label: field,
    value_type: "number",
    ops: ["eq", "neq"],
    domains: ["screening"],
    known_at: "intraday",
    window: false,
    window2: false,
    missing: "exclude",
    explain: "",
  }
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
  const { schema, loading, error, reload } = useIRSchema()
  const [previewing, setPreviewing] = useState(false)
  const [preview, setPreview] = useState<PreviewResult | null>(null)
  const [previewError, setPreviewError] = useState("")

  useEffect(() => {
    setPreview(null)
    setPreviewError("")
  }, [previewDate])

  const conditions = value.conditions ?? []
  const fields = fieldsForDomain(schema, "screening")
  const boards = schema?.boards ?? []

  function metaOf(field: string): IRFieldMeta {
    return findFieldMeta(schema, field) ?? fallbackMeta(field)
  }

  function defaultCondition(field?: string): StrategyCondition {
    const preferred = field ?? (fields.some((f) => f.id === "pct_chg") ? "pct_chg" : fields[0]?.id) ?? "pct_chg"
    const meta = metaOf(preferred)
    const op = defaultOpFor(meta, "selection")
    const cond: StrategyCondition = {
      field: meta.id,
      op,
      value: defaultValueFor(meta, op, "selection", schema),
    }
    if (meta.window) cond.window = defaultWindowFor(meta, false)
    if (meta.window2) cond.window2 = defaultWindowFor(meta, true)
    return cond
  }

  function update(index: number, patch: Partial<StrategyCondition>) {
    const next = conditions.map((c, i) => (i === index ? { ...c, ...patch } : c))
    onChange({ ...value, conditions: next })
    setPreview(null)
  }

  function changeField(index: number, field: string) {
    const meta = metaOf(field)
    const op = defaultOpFor(meta, "selection")
    const next: Partial<StrategyCondition> = {
      field: meta.id,
      op,
      value: defaultValueFor(meta, op, "selection", schema),
    }
    next.window = meta.window ? defaultWindowFor(meta, false) : undefined
    next.window2 = meta.window2 ? defaultWindowFor(meta, true) : undefined
    update(index, next)
  }

  function changeOp(index: number, op: string) {
    const meta = metaOf(conditions[index].field)
    update(index, {
      op,
      value: normalizeValueForOp(meta, op, conditions[index].value, schema),
    })
  }

  function renderNumberValue(c: StrategyCondition, index: number) {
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
    if (c.op === "in") {
      const list = Array.isArray(c.value) ? (c.value as unknown[]) : []
      return (
        <Input
          type="text"
          value={list.join(",")}
          placeholder="逗号分隔，如 5,10"
          onChange={(e) => {
            const nums = e.target.value
              .split(/[,，\s]+/)
              .map((s) => Number(s))
              .filter((n) => Number.isFinite(n))
            update(index, { value: nums })
          }}
          className="h-8 w-36"
        />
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

  function renderValue(c: StrategyCondition, index: number, meta: IRFieldMeta) {
    const kind = fieldKind(meta)
    let core: React.ReactNode
    if (kind === "bool") {
      core = (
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
    } else if (kind === "board") {
      if (c.op === "in") {
        const list = Array.isArray(c.value) ? (c.value as string[]) : []
        core = (
          <div className="flex flex-wrap gap-1">
            {boards.map((b) => {
              const checked = list.includes(b.value)
              return (
                <label key={b.value} className="inline-flex items-center gap-1 text-xs">
                  <input
                    type="checkbox"
                    className="size-3.5 accent-primary"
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
        )
      } else {
        const current = Array.isArray(c.value) ? (c.value[0] as string | undefined) : (c.value as string | undefined)
        core = (
          <Select
            size="sm"
            width="auto"
            value={current ?? boards[0]?.value ?? "main"}
            onChange={(v) => update(index, { value: v })}
            options={boards.map((b) => ({ value: b.value, label: b.label }))}
          />
        )
      }
    } else if (kind === "enum") {
      const options = meta.options ?? []
      const current = typeof c.value === "string" ? c.value : options[0]?.value ?? ""
      core = (
        <Select
          size="sm"
          width="auto"
          value={current}
          onChange={(v) => update(index, { value: v })}
          options={options.map((o) => ({ value: o.value, label: o.label }))}
        />
      )
    } else {
      core = renderNumberValue(c, index)
    }
    if (!meta.window) return core
    const offsetControl = meta.offset_support ? (
      <Select
        size="sm"
        width="auto"
        value={String(c.offset ?? 0)}
        onChange={(v) => update(index, { offset: Number(v) })}
        options={[
          { value: "0", label: "近（含当日）" },
          { value: "1", label: "前（不含当日）" },
        ]}
        aria-label="统计范围"
      />
    ) : null
    const windowControl = (key: "window" | "window2", label: string) => {
      const value = c[key] ?? defaultWindowFor(meta, key === "window2")
      if (meta.windows && meta.windows.length > 0) {
        return (
          <div className="flex items-center gap-1">
            <span className="text-xs text-muted-foreground">{label}</span>
            <Select
              size="sm"
              width="auto"
              value={String(value)}
              onChange={(v) => update(index, { [key]: Number(v) })}
              options={meta.windows!.map((w) => ({ value: String(w), label: windowOptionLabel(w) }))}
              aria-label={label}
            />
          </div>
        )
      }
      return (
        <div className="flex items-center gap-1">
          {meta.offset_support ? offsetControl : <span className="text-xs text-muted-foreground">近</span>}
          <Input
            type="number"
            value={String(value)}
            onChange={(e) => update(index, { [key]: Math.max(1, Math.min(250, Number(e.target.value) || 10)) })}
            className="h-8 w-20"
          />
          <span className="text-xs text-muted-foreground">个交易日</span>
        </div>
      )
    }
    return (
      <div className="flex flex-wrap items-center gap-2">
        {windowControl("window", meta.window2 ? "短周期" : "周期")}
        {meta.window2 ? windowControl("window2", "长周期") : null}
        {core}
        <span className="text-[10px] text-muted-foreground">（{meta.label}）</span>
      </div>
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

  if (!schema) {
    return (
      <div className="flex flex-wrap items-center gap-2 rounded-lg border p-3 text-xs text-muted-foreground">
        <span>{loading ? "加载条件字段…" : `条件字段加载失败：${error || "未知错误"}`}</span>
        {!loading ? (
          <Button type="button" variant="outline" size="xs" onClick={() => void reload()}>
            重试
          </Button>
        ) : null}
      </div>
    )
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
          const meta = metaOf(c.field)
          const fieldOptions = fields.some((f) => f.id === meta.id)
            ? fields
            : [meta, ...fields]
          const opOptions = meta.ops.map((op) => ({ value: op, label: SELECTION_OP_LABELS[op] ?? op }))
          return (
            <div key={i} className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/20 px-2 py-1.5">
              <Select
                size="sm"
                width="auto"
                value={c.field}
                onChange={(v) => changeField(i, v)}
                options={fieldOptions.map((f) => ({ value: f.id, label: f.label }))}
              />
              <Select
                size="sm"
                width="auto"
                value={c.op}
                onChange={(v) => changeOp(i, v)}
                options={opOptions}
              />
              {renderValue(c, i, meta)}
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

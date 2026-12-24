import type { StrategyCondition, StrategyIR } from "@/api/strategies"
import { SELECTION_OP_LABELS, boardLabel, fieldOptionLabel, findFieldMeta, type IRSchema } from "@/lib/condition-meta"

// 展示层：把 IR 条件翻译成中文，供策略追踪、策略管理等复用；字段与板块
// 标签来自 /api/ir/schema，不在前端复制字段表。

function fmtNumber(v: unknown): string {
  return typeof v === "number" && Number.isFinite(v) ? String(v) : String(v ?? "")
}

export function explainCondition(c: StrategyCondition, schema?: IRSchema | null): string {
  const meta = findFieldMeta(schema, c.field)
  let field = meta?.label ?? c.field
  const offsetPrefix = c.offset === 1 ? "前" : "近"
  if (c.field === "close_vs_ma_pct" && c.window) {
    field = `股价相对${c.window}日均线(%)`
  } else if (c.field === "ma_compare_pct" && c.window && c.window2) {
    field = `${c.window}日线相对${c.window2}日线(%)`
  } else if (c.field === "ma_vs_prev_ma_pct" && c.window) {
    field = `${c.window}日均线相对昨日${c.window}日均线(%)`
  } else if (c.window && meta?.window) {
    field = `${offsetPrefix}${c.window}日${meta.label}`
  }
  const directSym = SELECTION_OP_LABELS[c.op]
  if (
    typeof c.value === "number" &&
    c.value === 0 &&
    ["gt", "gte", "lt", "lte"].includes(c.op)
  ) {
    if (c.field === "ma_compare_pct" && c.window && c.window2) {
      return `${c.window}日线 ${directSym} ${c.window2}日线`
    }
    if (c.field === "close_vs_ma_pct" && c.window) {
      return `股价 ${directSym} ${c.window}日均线`
    }
    if (c.field === "ma_vs_prev_ma_pct" && c.window) {
      return `${c.window}日均线 ${directSym} 昨日${c.window}日均线`
    }
  }
  if (c.op === "between") {
    const pair = Array.isArray(c.value) ? (c.value as unknown[]) : []
    return `${field} ${fmtNumber(pair[0])} ~ ${fmtNumber(pair[1])}`
  }
  if (c.op === "in") {
    const list = Array.isArray(c.value) ? (c.value as unknown[]) : []
    const labels = list.map((v) => (typeof v === "string" ? boardLabel(schema, v) : fmtNumber(v)))
    return `${field} 属于 ${labels.join("/")}`
  }
  if (typeof c.value === "boolean") {
    if (c.field === "open_limit") return c.value ? "开盘价 = 涨停价" : "开盘价 ≠ 涨停价"
    if (c.field === "prev_limit_up") return c.value ? "昨日涨停" : "昨日未涨停"
    if (c.field === "prev_limit_down") return c.value ? "昨日跌停" : "昨日未跌停"
    if (
      c.field === "had_consecutive_board" ||
      c.field === "had_limit_up" ||
      c.field === "had_limit_down"
    ) {
      const want = c.op === "neq" ? !c.value : c.value
      const base = c.window
        ? c.field === "had_consecutive_board"
          ? `${offsetPrefix}${c.window}日曾连板`
          : c.field === "had_limit_up"
            ? `${offsetPrefix}${c.window}日曾涨停`
            : `${offsetPrefix}${c.window}日有跌停`
        : field
      if (want) return base
      if (c.field === "had_consecutive_board") return base.replace("曾连板", "未连板")
      if (c.field === "had_limit_up") return base.replace("曾涨停", "未涨停")
      return base.replace("有跌停", "无跌停")
    }
    const crossNames: Record<string, string> = {
      price_cross_up_ma: c.window ? `股价上穿${c.window}日均线` : "",
      price_cross_down_ma: c.window ? `股价下穿${c.window}日均线` : "",
      ma_cross_up: c.window && c.window2 ? `${c.window}日线上穿${c.window2}日线` : "",
      ma_cross_down: c.window && c.window2 ? `${c.window}日线下穿${c.window2}日线` : "",
    }
    const crossName = crossNames[c.field]
    if (crossName) {
      const want = c.op === "neq" ? !c.value : c.value
      return want ? crossName : crossName.replace("上穿", "未上穿").replace("下穿", "未下穿")
    }
    return c.value ? field : `非${field}`
  }
  if (meta?.value_type === "enum") {
    return `${field} ${SELECTION_OP_LABELS[c.op] ?? c.op} ${fieldOptionLabel(meta, c.value)}`
  }
  return `${field} ${SELECTION_OP_LABELS[c.op] ?? c.op} ${fmtNumber(c.value)}`
}

export function explainIR(ir: StrategyIR | undefined | null, schema?: IRSchema | null): string[] {
  if (!ir || !Array.isArray(ir.conditions)) return []
  return ir.conditions.map((c) => explainCondition(c, schema))
}

// explainResult renders a condition's actual value for the evidence table.
export function explainResult(v: unknown, schema?: IRSchema | null): string {
  if (v === null || v === undefined) return "—"
  if (typeof v === "boolean") return v ? "是" : "否"
  if (typeof v === "number") {
    return Number.isInteger(v) ? String(v) : v.toFixed(2)
  }
  if (typeof v === "string") return boardLabel(schema, v)
  return String(v)
}

// conditionText renders one evidence row's condition (threshold included).
export function conditionText(
  c: {
    field: string
    op: string
    window?: number
    window2?: number
    offset?: number
    value: unknown
  },
  schema?: IRSchema | null
): string {
  return explainCondition(
    { field: c.field, op: c.op, window: c.window, window2: c.window2, offset: c.offset, value: c.value },
    schema
  )
}

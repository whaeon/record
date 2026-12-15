import type { StrategyCondition, StrategyIR } from "@/api/strategies"
import { boardLabel, findFieldMeta, type IRSchema } from "@/lib/condition-meta"

// 展示层：把 IR 条件翻译成中文，供策略追踪、策略管理等复用；字段与板块
// 标签来自 /api/ir/schema，不在前端复制字段表。
const OP_LABELS: Record<string, string> = {
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  eq: "=",
  neq: "≠",
  in: "属于",
}

function fmtNumber(v: unknown): string {
  return typeof v === "number" && Number.isFinite(v) ? String(v) : String(v ?? "")
}

export function explainCondition(c: StrategyCondition, schema?: IRSchema | null): string {
  const meta = findFieldMeta(schema, c.field)
  let field = meta?.label ?? c.field
  if (c.window && meta?.window) {
    field = `近${c.window}日${meta.label}`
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
    return c.value ? field : `非${field}`
  }
  return `${field} ${OP_LABELS[c.op] ?? c.op} ${fmtNumber(c.value)}`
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
    value: unknown
  },
  schema?: IRSchema | null
): string {
  return explainCondition({ field: c.field, op: c.op, window: c.window, value: c.value }, schema)
}

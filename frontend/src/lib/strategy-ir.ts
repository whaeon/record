import type { StrategyCondition, StrategyIR } from "@/api/strategies"

// 展示层：把 IR 条件翻译成中文，供策略追踪与策略管理复用。
const FIELD_LABELS: Record<string, string> = {
  pct_chg: "涨幅(%)",
  amplitude: "振幅(%)",
  open_pct: "开盘涨幅(%)",
  high_ratio: "最高/昨收",
  close: "股价(元)",
  free_float_mktcap: "自由流通市值(亿)",
  consecutive_count: "连板数",
  list_days: "上市天数",
  prev_limit_up: "昨日涨停",
  is_st: "ST",
  open_limit: "开盘涨停",
  window_range_pct: "区间高低差(%)",
  window_amplitude_pct: "区间振幅(%)",
  board: "板块",
}

const OP_LABELS: Record<string, string> = {
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  eq: "=",
  neq: "≠",
  in: "属于",
}

const BOARD_LABELS: Record<string, string> = {
  main: "主板",
  gem: "创业板",
  star: "科创板",
  bse: "北交所",
}

function fmtNumber(v: unknown): string {
  return typeof v === "number" && Number.isFinite(v) ? String(v) : String(v ?? "")
}

export function explainCondition(c: StrategyCondition): string {
  let field = FIELD_LABELS[c.field] ?? c.field
  if (c.field === "window_range_pct" && c.window) {
    field = `近${c.window}日区间高低差(%)`
  }
  if (c.field === "window_amplitude_pct" && c.window) {
    field = `近${c.window}日区间振幅(%)`
  }
  if (c.op === "between") {
    const pair = Array.isArray(c.value) ? (c.value as unknown[]) : []
    return `${field} ${fmtNumber(pair[0])} ~ ${fmtNumber(pair[1])}`
  }
  if (c.op === "in") {
    const list = Array.isArray(c.value) ? (c.value as string[]) : []
    return `${field} 属于 ${list.map((b) => BOARD_LABELS[b] ?? b).join("/")}`
  }
  if (typeof c.value === "boolean") {
    if (c.field === "open_limit") return c.value ? "开盘价 = 涨停价" : "开盘价 ≠ 涨停价"
    if (c.field === "prev_limit_up") return c.value ? "昨日涨停" : "昨日未涨停"
    return c.value ? field : `非${field}`
  }
  return `${field} ${OP_LABELS[c.op] ?? c.op} ${fmtNumber(c.value)}`
}

export function explainIR(ir: StrategyIR | undefined | null): string[] {
  if (!ir || !Array.isArray(ir.conditions)) return []
  return ir.conditions.map(explainCondition)
}


// explainResult renders a condition's actual value for the evidence table.
export function explainResult(v: unknown): string {
  if (v === null || v === undefined) return "—"
  if (typeof v === "boolean") return v ? "是" : "否"
  if (typeof v === "number") {
    return Number.isInteger(v) ? String(v) : v.toFixed(2)
  }
  if (typeof v === "string") return BOARD_LABELS[v] ?? v
  return String(v)
}

// conditionText renders one evidence row's condition (threshold included).
export function conditionText(c: {
  field: string
  op: string
  window?: number
  value: unknown
}): string {
  return explainCondition({ field: c.field, op: c.op, window: c.window, value: c.value })
}

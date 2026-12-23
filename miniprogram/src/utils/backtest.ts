import type { BacktestConfig, IRFieldMeta, IRValueType, IRSchema, TradeActionRule, TradeCondition, TradeSize } from "../types/api"

export type RuleKind = "entry" | "add" | "reduce" | "clear"

export interface RuleDraft {
  logic: "and" | "or"
  conditions: TradeCondition[]
  size?: TradeSize
  fraction?: number
  at?: "intraday" | "open" | "close"
}

export interface BacktestFormValues {
  execution: "daily" | "minute" | "auto"
  initialCapital: number
  equityPct: number
  maxTranches: number
  maxPositions: number
  maxHoldingDays: number
  maxPositionPct: number
  maxTotalPct: number
  completeness: number
  slippage: number
  commission: number
  minCommission: number
  stamp: number
  transfer: number
  failedBoardStop: boolean
  minBoardFills: number
}

export interface BacktestRules {
  entry: RuleDraft[]
  add: RuleDraft[]
  reduce: RuleDraft[]
  clear: RuleDraft[]
}

export const OP_LABELS: Record<string, string> = {
  eq: "=",
  neq: "≠",
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  between: "区间",
  in: "属于",
}

export function fieldKind(meta: IRFieldMeta | undefined): IRValueType {
  return meta?.value_type ?? "number"
}

export function fieldMetaOf(schema: IRSchema | null | undefined, field: string): IRFieldMeta | undefined {
  return schema?.fields.find((f) => f.id === field)
}

export function fieldsForTrade(schema: IRSchema | null | undefined, allowCloseOnly = false): IRFieldMeta[] {
  if (!schema) return []
  return schema.fields.filter((f) => f.domains.includes("trade_trigger") && (allowCloseOnly || f.known_at !== "close"))
}

export function conditionValueText(meta: IRFieldMeta | undefined, cond: TradeCondition, schema?: IRSchema | null): string {
  const kind = fieldKind(meta)
  const op = OP_LABELS[cond.op] ?? cond.op
  const label = meta?.label || cond.field
  if (kind === "bool") return `${label} ${op} ${cond.value ? "是" : "否"}`
  if (kind === "board") {
    const boards = schema?.boards || []
    const text = (v: unknown) => boards.find((b) => b.value === String(v))?.label ?? String(v)
    if (cond.op === "in" && Array.isArray(cond.value)) return `${label} ${op} ${cond.value.map(text).join("/")}`
    return `${label} ${op} ${text(cond.value)}`
  }
  if (kind === "enum") {
    const labelOf = (v: unknown) => meta?.options?.find((o) => o.value === String(v))?.label ?? String(v)
    return `${label} ${op} ${labelOf(cond.value)}`
  }
  if (cond.op === "between" && Array.isArray(cond.value)) {
    return `${label} ${op} ${cond.value[0]}~${cond.value[1]}`
  }
  if (cond.op === "in" && Array.isArray(cond.value)) {
    return `${label} ${op} ${cond.value.join("/")}`
  }
  return `${label} ${op} ${String(cond.value)}`
}

export function describeTradeRule(rule: { logic: "and" | "or"; conditions: TradeCondition[] }, schema?: IRSchema | null): string {
  if (!rule || !rule.conditions || rule.conditions.length === 0) return "无额外条件"
  return rule.conditions
    .map((cond) => conditionValueText(fieldMetaOf(schema, cond.field), cond, schema))
    .join(rule.logic === "or" ? " 或 " : " 且 ")
}

const ACTION_LABELS: Record<string, string> = { open: "建仓", add: "加仓", reduce: "减仓", clear: "清仓" }
const AT_LABELS: Record<string, string> = { open: "开盘", close: "收盘" }

export function describeActionRule(rule: TradeActionRule, schema?: IRSchema | null): string {
  const action = rule.action
  const parts: string[] = [ACTION_LABELS[action] || action]
  if (action === "clear" && rule.at) parts.push(AT_LABELS[rule.at] || rule.at)
  if (action === "reduce" && typeof rule.fraction === "number") parts.push(`减 ${Math.round(rule.fraction * 100)}%`)
  return `${parts.join(" · ")}：${describeTradeRule(rule.trigger, schema)}`
}

export function describeOrderReason(reason: string, rules: TradeActionRule[], schema?: IRSchema | null): string {
  const legacy: Record<string, string> = {
    entry_limit: "打板建仓",
    add_limit: "涨停加仓",
    exit_open: "开盘卖出",
    exit_close: "收盘卖出",
    range_end: "回测结束平仓",
    max_holding: "超过最长持有天数",
  }
  if (legacy[reason]) return legacy[reason]
  const m = /^(?:rule:)?(.+?)(?:@(daily|minute))?$/.exec(reason)
  if (!m) return reason
  const rule = rules.find((r) => r.id === m[1])
  if (!rule) return reason
  const mode = m[2] === "minute" ? "（分钟）" : m[2] === "daily" ? "（日线）" : ""
  return `${describeActionRule(rule, schema)}${mode}`
}

export function buildBacktestConfig(form: BacktestFormValues, rules: BacktestRules): BacktestConfig {
  const trigger = (rule: RuleDraft) => ({
    logic: rule.logic,
    conditions: rule.conditions.map((c) => {
      const out: TradeCondition = { field: c.field, op: c.op, value: Array.isArray(c.value) ? [...c.value] : c.value }
      if (c.window !== undefined) out.window = c.window
      if (c.window2 !== undefined) out.window2 = c.window2
      return out
    }),
  })
  const actionRules: TradeActionRule[] = [
    ...rules.entry.map((r, i) => ({ id: `entry_${i + 1}`, action: "open" as const, trigger: trigger(r), ...(r.size ? { size: { ...r.size } } : {}) })),
    ...rules.add.map((r, i) => ({ id: `add_${i + 1}`, action: "add" as const, trigger: trigger(r), ...(r.size ? { size: { ...r.size } } : {}) })),
    ...rules.reduce.map((r, i) => ({ id: `reduce_${i + 1}`, action: "reduce" as const, fraction: r.fraction as number, trigger: trigger(r) })),
    ...rules.clear.map((r, i) => ({
      id: `clear_${i + 1}`,
      action: "clear" as const,
      ...(r.at && r.at !== "intraday" ? { at: r.at } : {}),
      trigger: trigger(r),
    })),
  ]
  return {
    version: 2,
    fill: { mode: "touch" },
    execution: { level: form.execution },
    rules: actionRules,
    size: {
      initial_capital: form.initialCapital,
      equity_pct: form.equityPct / 100,
      max_position_pct: form.maxPositionPct / 100,
      max_total_pct: form.maxTotalPct / 100,
      allow_add_on_entry_day: false,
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
    intraday_guard: {
      failed_board_stop: form.failedBoardStop,
      min_board_fills: form.minBoardFills,
    },
  }
}

export function validateCondition(cond: TradeCondition, schema: IRSchema, allowCloseOnly: boolean): string {
  if (!cond.field) return "请选择条件字段"
  const meta = fieldMetaOf(schema, cond.field)
  if (!meta || !meta.domains.includes("trade_trigger")) return `未知条件字段 ${cond.field}`
  if (!allowCloseOnly && meta.known_at === "close") return `「${meta.label}」仅支持收盘时点，不能用于入场/加仓/减仓规则`
  if (!cond.op) return `请为「${meta.label}」选择操作符`
  if (!meta.ops.includes(cond.op)) return `「${meta.label}」不支持操作符 ${cond.op}`
  if (meta.window) {
    if (!Number.isInteger(cond.window) || (cond.window || 0) < 1 || (cond.window || 0) > 250) {
      return `请填写「${meta.label}」的周期（1~250 的整数）`
    }
  }
  if (meta.window2) {
    if (!Number.isInteger(cond.window2) || (cond.window2 || 0) < 1 || (cond.window2 || 0) > 250) {
      return `请填写「${meta.label}」的第二周期（1~250 的整数）`
    }
  }
  const kind = fieldKind(meta)
  if (kind === "bool") {
    if (typeof cond.value !== "boolean") return `请选择「${meta.label}」的值`
    return ""
  }
  if (kind === "board") {
    if (cond.op === "in") {
      if (!Array.isArray(cond.value) || cond.value.length === 0 || cond.value.some((v) => typeof v !== "string" || !v)) {
        return `请为「${meta.label}」选择至少一个板块`
      }
    } else if (typeof cond.value !== "string" || !cond.value) {
      return `请为「${meta.label}」选择板块`
    }
    return ""
  }
  if (kind === "enum") {
    if (typeof cond.value !== "string" || !meta.options?.some((o) => o.value === cond.value)) {
      return `请为「${meta.label}」选择有效选项`
    }
    return ""
  }
  if (cond.op === "between") {
    if (!Array.isArray(cond.value) || cond.value.length !== 2 || cond.value.some((v) => typeof v !== "number" || !Number.isFinite(v))) {
      return `「${meta.label}」的区间需要填写两个有效数字`
    }
    return ""
  }
  if (cond.op === "in") {
    if (!Array.isArray(cond.value) || cond.value.length === 0 || cond.value.some((v) => typeof v !== "number" || !Number.isFinite(v))) {
      return `「${meta.label}」的候选值需填写至少一个数字，用逗号分隔`
    }
    return ""
  }
  if (typeof cond.value !== "number" || !Number.isFinite(cond.value)) {
    return `请填写「${meta.label}」的有效数字`
  }
  return ""
}

export function validateRuleDraft(rule: RuleDraft, kind: RuleKind, schema: IRSchema, index: number): string {
  const groupLabel: Record<RuleKind, string> = { entry: "建仓", add: "加仓", reduce: "减仓", clear: "清仓" }
  const label = `${groupLabel[kind]}规则 ${index + 1}`
  if (rule.logic !== "and" && rule.logic !== "or") return `${label}的逻辑无效`
  if (rule.conditions.length === 0) return `${label} 尚未添加触发条件`
  for (let i = 0; i < rule.conditions.length; i += 1) {
    const err = validateCondition(rule.conditions[i], schema, kind === "clear")
    if (err) return `${label} 条件 ${i + 1}：${err}`
  }
  if (kind === "entry" || kind === "add") {
    if (rule.size) {
      if (rule.size.type !== "pct" && rule.size.type !== "amount") return `${label} 的买入仓位类型无效`
      if (typeof rule.size.value !== "number" || !Number.isFinite(rule.size.value) || rule.size.value <= 0) {
        return `${label} 请填写有效的买入仓位（必须大于 0）`
      }
      if (rule.size.type === "pct" && rule.size.value > 1) return `${label} 的权益比例不能超过 100%`
    }
  }
  if (kind === "reduce") {
    const fraction = rule.fraction
    if (typeof fraction !== "number" || !Number.isFinite(fraction) || fraction <= 0 || fraction > 1) {
      return `${label} 请填写减仓比例（1%~100%）`
    }
  }
  if (kind === "clear") {
    if (rule.at !== "intraday" && rule.at !== "open" && rule.at !== "close") return `${label} 请选择清仓判断时点`
  }
  return ""
}

export function describeBacktestConfig(config: BacktestConfig | undefined, schema?: IRSchema | null): string[] {
  if (!config) return []
  const lines: string[] = []
  const levelMap: Record<string, string> = { daily: "日线", minute: "分钟", auto: "自动" }
  const size = config.size as Record<string, unknown> | undefined
  const fees = config.fees as Record<string, unknown> | undefined
  const data = config.data as Record<string, unknown> | undefined
  const guard = config.intraday_guard as Record<string, unknown> | undefined
  const execLevel = ((config.execution as Record<string, unknown> | undefined)?.level as string) || "daily"
  lines.push(`撮合级别：${levelMap[execLevel] || execLevel} · 成交假设：触及涨停价即成交`)
  if (size) {
    lines.push(`初始资金：¥${Number(size.initial_capital || 0).toLocaleString("zh-CN")} · 每次权益：${Math.round(Number(size.equity_pct || 0) * 100)}%`)
    lines.push(`同票最多买入：${size.max_tranches} 笔 · 最大持仓：${size.max_positions} 只 · 最长持有：${size.max_holding_days} 个交易日`)
    lines.push(`单票上限：${Math.round(Number(size.max_position_pct || 0) * 100)}% · 总仓上限：${Math.round(Number(size.max_total_pct || 0) * 100)}% · 建仓当日加仓：${size.allow_add_on_entry_day ? "允许" : "不允许"}`)
  }
  if (fees) {
    lines.push(`佣金：${Number(fees.commission_rate || 0) * 100}%（最低 ¥${fees.min_commission}）· 印花税：${Number(fees.stamp_rate || 0) * 100}%（卖出）· 过户费：${Number(fees.transfer_rate || 0) * 100}% · 滑点：${Number(fees.slippage || 0) * 100}%`)
  }
  if (data) {
    lines.push(`完整度告警阈值：${Math.round(Number(data.completeness_ratio || 0) * 100)}% · 涨跌停池校验：${data.require_limit_pool === false ? "关闭" : "开启"}`)
  }
  if (guard) {
    lines.push(`炸板熔断：${guard.failed_board_stop ? `开启（当日打板成交达到 ${guard.min_board_fills} 笔后）` : "关闭"}`)
  }
  const rules = (config.rules as TradeActionRule[] | undefined) || []
  if (rules.length > 0) {
    rules.forEach((rule) => lines.push(`规则：${describeActionRule(rule, schema)}`))
  } else {
    lines.push("规则：旧版配置（无规则列表）")
  }
  return lines
}

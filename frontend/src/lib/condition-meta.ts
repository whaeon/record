import type { IRDomain, IRFieldMeta, IRSchema, IRValueType } from "@/api/ir"

export type { IRDomain, IRFieldMeta, IRSchema, IRValueType }

export const SELECTION_OP_LABELS: Record<string, string> = {
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
  eq: "=",
  neq: "≠",
  between: "区间",
  in: "属于",
}

export const TRADE_OP_LABELS: Record<string, string> = {
  eq: "等于",
  neq: "不等于",
  gt: "大于",
  gte: "大于等于",
  lt: "小于",
  lte: "小于等于",
  between: "区间",
  in: "属于",
}

export function findFieldMeta(schema: IRSchema | null | undefined, field: string): IRFieldMeta | undefined {
  return schema?.fields.find((f) => f.id === field)
}

export function fieldKind(meta: IRFieldMeta | undefined): IRValueType {
  return meta?.value_type ?? "number"
}

export function fieldsForDomain(
  schema: IRSchema | null | undefined,
  domain: IRDomain,
  opts: { allowCloseOnly?: boolean } = {}
): IRFieldMeta[] {
  if (!schema) return []
  return schema.fields.filter((f) => {
    if (!f.domains.includes(domain)) return false
    if (domain === "trade_trigger" && !opts.allowCloseOnly && f.known_at === "close") return false
    return true
  })
}

export function boardLabel(schema: IRSchema | null | undefined, value: string): string {
  return schema?.boards.find((b) => b.value === value)?.label ?? value
}

export function fieldOptionLabel(meta: IRFieldMeta | undefined, value: unknown): string {
  const raw = String(value ?? "")
  return meta?.options?.find((o) => o.value === raw)?.label ?? raw
}

export function defaultBoardValue(schema: IRSchema | null | undefined): string {
  if (!schema || schema.boards.length === 0) return "main"
  return schema.boards.find((b) => b.value === "main")?.value ?? schema.boards[0].value
}

export function defaultValueFor(meta: IRFieldMeta | undefined, op: string, mode: "selection" | "trade", schema?: IRSchema | null): unknown {
  const kind = fieldKind(meta)
  if (kind === "bool") return mode === "selection" ? true : false
  if (kind === "board") {
    const fallback = defaultBoardValue(schema)
    if (op === "in") return mode === "selection" ? [fallback] : []
    return fallback
  }
  if (kind === "enum") return meta?.options?.[0]?.value ?? ""
  if (op === "between") return [0, 0]
  if (op === "in") return []
  if (meta?.id === "holding_days") return 1
  return 0
}

export function defaultWindowFor(meta: IRFieldMeta | undefined, second = false): number {
  const presets = meta?.windows ?? []
  if (presets.length > 0) {
    if (second) {
      const preferred = presets.find((v) => v > (presets[0] ?? 0))
      return preferred ?? presets[0]
    }
    return presets[0]
  }
  return second ? 20 : 10
}

export function windowOptionLabel(v: number): string {
  switch (v) {
    case 5: return "5日（周线）"
    case 10: return "10日"
    case 20: return "20日（月线）"
    case 60: return "60日（季线）"
    case 120: return "120日（半年线）"
    case 250: return "250日（年线）"
    default: return `${v}日`
  }
}

export function defaultOpFor(meta: IRFieldMeta | undefined, mode: "selection" | "trade"): string {
  if (!meta || meta.ops.length === 0) return "eq"
  if (mode === "trade") {
    return meta.ops.includes("eq") ? "eq" : meta.ops[0]
  }
  return meta.ops[0]
}

export function normalizeValueForOp(meta: IRFieldMeta | undefined, op: string, value: unknown, schema?: IRSchema | null): unknown {
  const kind = fieldKind(meta)
  if (kind === "bool") return typeof value === "boolean" ? value : false
  if (kind === "board") {
    const fallback = defaultBoardValue(schema)
    if (op === "in") {
      if (Array.isArray(value)) return value.filter((v): v is string => typeof v === "string")
      if (typeof value === "string" && value) return [value]
      return []
    }
    if (Array.isArray(value)) return typeof value[0] === "string" ? value[0] : fallback
    return typeof value === "string" && value ? value : fallback
  }
  if (kind === "enum") {
    if (typeof value === "string" && meta?.options?.some((o) => o.value === value)) return value
    return meta?.options?.[0]?.value ?? ""
  }
  if (op === "between") {
    return Array.isArray(value) && value.length === 2 ? value : [0, 0]
  }
  if (op === "in") {
    return Array.isArray(value) ? value : []
  }
  return typeof value === "number" ? value : 0
}

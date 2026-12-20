import { apiFetch, parseJson } from "@/lib/http"

export type IRValueType = "number" | "bool" | "board" | "enum"
export type IRDomain = "screening" | "trade_trigger"
export type IRKnownAt = "open" | "intraday" | "close"

export type IRFieldMeta = {
  id: string
  label: string
  value_type: IRValueType
  ops: string[]
  domains: IRDomain[]
  known_at: IRKnownAt
  window: boolean
  window2?: boolean
  windows?: number[]
  options?: IRBoardOption[]
  offset_support?: boolean
  missing: string
  explain: string
  help?: string
}

export type IRBoardOption = {
  value: string
  label: string
}

export type IRSchema = {
  version: number
  fields: IRFieldMeta[]
  boards: IRBoardOption[]
}

let cachedSchema: IRSchema | null = null
let pending: Promise<IRSchema> | null = null

export function getCachedIRSchema(): IRSchema | null {
  return cachedSchema
}

export function resetIRSchemaCache() {
  cachedSchema = null
  pending = null
}

export async function loadIRSchema(force = false): Promise<IRSchema> {
  if (force) {
    cachedSchema = null
    pending = null
  }
  if (cachedSchema) return cachedSchema
  if (!pending) {
    pending = apiFetch("/api/ir/schema")
      .then((res) => parseJson<IRSchema>(res))
      .then((schema) => {
        cachedSchema = schema
        pending = null
        return schema
      })
      .catch((err) => {
        pending = null
        throw err
      })
  }
  return pending
}

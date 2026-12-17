import { ApiError, apiFetch, parseJson, readError } from "@/lib/http"
import type { StrategyCondition, StrategyIR } from "@/api/strategies"

export type GrammarStatus = "draft" | "active" | "archived"

export type GrammarSummary = {
  id: number
  version: number
  status: GrammarStatus
  note: string
  created_at: string
  published_at: string
}

export type GrammarPatternToken = {
  kind: string
  [key: string]: unknown
}

export type GrammarEmitOp = string | Record<string, unknown>

export type GrammarEmit = {
  field: string
  op: GrammarEmitOp
  value: unknown
  window?: string | number
  window2?: string | number
  value_transform?: string
  sort?: boolean
  value_map?: Record<string, unknown>
  [key: string]: unknown
}

export type GrammarTemplate = {
  id: string
  category?: string
  priority?: number
  enabled?: boolean
  pattern: GrammarPatternToken[]
  emit: GrammarEmit[]
  examples?: string[]
  [key: string]: unknown
}

export type GrammarAlias = {
  phrase: string
  target: string
  [key: string]: unknown
}

export type GrammarSynonym = {
  from: string
  to: string
  [key: string]: unknown
}

export type GrammarDefinition = {
  schema_version: number
  operator_words: Record<string, string[]>
  units: Record<string, string[]>
  aliases: GrammarAlias[]
  synonyms: GrammarSynonym[]
  exclude_words?: string[]
  templates: GrammarTemplate[]
  examples?: string[]
  [key: string]: unknown
}

export type GrammarVersion = GrammarSummary & {
  definition: GrammarDefinition
}

export type GrammarValidation = {
  valid: boolean
  errors: string[]
  warnings: string[]
}

export type ParseClause = {
  raw: string
  normalized: string
  status: "recognized" | "unrecognized" | string
  rule_id: string | null
  matched_text: string
  conditions: StrategyCondition[]
  reason: string
}

export type ParseTestResult = {
  text: string
  grammar_version: number
  ir: StrategyIR
  explanation: string[]
  clauses: ParseClause[]
  warnings: string[]
  baseline?: ParseTestResult
}

export type ParseTestResponse = {
  results: ParseTestResult[]
  summary: {
    recognized_clauses: number
    unrecognized_clauses: number
    changed: number
  }
}

export type ParseUnknownItem = {
  normalized: string
  fragment: string
  count: number
  first_seen: string
  last_seen: string
  first_grammar_version: number
  last_grammar_version: number
  status: "open" | "resolved" | "ignored" | string
  resolved_version: number | null
  sample_count: number
}

export type ParseUnknownList = {
  items: ParseUnknownItem[]
  total: number
}

export type ParseUnknownSample = {
  sample_text: string
  grammar_version: number
  seen_at: string
}

export type ParseUnknownSamples = {
  normalized: string
  fragment: string
  samples: ParseUnknownSample[]
}

export type ParseRecheckResult = {
  grammar_version: number
  checked: number
  resolved: string[]
  still_unrecognized: string[]
}

export type ParseCorpus = {
  strategies: Array<{
    id: number
    name: string
    detail: string
    is_active: boolean
    updated_at: string
  }>
  revisions: Array<{
    strategy_id: number
    strategy_name: string
    revision_id: number
    detail: string
    note: string
    changed_at: string
  }>
}

export type ParseUnknownFilters = {
  limit?: number
  status?: string
  grammar_version?: number
  q?: string
}

export async function listParseGrammars(status?: GrammarStatus): Promise<GrammarSummary[]> {
  const qs = status ? `?status=${encodeURIComponent(status)}` : ""
  const res = await apiFetch(`/api/admin/parse/grammars${qs}`)
  return parseJson<GrammarSummary[]>(res)
}

export async function getParseGrammar(id: number): Promise<GrammarVersion> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}`)
  return parseJson<GrammarVersion>(res)
}

export async function createParseGrammar(input: {
  note?: string
  definition?: GrammarDefinition
} = {}): Promise<GrammarVersion> {
  const res = await apiFetch("/api/admin/parse/grammars", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<GrammarVersion>(res)
}

export async function updateParseGrammar(
  id: number,
  input: { definition: GrammarDefinition; note?: string }
): Promise<GrammarVersion> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<GrammarVersion>(res)
}

export async function deleteParseGrammar(id: number): Promise<void> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}`, { method: "DELETE" })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}

export async function validateParseGrammar(id: number): Promise<GrammarValidation> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}/validate`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: "{}",
  })
  return parseJson<GrammarValidation>(res)
}

export async function testParseGrammar(
  id: number,
  input: { texts: string[]; compare_active?: boolean }
): Promise<ParseTestResponse> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}/test`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ParseTestResponse>(res)
}

export async function publishParseGrammar(id: number): Promise<GrammarSummary> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}/publish`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: "{}",
  })
  return parseJson<GrammarSummary>(res)
}

export async function activateParseGrammar(id: number): Promise<GrammarSummary> {
  const res = await apiFetch(`/api/admin/parse/grammars/${id}/activate`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: "{}",
  })
  return parseJson<GrammarSummary>(res)
}

export async function listParseUnknowns(
  filters: ParseUnknownFilters = {}
): Promise<ParseUnknownList> {
  const q = new URLSearchParams()
  if (filters.limit != null) q.set("limit", String(filters.limit))
  if (filters.status) q.set("status", filters.status)
  if (filters.grammar_version != null) q.set("grammar_version", String(filters.grammar_version))
  if (filters.q?.trim()) q.set("q", filters.q.trim())
  const qs = q.toString()
  const res = await apiFetch(`/api/admin/parse/unknowns${qs ? `?${qs}` : ""}`)
  return parseJson<ParseUnknownList>(res)
}

export async function getParseUnknownSamples(
  normalized: string,
  limit = 20
): Promise<ParseUnknownSamples> {
  const res = await apiFetch(
    `/api/admin/parse/unknowns/${encodeURIComponent(normalized)}/samples?limit=${limit}`
  )
  return parseJson<ParseUnknownSamples>(res)
}

export async function setParseUnknownStatus(
  normalized: string,
  status: "open" | "ignored" | "resolved"
): Promise<{ normalized: string; status: string }> {
  const res = await apiFetch(
    `/api/admin/parse/unknowns/${encodeURIComponent(normalized)}/status`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ status }),
    }
  )
  return parseJson(res)
}

export async function recheckParseUnknowns(input: {
  grammar_id?: number
  apply?: boolean
}): Promise<ParseRecheckResult> {
  const res = await apiFetch("/api/admin/parse/unknowns/recheck", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ParseRecheckResult>(res)
}

export async function getParseCorpus(): Promise<ParseCorpus> {
  const res = await apiFetch("/api/admin/parse/corpus")
  return parseJson<ParseCorpus>(res)
}

import { ApiError, apiFetch, parseJson, readError } from "@/lib/http"

export type ParseUnknown = {
  normalized: string
  fragment: string
  count: number
  first_seen: string
  last_seen: string
  sample_detail: string
  parser_version: number
  status: "new" | "mapped" | "ignored" | string
}

export type ParseLexiconEntry = {
  id: number
  phrase: string
  normalized: string
  kind: "synonym" | "clause" | string
  mapping: string
  enabled: boolean
  source: string
  created_at: string
}

export async function listParseUnknowns(limit = 200): Promise<ParseUnknown[]> {
  const res = await apiFetch(`/api/parse/unknowns?limit=${limit}`)
  return parseJson<ParseUnknown[]>(res)
}

export async function setParseUnknownStatus(normalized: string, status: string): Promise<void> {
  const res = await apiFetch("/api/parse/unknowns/status", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ normalized, status }),
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}

export async function listParseLexicon(): Promise<ParseLexiconEntry[]> {
  const res = await apiFetch("/api/parse/lexicon")
  return parseJson<ParseLexiconEntry[]>(res)
}

export async function saveParseLexicon(input: {
  phrase: string
  kind: "synonym" | "clause"
  mapping: string
  unknown?: string
}): Promise<ParseLexiconEntry> {
  const res = await apiFetch("/api/parse/lexicon", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<ParseLexiconEntry>(res)
}

export async function setParseLexiconEnabled(id: number, enabled: boolean): Promise<void> {
  const res = await apiFetch(`/api/parse/lexicon/${id}/enabled`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}

export async function deleteParseLexicon(id: number): Promise<void> {
  const res = await apiFetch(`/api/parse/lexicon/${id}`, { method: "DELETE" })
  if (!res.ok) {
    throw new ApiError(res.status, await readError(res))
  }
}

import { apiFetch, parseJson } from "@/lib/http"

// 个股搜索行。价格类字段为 null 表示当日无行情（如停牌）。
export type StockSearchRow = {
  code: string
  name: string
  board: string
  close: number | null
  pct_chg: number | null
  turnover: number | null
  amount: number | null
  free_float_mktcap: number | null
  free_float_turnover: number | null
  is_limit_up: boolean
  is_failed_limit: boolean
  is_suspended: boolean
  industry: string
}

export type StockSearchResult = {
  date: string
  rows: StockSearchRow[]
}

export type StockSuspension = {
  is_suspended: boolean
  suspend_start?: string
  suspend_end?: string
  suspend_duration?: string
  reason?: string
  market?: string
  resume_date?: string
}

// 个股详情卡片。价格类字段为 null 表示当日无行情（如停牌）。
export type StockDetail = {
  date: string
  code: string
  name: string
  board: string
  list_date: string
  is_st: boolean
  industry: string
  open: number | null
  high: number | null
  low: number | null
  close: number | null
  pre_close: number | null
  pct_chg: number | null
  volume: number | null
  amount: number | null
  turnover: number | null
  free_float_mktcap: number | null
  free_float_turnover: number | null
  limit_status: string
  consecutive_count: number | null
  suspension: StockSuspension | null
}

export type StockBar = {
  date: string
  open: number
  high: number
  low: number
  close: number
  pre_close: number
  pct_chg: number
  volume: number
  amount: number
  turnover: number | null
}

export type StockBars = {
  code: string
  from: string
  to: string
  bars: StockBar[]
}

export async function getStockBars(
  code: string,
  opts: { from?: string; to?: string; limit?: number } = {}
): Promise<StockBars> {
  const params = new URLSearchParams()
  if (opts.from) params.set("from", opts.from)
  if (opts.to) params.set("to", opts.to)
  if (opts.limit) params.set("limit", String(opts.limit))
  const qs = params.toString()
  const res = await apiFetch(`/api/stocks/${encodeURIComponent(code)}/bars${qs ? `?${qs}` : ""}`)
  return parseJson<StockBars>(res)
}

export async function searchStocks(q: string, date?: string): Promise<StockSearchResult> {
  const params = new URLSearchParams()
  params.set("q", q)
  if (date) params.set("date", date)
  const res = await apiFetch(`/api/stocks/search?${params.toString()}`)
  return parseJson<StockSearchResult>(res)
}

export async function getStock(code: string, date?: string): Promise<StockDetail> {
  const params = new URLSearchParams()
  if (date) params.set("date", date)
  const qs = params.toString()
  const res = await apiFetch(`/api/stocks/${encodeURIComponent(code)}${qs ? `?${qs}` : ""}`)
  return parseJson<StockDetail>(res)
}

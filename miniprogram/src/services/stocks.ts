import type { StockBars, StockDetail, StockSearchResult } from "../types/api"
import { request } from "../utils/request"

export function searchStocks(q: string, date?: string): Promise<StockSearchResult> {
  const data: Record<string, unknown> = { q }
  if (date) data.date = date
  return request<StockSearchResult>({
    path: "/api/miniprogram/public/stocks/search",
    method: "GET",
    data,
    auth: false,
  })
}

export function getStock(code: string, date?: string): Promise<StockDetail> {
  const data: Record<string, unknown> = {}
  if (date) data.date = date
  return request<StockDetail>({
    path: `/api/miniprogram/public/stocks/${encodeURIComponent(code)}`,
    method: "GET",
    data,
    auth: false,
  })
}

export function getStockBars(
  code: string,
  opts: { from?: string; to?: string; limit?: number } = {},
): Promise<StockBars> {
  const data: Record<string, unknown> = {}
  if (opts.from) data.from = opts.from
  if (opts.to) data.to = opts.to
  if (opts.limit) data.limit = opts.limit
  return request<StockBars>({
    path: `/api/miniprogram/public/stocks/${encodeURIComponent(code)}/bars`,
    method: "GET",
    data,
    auth: false,
  })
}

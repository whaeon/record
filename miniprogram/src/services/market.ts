import type { MarketOverview } from "../types/api"
import { request } from "../utils/request"

export function getMarketOverview(date?: string): Promise<MarketOverview> {
  const data: Record<string, unknown> = {}
  if (date) data.date = date
  return request<MarketOverview>({
    path: "/api/miniprogram/public/market",
    method: "GET",
    data,
    auth: false,
  })
}

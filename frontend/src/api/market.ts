import { apiFetch, parseJson } from "@/lib/http"

// 涨跌幅分布档位。label 为展示区间（如「0-3」「>10」「平」），count 为家数。
export type MarketBucket = {
  label: string
  count: number
}

// 停牌清单条目。
export type SuspendedStock = {
  code: string
  name: string
  reason: string
  suspend_start: string
  resume_date: string
}

// 大盘全景：涨跌家数、涨跌停家数、停牌家数、涨跌幅分布与停牌清单。
export type MarketOverview = {
  date: string
  up: number
  down: number
  flat: number
  suspended: number
  limit_up: number
  limit_down: number
  limit_down_from_pool: boolean
  up_buckets: MarketBucket[]
  down_buckets: MarketBucket[]
  suspended_stocks: SuspendedStock[]
}

export async function getMarketOverview(date?: string): Promise<MarketOverview> {
  const params = new URLSearchParams()
  if (date) params.set("date", date)
  const qs = params.toString()
  const res = await apiFetch(`/api/market/overview${qs ? `?${qs}` : ""}`)
  return parseJson<MarketOverview>(res)
}

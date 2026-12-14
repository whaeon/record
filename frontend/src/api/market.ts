import { apiFetch, parseJson } from "@/lib/http"

// 涨跌幅分布档位。label 为展示区间（如「0-3」「>10」「平」），count 为家数。
export type MarketBucket = {
  label: string
  count: number
}

// 涨停/跌停清单条目。consecutive_count 只在涨停池提供时存在。
export type LimitStock = {
  code: string
  name: string
  board: string
  pct_chg: number
  consecutive_count: number | null
  industry: string
  reason: string
  limit_type: string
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
  limit_up_stocks: LimitStock[]
  limit_down_stocks: LimitStock[]
  coverage: {
    bars: number
    expected: number
    bars_ratio: number
    limit_pool_rows: number
    limit_pool_ready: boolean
    suspension_rows: number
    bars_fetched_at: string
    pool_fetched_at: string
    complete: boolean
  }
}

export async function getMarketOverview(date?: string): Promise<MarketOverview> {
  const params = new URLSearchParams()
  if (date) params.set("date", date)
  const qs = params.toString()
  const res = await apiFetch(`/api/market/overview${qs ? `?${qs}` : ""}`)
  return parseJson<MarketOverview>(res)
}

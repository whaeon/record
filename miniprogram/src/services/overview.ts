import type { MiniOverview } from "../types/api"
import { request } from "../utils/request"

export function getMiniOverview(date?: string): Promise<MiniOverview> {
  const data: Record<string, unknown> = {}
  if (date) data.date = date
  return request<MiniOverview>({ path: "/api/miniprogram/overview", method: "GET", data })
}

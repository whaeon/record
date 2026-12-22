import type { MiniOverview, MiniPublicOverview } from "../types/api"
import { request } from "../utils/request"

// Guest-accessible market overview (no login required).
export function getMiniPublicOverview(date?: string): Promise<MiniPublicOverview> {
  const data: Record<string, unknown> = {}
  if (date) data.date = date
  return request<MiniPublicOverview>({
    path: "/api/miniprogram/public/overview",
    method: "GET",
    data,
    auth: false,
  })
}

export function getMiniOverview(date?: string, skipAuthRedirect = false): Promise<MiniOverview> {
  const data: Record<string, unknown> = {}
  if (date) data.date = date
  return request<MiniOverview>({
    path: "/api/miniprogram/overview",
    method: "GET",
    data,
    skipAuthRedirect,
  })
}

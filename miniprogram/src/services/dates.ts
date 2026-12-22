import type { AvailableDatesResponse } from "../types/api"
import { request } from "../utils/request"

export function getAvailableDates(limit = 250): Promise<AvailableDatesResponse> {
  return request<AvailableDatesResponse>({
    path: "/api/miniprogram/public/dates",
    method: "GET",
    data: { limit },
    auth: false,
  })
}

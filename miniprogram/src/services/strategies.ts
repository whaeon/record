import type { Strategy } from "../types/api"
import { request } from "../utils/request"

export function listStrategies(): Promise<Strategy[]> {
  return request<Strategy[]>({ path: "/api/strategies" })
}

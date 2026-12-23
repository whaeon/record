import type { IndexListResponse } from "../types/api"
import { request } from "../utils/request"

export function getIndices(): Promise<IndexListResponse> {
  return request<IndexListResponse>({ path: "/api/indices", auth: false, silent: true })
}

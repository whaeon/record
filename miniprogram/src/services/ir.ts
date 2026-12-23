import type { IRSchema } from "../types/api"
import { request } from "../utils/request"

export function getIRSchema(): Promise<IRSchema> {
  return request<IRSchema>({ path: "/api/ir/schema" })
}

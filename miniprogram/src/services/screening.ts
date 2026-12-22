import { request } from "../utils/request"

export type ScreeningJob = {
  id: number
  trigger: string
  status: "pending" | "running" | "success" | "partial" | "failed" | "cancelled"
  from: string
  to: string
  strategy_ids: number[]
  total_days: number
  done_days: number
  skipped_days: number
  failed_days: number
  current_date: string
  skipped_detail: string[]
  error: string
  created_at: string
  started_at: string
  finished_at: string
  updated_at: string
}

export function createScreeningJob(from: string, to: string, strategyIds: number[]): Promise<ScreeningJob> {
  return request<ScreeningJob>({
    path: "/api/screening/jobs",
    method: "POST",
    data: { from, to, strategy_ids: strategyIds },
  })
}

export function getScreeningJob(id: number): Promise<ScreeningJob> {
  return request<ScreeningJob>({ path: `/api/screening/jobs/${id}` })
}

export function cancelScreeningJob(id: number): Promise<ScreeningJob> {
  return request<ScreeningJob>({ path: `/api/screening/jobs/${id}/cancel`, method: "POST" })
}

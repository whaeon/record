import { apiFetch, parseJson } from "@/lib/http"

// Strategy-screening jobs (T-99): fill the pick-snapshot history for a range of
// trading days, one day at a time.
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

export async function createScreeningJob(
  from: string,
  to: string,
  strategyIDs: number[] = []
): Promise<ScreeningJob> {
  const res = await apiFetch("/api/screening/jobs", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ from, to, strategy_ids: strategyIDs }),
  })
  return parseJson<ScreeningJob>(res)
}

export async function listScreeningJobs(limit = 20): Promise<ScreeningJob[]> {
  const res = await apiFetch(`/api/screening/jobs?limit=${limit}`)
  return parseJson<ScreeningJob[]>(res)
}

export async function getScreeningJob(id: number): Promise<ScreeningJob> {
  const res = await apiFetch(`/api/screening/jobs/${id}`)
  return parseJson<ScreeningJob>(res)
}

export async function cancelScreeningJob(id: number): Promise<ScreeningJob> {
  const res = await apiFetch(`/api/screening/jobs/${id}/cancel`, { method: "POST" })
  return parseJson<ScreeningJob>(res)
}

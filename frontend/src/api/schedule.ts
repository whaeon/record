import { apiFetch, parseJson } from "@/lib/http"

export type ScheduleStep = {
  name: string
  status: string
  detail?: string
  rows?: number
  run_id?: number
  error?: string
}

export type ScheduleRun = {
  id: number
  date: string
  trigger: string
  status: string
  started_at: string
  finished_at: string
  steps: ScheduleStep[]
  error: string
  retry_of?: number
  round?: number
}

export type ScheduleConfig = {
  enabled: boolean
  time: string
  deadline?: string
  retry_interval_seconds?: number
  datasets: string[]
  default_datasets?: string[]
  excluded_datasets?: string[]
  unknown_override?: string[]
  explicit_override?: string[]
  contract?: {
    status: "ok" | "unavailable"
    error: string
    fetched_at: string
  }
}

// ScheduleSession is one trading day's post-close collection progress across
// retry rounds. status is pending / running / success / needs_attention.
export type ScheduleSession = {
  date: string
  status: string
  round: number
  datasets: string[]
  complete_datasets: string[]
  incomplete_datasets: string[]
  selection_done: boolean
  next_retry_at: string
  started_at: string
  updated_at: string
  finished_at: string
}

export async function getScheduleConfig(): Promise<ScheduleConfig> {
  const res = await apiFetch("/api/schedule/config")
  return parseJson<ScheduleConfig>(res)
}

export async function listScheduleRuns(limit = 50): Promise<ScheduleRun[]> {
  const res = await apiFetch(`/api/schedule/runs?limit=${limit}`)
  return parseJson<ScheduleRun[]>(res)
}

// getScheduleSession returns the day's collection session, or null when no
// session exists yet (the backend returns a 200 with a null body).
export async function getScheduleSession(date?: string): Promise<ScheduleSession | null> {
  const qs = date ? `?date=${encodeURIComponent(date)}` : ""
  const res = await apiFetch(`/api/schedule/session${qs}`)
  return parseJson<ScheduleSession | null>(res)
}

export async function runSchedule(date: string): Promise<ScheduleRun> {
  const res = await apiFetch("/api/schedule/run", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ date }),
  })
  return parseJson<ScheduleRun>(res)
}

export async function retryScheduleRun(id: number, date?: string): Promise<ScheduleRun> {
  const res = await apiFetch(`/api/schedule/runs/${id}/retry`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(date ? { date } : {}),
  })
  return parseJson<ScheduleRun>(res)
}

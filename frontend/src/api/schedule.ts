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
}

export type ScheduleConfig = {
  enabled: boolean
  time: string
  datasets: string[]
}

export async function getScheduleConfig(): Promise<ScheduleConfig> {
  const res = await apiFetch("/api/schedule/config")
  return parseJson<ScheduleConfig>(res)
}

export async function listScheduleRuns(limit = 50): Promise<ScheduleRun[]> {
  const res = await apiFetch(`/api/schedule/runs?limit=${limit}`)
  return parseJson<ScheduleRun[]>(res)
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

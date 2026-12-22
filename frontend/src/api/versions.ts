import { apiFetch, parseJson } from "@/lib/http"

// Keep this in sync with frontend/package.json version. It is sent to the
// public version check endpoint at startup.
export const APP_VERSION = "1.0.0"

export type AppVersionApp = "web" | "miniprogram"
export type AppVersionPlatform = "web" | "wechat"
export type AppVersionStatus = "draft" | "active" | "archived"

export type AppVersion = {
  id: number
  app: AppVersionApp
  platform: AppVersionPlatform
  version: string
  build: number
  min_supported_version: string
  api_compat_version: number
  status: AppVersionStatus
  force_update: boolean
  release_notes: string
  published_at: string
  created_at: string
  created_by: number
}

export type VersionCheckResult = {
  app: AppVersionApp
  platform: AppVersionPlatform
  current_version: string
  has_active: boolean
  latest_version: string
  build: number
  min_supported_version: string
  api_compat_version: number
  force_update: boolean
  release_notes: string
  published_at: string
  compatible: boolean
  update_available: boolean
  update_required: boolean
}

export type ListVersionsParams = {
  app?: string
  platform?: string
  status?: string
}

export type CreateAppVersionInput = {
  app: AppVersionApp
  platform: AppVersionPlatform
  version: string
  build: number
  min_supported_version: string
  api_compat_version: number
  force_update: boolean
  release_notes: string
}

export type UpdateAppVersionInput = {
  build?: number
  min_supported_version?: string
  api_compat_version?: number
  force_update?: boolean
  release_notes?: string
}

export async function checkVersion(
  app: AppVersionApp,
  platform: AppVersionPlatform,
  currentVersion: string,
): Promise<VersionCheckResult> {
  const params = new URLSearchParams({ app, platform, current_version: currentVersion })
  const res = await apiFetch(`/api/version/check?${params.toString()}`)
  return parseJson<VersionCheckResult>(res)
}

export async function listAppVersions(params: ListVersionsParams = {}): Promise<AppVersion[]> {
  const query = new URLSearchParams()
  if (params.app) query.set("app", params.app)
  if (params.platform) query.set("platform", params.platform)
  if (params.status) query.set("status", params.status)
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/admin/versions${suffix}`)
  return parseJson<AppVersion[]>(res)
}

export async function createAppVersion(input: CreateAppVersionInput): Promise<AppVersion> {
  const res = await apiFetch("/api/admin/versions", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<AppVersion>(res)
}

export async function updateAppVersion(
  id: number,
  input: UpdateAppVersionInput,
): Promise<AppVersion> {
  const res = await apiFetch(`/api/admin/versions/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<AppVersion>(res)
}

export async function publishAppVersion(id: number): Promise<AppVersion> {
  const res = await apiFetch(`/api/admin/versions/${id}/publish`, { method: "POST" })
  return parseJson<AppVersion>(res)
}

export async function archiveAppVersion(id: number): Promise<AppVersion> {
  const res = await apiFetch(`/api/admin/versions/${id}/archive`, { method: "POST" })
  return parseJson<AppVersion>(res)
}

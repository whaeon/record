import { MINIPROGRAM_APP, MINIPROGRAM_PLATFORM, MINIPROGRAM_VERSION } from "../config/version"
import type { VersionCheckResult } from "../types/api"
import { request } from "../utils/request"

export function checkMiniProgramVersion(silent = true): Promise<VersionCheckResult> {
  return request<VersionCheckResult>({
    path: "/api/version/check",
    method: "GET",
    data: {
      app: MINIPROGRAM_APP,
      platform: MINIPROGRAM_PLATFORM,
      current_version: MINIPROGRAM_VERSION,
    },
    auth: false,
    silent,
  })
}

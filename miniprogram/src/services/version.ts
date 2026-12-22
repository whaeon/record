import type { VersionCheckResult } from "../types/api"
import { MINIPROGRAM_VERSION } from "../config/version"
import { request } from "../utils/request"

const MINIPROGRAM_APP = "miniprogram"
const MINIPROGRAM_PLATFORM = "wechat"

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

import Taro from "@tarojs/taro"
import { checkMiniProgramVersion } from "../services/version"
import type { VersionCheckResult } from "../types/api"

let checking = false
let optionalShownVersion = ""

export async function checkVersionGate(showOptionalNotice = true): Promise<void> {
  if (checking) return
  checking = true
  try {
    const res = await checkMiniProgramVersion(true)
    const app = Taro.getApp() as { globalData?: { versionCheck?: VersionCheckResult | null } } | undefined
    if (app && app.globalData) app.globalData.versionCheck = res
    if (!res.has_active) return
    const blocked = !res.compatible || res.update_required
    if (blocked) {
      const parts = [
        `当前版本 v${res.current_version}，最低兼容版本 v${res.min_supported_version || res.latest_version}，最新版本 v${res.latest_version}。`,
        res.compatible ? "" : "当前版本低于最低兼容版本，请更新后继续使用。",
        res.release_notes ? `发布说明：${res.release_notes}` : "",
      ].filter((x) => !!x)
      Taro.showModal({
        title: "当前版本需要更新",
        content: parts.join("\n"),
        showCancel: false,
        confirmText: "重新检查",
        success: () => {
          setTimeout(() => {
            void checkVersionGate(showOptionalNotice)
          }, 300)
        },
      })
      return
    }
    if (showOptionalNotice && res.update_available && optionalShownVersion !== res.latest_version) {
      optionalShownVersion = res.latest_version
      Taro.showModal({
        title: `发现新版本 v${res.latest_version}`,
        content: res.release_notes || "新版本已发布，可联系管理员了解升级方式。",
        showCancel: false,
        confirmText: "知道了",
      })
    }
  } catch {
    // Version check is advisory when the network is unavailable.
  } finally {
    checking = false
  }
}

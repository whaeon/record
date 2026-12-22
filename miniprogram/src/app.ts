import { checkMiniProgramVersion } from "./services/version"
import type { VersionCheckResult } from "./types/api"

export interface IAppOption {
  globalData: {
    versionCheck: VersionCheckResult | null
  }
}

App<IAppOption>({
  globalData: {
    versionCheck: null,
  },

  onLaunch() {
    // Startup update check is advisory in the skeleton; T-134 adds blocking
    // behavior once the write flows and full shell land.
    checkMiniProgramVersion(true)
      .then((res) => {
        this.globalData.versionCheck = res
      })
      .catch(() => {
        // Keep startup usable when the backend is temporarily unreachable; the
        // request layer surfaces network errors when the user acts.
      })
  },
})

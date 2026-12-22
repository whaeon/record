import { getActiveEnv } from "../../config/env"
import { MINIPROGRAM_VERSION } from "../../config/version"
import { getMe, hasSession, logout } from "../../services/auth"
import { checkMiniProgramVersion } from "../../services/version"
import type { Me, VersionCheckResult } from "../../types/api"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"
import { getStoredUser } from "../../utils/session"

interface IndexPageData {
  user: Me
  avatarText: string
  roleLabel: string
  protectedStatus: string
  versionText: string
  versionStatus: string
  versionBadgeClass: string
  latestVersion: string
  minSupportedVersion: string
  releaseNotes: string
  envLabel: string
  baseUrl: string
  modules: Array<{ name: string; desc: string }>
}

interface IndexPageMethods {
  applyUser(user: Me): void
  refreshProtected(silent?: boolean): Promise<void>
  onRefreshProtected(): void
  loadVersion(silent?: boolean): Promise<void>
  onCheckVersion(): void
  onLogout(): void
}

const EMPTY_USER: Me = {
  id: 0,
  username: "",
  name: "",
  role: "user",
  status: "active",
}

function versionMeta(res: VersionCheckResult): { text: string; badge: string } {
  if (!res.has_active) return { text: "暂无生效版本", badge: "neutral" }
  if (!res.compatible) return { text: `不兼容 · 需 v${res.latest_version}`, badge: "error" }
  if (res.update_required) return { text: `需更新 · v${res.latest_version}`, badge: "warning" }
  if (res.update_available) return { text: `发现 v${res.latest_version}`, badge: "info" }
  return { text: "已是最新", badge: "success" }
}

function roleLabel(role: Me["role"]): string {
  return role === "admin" ? "管理员" : "普通用户"
}

Page<IndexPageData, IndexPageMethods>({
  data: {
    user: EMPTY_USER,
    avatarText: "",
    roleLabel: "",
    protectedStatus: "尚未调用",
    versionText: MINIPROGRAM_VERSION,
    versionStatus: "检查中…",
    versionBadgeClass: "neutral",
    latestVersion: "",
    minSupportedVersion: "",
    releaseNotes: "",
    envLabel: "",
    baseUrl: "",
    modules: [
      { name: "首页概览", desc: "大盘广度与最新策略指标" },
      { name: "策略指标", desc: "按日期查看策略指标" },
      { name: "策略追踪", desc: "命中池快照与条件漏斗" },
      { name: "回测", desc: "运行记录、汇总与成交明细" },
      { name: "复盘", desc: "每日复盘列表与 Markdown 详情" },
      { name: "写操作", desc: "复盘保存、回测创建与取消" },
    ],
  },

  onShow() {
    if (!hasSession()) {
      wx.reLaunch({ url: "/pages/login/login" })
      return
    }
    const env = getActiveEnv()
    const stored = getStoredUser()
    if (stored) {
      this.applyUser(stored)
    }
    this.setData({ envLabel: env.label, baseUrl: env.baseUrl })
    void this.refreshProtected(true)
    void this.loadVersion()
  },

  applyUser(user: Me) {
    this.setData({
      user,
      avatarText: user.username.slice(0, 1).toUpperCase() || "观",
      roleLabel: roleLabel(user.role),
    })
  },

  async refreshProtected(silent = false) {
    this.setData({ protectedStatus: "调用中…" })
    try {
      const me = await getMe()
      this.applyUser(me)
      this.setData({ protectedStatus: "调用成功" })
      if (!silent) showErrorToast("受保护接口调用成功")
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        // request layer already cleared session and re-launched login.
        return
      }
      this.setData({ protectedStatus: `调用失败：${getErrorMessage(err, "未知错误")}` })
    }
  },

  onRefreshProtected() {
    void this.refreshProtected(false)
  },

  async loadVersion(silent = true) {
    this.setData({ versionStatus: "检查中…", versionBadgeClass: "neutral" })
    try {
      const res = await checkMiniProgramVersion(silent)
      const meta = versionMeta(res)
      this.setData({
        versionStatus: meta.text,
        versionBadgeClass: meta.badge,
        latestVersion: res.has_active ? res.latest_version : "",
        minSupportedVersion: res.min_supported_version,
        releaseNotes: res.has_active ? res.release_notes : "",
      })
    } catch {
      this.setData({ versionStatus: "版本检查不可用", versionBadgeClass: "neutral" })
    }
  },

  onCheckVersion() {
    void this.loadVersion(false)
  },

  onLogout() {
    logout()
  },
})

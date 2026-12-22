import {
  getActiveEnv,
  listEnvPresets,
  setCustomBaseUrl,
  setEnv,
  type EnvConfig,
  type EnvKey,
} from "../../config/env"
import { MINIPROGRAM_VERSION } from "../../config/version"
import { hasSession, login } from "../../services/auth"
import { checkMiniProgramVersion } from "../../services/version"
import type { VersionCheckResult } from "../../types/api"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

interface InputEvent {
  detail: { value: string }
}

interface TapEvent {
  currentTarget: { dataset: { key?: string } }
}

interface LoginPageData {
  username: string
  password: string
  loading: boolean
  error: string
  baseUrl: string
  activeEnvKey: string
  activeEnvLabel: string
  envs: EnvConfig[]
  versionText: string
  versionStatus: string
  versionBadgeClass: string
}

function versionStatusMeta(res: VersionCheckResult): { text: string; badge: string } {
  if (!res.has_active) return { text: "暂无生效版本", badge: "neutral" }
  if (!res.compatible) return { text: `需更新至 v${res.latest_version}`, badge: "error" }
  if (res.update_required) return { text: `需更新至 v${res.latest_version}`, badge: "warning" }
  if (res.update_available) return { text: `发现 v${res.latest_version}`, badge: "info" }
  return { text: "已是最新版本", badge: "success" }
}

interface LoginPageMethods {
  syncEnv(): void
  onUsernameInput(e: InputEvent): void
  onPasswordInput(e: InputEvent): void
  onBaseUrlInput(e: InputEvent): void
  onChooseEnv(e: TapEvent): void
  onSaveBaseUrl(): void
  loadVersion(): Promise<void>
  onCheckVersion(): void
  onLogin(): Promise<void>
}

Page<LoginPageData, LoginPageMethods>({
  data: {
    username: "",
    password: "",
    loading: false,
    error: "",
    baseUrl: "",
    activeEnvKey: "",
    activeEnvLabel: "",
    envs: [],
    versionText: MINIPROGRAM_VERSION,
    versionStatus: "检查中…",
    versionBadgeClass: "neutral",
  },

  onLoad() {
    if (hasSession()) {
      wx.reLaunch({ url: "/pages/index/index" })
      return
    }
    this.syncEnv()
    void this.loadVersion()
  },

  syncEnv() {
    const active = getActiveEnv()
    this.setData({
      baseUrl: active.baseUrl,
      activeEnvKey: active.key,
      activeEnvLabel: active.label,
      envs: listEnvPresets(),
    })
  },

  onUsernameInput(e: InputEvent) {
    this.setData({ username: e.detail.value })
  },

  onPasswordInput(e: InputEvent) {
    this.setData({ password: e.detail.value })
  },

  onBaseUrlInput(e: InputEvent) {
    this.setData({ baseUrl: e.detail.value })
  },

  onChooseEnv(e: TapEvent) {
    const key = e.currentTarget.dataset.key as EnvKey | undefined
    if (!key || !(key in { local: true, lan: true, prod: true })) {
      showErrorToast("未知环境")
      return
    }
    const env = setEnv(key)
    this.setData({
      baseUrl: env.baseUrl,
      activeEnvKey: env.key,
      activeEnvLabel: env.label,
    })
    void this.loadVersion()
  },

  onSaveBaseUrl() {
    try {
      const env = setCustomBaseUrl(this.data.baseUrl)
      this.setData({
        baseUrl: env.baseUrl,
        activeEnvKey: env.key,
        activeEnvLabel: env.label,
      })
      showErrorToast("服务地址已更新")
      void this.loadVersion()
    } catch (err) {
      showErrorToast(getErrorMessage(err, "服务地址无效"))
    }
  },

  async loadVersion() {
    this.setData({ versionStatus: "检查中…", versionBadgeClass: "neutral" })
    try {
      const res = await checkMiniProgramVersion(true)
      const meta = versionStatusMeta(res)
      this.setData({ versionStatus: meta.text, versionBadgeClass: meta.badge })
    } catch {
      this.setData({ versionStatus: "版本检查不可用", versionBadgeClass: "neutral" })
    }
  },

  onCheckVersion() {
    void this.loadVersion()
  },

  async onLogin() {
    const username = this.data.username.trim()
    const password = this.data.password
    if (!username || !password) {
      this.setData({ error: "请输入用户名和密码" })
      return
    }
    this.setData({ loading: true, error: "" })
    try {
      await login(username, password)
      wx.reLaunch({ url: "/pages/index/index" })
    } catch (err) {
      let message = getErrorMessage(err, "登录失败")
      if (err instanceof ApiError) {
        if (err.status === 401) message = "用户名或密码错误"
        else if (err.status === 403 && err.code === "account_disabled") message = "账号已被禁用，请联系管理员"
      }
      this.setData({ error: message })
    } finally {
      this.setData({ loading: false })
    }
  },
})

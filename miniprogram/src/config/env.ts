export type EnvKey = "local" | "lan" | "prod"

export interface EnvConfig {
  key: string
  label: string
  baseUrl: string
}

const STORAGE_KEY = "gl_env_config"

export const ENV_PRESETS: Record<EnvKey, EnvConfig> = {
  local: {
    key: "local",
    label: "本地",
    baseUrl: "http://127.0.0.1:8080",
  },
  lan: {
    key: "lan",
    label: "局域网",
    baseUrl: "http://192.168.1.2:8080",
  },
  prod: {
    key: "prod",
    label: "生产",
    baseUrl: "https://your-domain.example.com",
  },
}

export function normalizeBaseUrl(raw: string): string {
  return raw.trim().replace(/\/+$/, "")
}

function isEnvConfig(value: unknown): value is EnvConfig {
  if (!value || typeof value !== "object") return false
  const v = value as Partial<EnvConfig>
  return typeof v.key === "string" && typeof v.label === "string" && typeof v.baseUrl === "string" && v.baseUrl.length > 0
}

export function getActiveEnv(): EnvConfig {
  const stored = wx.getStorageSync(STORAGE_KEY) as unknown
  if (isEnvConfig(stored)) {
    return { ...stored, baseUrl: normalizeBaseUrl(stored.baseUrl) }
  }
  return ENV_PRESETS.local
}

export function getBaseUrl(): string {
  return getActiveEnv().baseUrl
}

export function listEnvPresets(): EnvConfig[] {
  return [ENV_PRESETS.local, ENV_PRESETS.lan, ENV_PRESETS.prod]
}

export function setEnv(key: EnvKey): EnvConfig {
  const preset = ENV_PRESETS[key]
  const config: EnvConfig = { ...preset }
  wx.setStorageSync(STORAGE_KEY, config)
  return config
}

export function setCustomBaseUrl(raw: string): EnvConfig {
  const baseUrl = normalizeBaseUrl(raw)
  if (!/^https?:\/\//i.test(baseUrl)) {
    throw new Error("服务地址需以 http:// 或 https:// 开头")
  }
  const config: EnvConfig = { key: "custom", label: "自定义", baseUrl }
  wx.setStorageSync(STORAGE_KEY, config)
  return config
}

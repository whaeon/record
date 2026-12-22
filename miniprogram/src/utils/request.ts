import Taro from "@tarojs/taro"
import { clearSession, getToken } from "./session"

export class ApiError extends Error {
  status: number
  code: string
  body: unknown

  constructor(status: number, code: string, message: string, body: unknown) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.code = code
    this.body = body
  }
}

export class NetworkError extends Error {
  constructor(message: string) {
    super(message)
    this.name = "NetworkError"
  }
}

export interface RequestOptions {
  path: string
  method?: "GET" | "POST" | "PUT" | "DELETE"
  data?: Record<string, unknown>
  auth?: boolean
  silent?: boolean
  timeout?: number
  skipAuthRedirect?: boolean
}

function buildQuery(data?: Record<string, unknown>): string {
  if (!data) return ""
  const parts: string[] = []
  Object.keys(data).forEach((key) => {
    const value = data[key]
    if (value === undefined || value === null) return
    parts.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(value))}`)
  })
  return parts.join("&")
}

function parseErrorBody(body: unknown, status: number): { code: string; message: string } {
  if (body && typeof body === "object") {
    const record = body as { error?: unknown; code?: unknown }
    const code = typeof record.code === "string" ? record.code : ""
    const message = typeof record.error === "string" && record.error ? record.error : `请求失败（${status}）`
    return { code, message }
  }
  if (typeof body === "string" && body.trim()) {
    return { code: "", message: body.trim() }
  }
  return { code: "", message: `请求失败（${status}）` }
}

export function showErrorToast(message: string): void {
  const title = message.length > 28 ? `${message.slice(0, 27)}…` : message
  Taro.showToast({ title, icon: "none", duration: 2200 })
}

export function getErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof Error && err.message) return err.message
  return fallback
}

let redirectingToLogin = false

function currentRouteWithQuery(): string {
  try {
    const router = Taro.getCurrentInstance().router
    if (!router || !router.path) return ""
    const params = router.params || {}
    const parts: string[] = []
    Object.keys(params).forEach((key) => {
      const value = params[key]
      if (value !== undefined && value !== null && value !== "") {
        parts.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(value))}`)
      }
    })
    return parts.length > 0 ? `${router.path}?${parts.join("&")}` : router.path
  } catch {
    return ""
  }
}

function handleUnauthorized(): void {
  clearSession()
  if (redirectingToLogin) return
  const route = currentRouteWithQuery()
  if (route.startsWith("pages/login/index") || route.startsWith("/pages/login/index")) return
  redirectingToLogin = true
  Taro.showToast({ title: "登录已失效，请重新登录", icon: "none", duration: 1800 })
  const suffix = route ? `?redirect=${encodeURIComponent(route)}` : ""
  Taro.reLaunch({
    url: `/pages/login/index${suffix}`,
    complete: () => {
      redirectingToLogin = false
    },
  })
}

export function request<T>(options: RequestOptions): Promise<T> {
  const method = options.method || "GET"
  const auth = options.auth !== false
  let url = `${API_BASE_URL}${options.path}`
  if (method === "GET" && options.data) {
    const qs = buildQuery(options.data)
    if (qs) url += `${url.includes("?") ? "&" : "?"}${qs}`
  }
  const header: Record<string, string> = { "Content-Type": "application/json" }
  if (auth) {
    const token = getToken()
    if (token) header.Authorization = `Bearer ${token}`
  }

  return new Promise<T>((resolve, reject) => {
    Taro.request({
      url,
      method,
      data: method === "GET" ? undefined : (options.data || {}),
      header,
      timeout: options.timeout || 15000,
      success: (res) => {
        const status = res.statusCode
        if (status >= 200 && status < 300) {
          resolve(res.data as T)
          return
        }
        const parsed = parseErrorBody(res.data, status)
        const error = new ApiError(status, parsed.code, parsed.message, res.data)
        if (status === 401 && auth) {
          if (options.skipAuthRedirect) {
            clearSession()
            reject(error)
            return
          }
          handleUnauthorized()
          reject(error)
          return
        }
        if (!options.silent) showErrorToast(parsed.message)
        reject(error)
      },
      fail: (err: { errMsg?: string }) => {
        const error = new NetworkError(err.errMsg ? `网络连接失败：${err.errMsg}` : "网络连接失败")
        if (!options.silent) showErrorToast(error.message)
        reject(error)
      },
    })
  })
}

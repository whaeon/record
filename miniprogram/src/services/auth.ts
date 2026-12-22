import Taro from "@tarojs/taro"
import type { LoginResponse, Me, PlatformAuthConfig, PlatformProviderConfig, WechatLoginResponse } from "../types/api"
import { clearSession, getOrCreateDevId, isLoggedIn, setSession, updateStoredUser } from "../utils/session"
import { getPlatformLoginCode, platformProvider } from "../platform/auth"
import { request } from "../utils/request"

export function getPlatformAuthConfig(): Promise<PlatformAuthConfig> {
  return request<PlatformAuthConfig>({
    path: "/api/miniprogram/auth/config",
    method: "GET",
    auth: false,
    silent: true,
  })
}

export interface PlatformLoginResult {
  user: Me
  registered: boolean
}

// loginWithPlatform performs the platform one-click login/register flow. The
// provider is selected at build time; only WeChat is enabled on the server now
// and Douyin can be added without changing pages.
export async function loginWithPlatform(): Promise<PlatformLoginResult> {
  const config = await getPlatformAuthConfig()
  const provider = platformProvider()
  if (provider !== "wechat") {
    throw new Error("当前平台暂未开放一键登录，请使用用户名密码登录")
  }
  const wxConfig: PlatformProviderConfig = config.wechat || { available: false, configured: false, dev_login: false }
  if (!wxConfig.available) {
    throw new Error("微信登录暂不可用，请使用用户名密码登录")
  }
  if (!wxConfig.configured && !wxConfig.dev_login) {
    throw new Error("微信登录暂未配置，请使用用户名密码登录")
  }
  let code = ""
  try {
    code = await getPlatformLoginCode()
  } catch (err) {
    if (!wxConfig.dev_login) throw err
    code = "dev-login"
  }
  const payload: { code: string; dev_id?: string } = { code }
  if (wxConfig.dev_login) payload.dev_id = getOrCreateDevId()
  const res = await request<WechatLoginResponse>({
    path: "/api/miniprogram/auth/wechat/login",
    method: "POST",
    data: payload as unknown as Record<string, unknown>,
    auth: false,
    silent: true,
  })
  if (!res.token) throw new Error("登录响应缺少凭证")
  const user: Me = {
    id: res.id,
    username: res.username,
    name: res.name,
    role: res.role,
    status: res.status,
  }
  setSession(res.token, user)
  return { user, registered: !!res.registered }
}

export interface PasswordLoginResult {
  user: Me
}

export function loginWithPassword(username: string, password: string): Promise<PasswordLoginResult> {
  return request<LoginResponse>({
    path: "/api/login",
    method: "POST",
    data: { username, password },
    auth: false,
    silent: true,
  }).then((res) => {
    if (!res.token) throw new Error("登录响应缺少凭证")
    const user: Me = {
      id: res.id,
      username: res.username,
      name: res.name,
      role: res.role,
      status: res.status,
    }
    setSession(res.token, user)
    return { user }
  })
}

export async function getMe(): Promise<Me> {
  const me = await request<Me>({ path: "/api/me" })
  updateStoredUser(me)
  return me
}

export function updateMe(name: string): Promise<Me> {
  return request<Me>({
    path: "/api/me",
    method: "PUT",
    data: { name },
  }).then((user) => {
    updateStoredUser(user)
    return user
  })
}

// changePassword updates (or initializes, for platform-created accounts) the
// login password. The backend bumps token_version and invalidates the current
// token, so callers should re-login with the new password to continue.
export function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  return request<{ ok: boolean }>({
    path: "/api/me/password",
    method: "POST",
    data: { current_password: currentPassword, new_password: newPassword },
    silent: true,
  }).then(() => undefined)
}

export function logout(): void {
  clearSession()
  Taro.reLaunch({ url: "/pages/login/index" })
}

export function hasSession(): boolean {
  return isLoggedIn()
}

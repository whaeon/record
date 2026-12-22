import type { LoginResponse, Me } from "../types/api"
import { request } from "../utils/request"
import { clearSession, getStoredUser, isLoggedIn, setSession, updateStoredUser } from "../utils/session"

export async function login(username: string, password: string): Promise<Me> {
  const res = await request<LoginResponse>({
    path: "/api/login",
    method: "POST",
    data: { username, password },
    auth: false,
    silent: true,
  })
  if (!res.token) {
    throw new Error("登录响应缺少 token")
  }
  const { token, ...me } = res
  setSession(token, me)
  return me
}

export async function getMe(): Promise<Me> {
  const me = await request<Me>({ path: "/api/me" })
  updateStoredUser(me)
  return me
}

export function logout(): void {
  clearSession()
  wx.reLaunch({ url: "/pages/login/login" })
}

export function currentUser(): Me | null {
  return getStoredUser()
}

export function hasSession(): boolean {
  return isLoggedIn()
}

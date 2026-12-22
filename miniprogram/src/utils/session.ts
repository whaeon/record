import type { Me } from "../types/api"

const TOKEN_KEY = "gl_token"
const USER_KEY = "gl_user"

export function getToken(): string {
  const raw = wx.getStorageSync(TOKEN_KEY) as unknown
  return typeof raw === "string" ? raw : ""
}

export function getStoredUser(): Me | null {
  const raw = wx.getStorageSync(USER_KEY) as unknown
  if (!raw || typeof raw !== "object") return null
  const user = raw as Partial<Me>
  if (
    typeof user.id !== "number" ||
    typeof user.username !== "string" ||
    typeof user.name !== "string" ||
    (user.role !== "admin" && user.role !== "user") ||
    (user.status !== "active" && user.status !== "disabled")
  ) {
    return null
  }
  return user as Me
}

export function setSession(token: string, user: Me): void {
  wx.setStorageSync(TOKEN_KEY, token)
  wx.setStorageSync(USER_KEY, user)
}

export function updateStoredUser(user: Me): void {
  wx.setStorageSync(USER_KEY, user)
}

export function clearSession(): void {
  wx.removeStorageSync(TOKEN_KEY)
  wx.removeStorageSync(USER_KEY)
}

export function isLoggedIn(): boolean {
  return getToken().length > 0
}

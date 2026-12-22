import type { Me } from "../types/api"
import { getStorage, removeStorage, setStorage } from "../platform/storage"

const TOKEN_KEY = "gl_token"
const USER_KEY = "gl_user"
const DEV_ID_KEY = "gl_dev_id"

export function getToken(): string {
  const raw = getStorage<string>(TOKEN_KEY)
  return typeof raw === "string" ? raw : ""
}

export function getStoredUser(): Me | null {
  const raw = getStorage<Partial<Me>>(USER_KEY)
  if (!raw || typeof raw !== "object") return null
  if (
    typeof raw.id !== "number" ||
    typeof raw.username !== "string" ||
    typeof raw.name !== "string" ||
    (raw.role !== "admin" && raw.role !== "user") ||
    (raw.status !== "active" && raw.status !== "disabled")
  ) {
    return null
  }
  return raw as Me
}

export function setSession(token: string, user: Me): void {
  setStorage(TOKEN_KEY, token)
  setStorage(USER_KEY, user)
}

export function updateStoredUser(user: Me): void {
  setStorage(USER_KEY, user)
}

export function clearSession(): void {
  removeStorage(TOKEN_KEY)
  removeStorage(USER_KEY)
}

export function isLoggedIn(): boolean {
  return getToken().length > 0
}

function makeDevId(): string {
  const suffix = Math.random().toString(36).slice(2, 10)
  return `dev_${Date.now().toString(36)}_${suffix}`
}

// Local development identity used only when the server reports dev_login.
// It is never shown in the UI and is never used against real WeChat config.
export function getOrCreateDevId(): string {
  const raw = getStorage<string>(DEV_ID_KEY)
  if (typeof raw === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(raw)) {
    return raw
  }
  const next = makeDevId()
  setStorage(DEV_ID_KEY, next)
  return next
}

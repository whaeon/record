import Taro from "@tarojs/taro"
import { isLoggedIn } from "./session"

export function currentRoute(): string {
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

export function goLogin(redirect?: string): void {
  const target = redirect || currentRoute()
  const suffix = target ? `?redirect=${encodeURIComponent(target)}` : ""
  Taro.navigateTo({ url: `/pages/login/index${suffix}` })
}

// Guard used by protected pages on show. It replaces the current page with the
// login page and preserves the intended target so login can return to it.
export function requireLoginOrRedirect(redirect: string): boolean {
  if (isLoggedIn()) return true
  Taro.redirectTo({ url: `/pages/login/index?redirect=${encodeURIComponent(redirect)}` })
  return false
}

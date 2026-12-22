import Taro from '@tarojs/taro'

export function getStorage<T = unknown>(key: string): T | null {
  try {
    const value = Taro.getStorageSync(key) as unknown
    return value === '' || value === undefined || value === null ? null : (value as T)
  } catch {
    return null
  }
}

export function setStorage(key: string, value: unknown): void {
  try {
    Taro.setStorageSync(key, value)
  } catch {
    // Storage quota or platform errors should not crash a page.
  }
}

export function removeStorage(key: string): void {
  try {
    Taro.removeStorageSync(key)
  } catch {
    // ignore
  }
}

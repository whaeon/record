import Taro from '@tarojs/taro'

export interface WindowMetrics {
  width: number
  height: number
  safeBottom: number
  capsuleTop: number
}

export function getWindowMetrics(): WindowMetrics {
  let width = 375
  let height = 667
  let safeBottom = 0
  let capsuleTop = 0
  try {
    const info = Taro.getSystemInfoSync()
    width = info.windowWidth || width
    height = info.windowHeight || height
    safeBottom = info.safeArea ? Math.max(0, height - info.safeArea.bottom) : 0
  } catch {
    // fall back to defaults
  }
  try {
    const rect = Taro.getMenuButtonBoundingClientRect?.()
    if (rect && rect.top) capsuleTop = rect.top
  } catch {
    // not supported on every platform
  }
  return { width, height, safeBottom, capsuleTop }
}

export function isDarkTheme(): boolean {
  try {
    const info = Taro.getSystemInfoSync() as { theme?: string }
    return info.theme === 'dark'
  } catch {
    return false
  }
}

export function syncNavigationBar(): void {
  const dark = isDarkTheme()
  try {
    Taro.setNavigationBarColor({
      frontColor: dark ? '#ffffff' : '#000000',
      backgroundColor: dark ? '#0d0d10' : '#f8f9fc',
      animation: { duration: 0, timingFunc: 'linear' },
    })
  } catch {
    // H5 and some runtimes do not implement navigation bar color.
  }
  try {
    // Custom bottom dock already provides navigation; hide WeChat's fallback
    // "back to home" button on non-home stack root pages.
    const ret = Taro.hideHomeButton?.() as Promise<unknown> | undefined
    ret?.catch(() => undefined)
  } catch {
    // Not available on every platform/runtime.
  }
}

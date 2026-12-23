import Taro from "@tarojs/taro"
import type { PaymentConfig, PaymentParams } from "../types/api"
import { ApiError } from "./request"

export interface PaymentPlatform {
  key: string
  label: string
  wechatMiniProgram: boolean
}

// Detect the runtime platform used for the server-side per-platform switch.
// WeChat mini program supports the ordinary merchant payment path; H5/Douyin
// build targets intentionally fall back to redemption/customer service.
export function detectPaymentPlatform(): PaymentPlatform {
  const env = process.env.TARO_ENV
  if (env === "h5") return { key: "h5", label: "H5", wechatMiniProgram: false }
  if (env === "tt") return { key: "tt", label: "抖音小程序", wechatMiniProgram: false }
  let raw = ""
  try {
    const info = Taro.getSystemInfoSync()
    raw = String(info.platform || "").toLowerCase()
  } catch {
    raw = ""
  }
  if (raw === "ios") return { key: "ios", label: "iOS", wechatMiniProgram: true }
  if (raw === "android") return { key: "android", label: "Android", wechatMiniProgram: true }
  if (raw === "windows") return { key: "windows", label: "Windows", wechatMiniProgram: true }
  if (raw === "devtools") return { key: "devtools", label: "开发者工具", wechatMiniProgram: true }
  if (raw === "mac") return { key: "mac", label: "macOS", wechatMiniProgram: true }
  if (raw === "ohos" || raw === "harmonyos" || raw === "harmony") {
    return { key: "harmony", label: "鸿蒙", wechatMiniProgram: true }
  }
  return { key: raw || "unknown", label: raw || "当前设备", wechatMiniProgram: env !== "tt" }
}

export function canUseOnlinePayment(config: PaymentConfig | null, platform: PaymentPlatform): boolean {
  if (!config || !config.enabled || !config.configured) return false
  if (!platform.wechatMiniProgram) return false
  if (platform.key === "ios" && !config.ios_enabled) return false
  return true
}

export function paymentUnavailableText(config: PaymentConfig | null, platform: PaymentPlatform): string {
  if (!config || !config.enabled) return "在线支付暂未开放，可使用兑换码或联系客服开通。"
  if (!config.configured) return "在线支付尚未配置完成，可使用兑换码或联系客服开通。"
  if (!platform.wechatMiniProgram) return `${platform.label} 暂不支持在线支付，可使用兑换码或联系客服。`
  if (platform.key === "ios" && !config.ios_enabled) return "iOS 暂不支持在线购买，请使用兑换码或联系客服开通。"
  return "当前环境暂不支持在线支付，可使用兑换码或联系客服。"
}

export function formatYuan(cents: number): string {
  return `¥${(cents / 100).toFixed(2)}`
}

export function paymentErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "payment_disabled":
        return "在线支付暂未开放，可使用兑换码或联系客服。"
      case "payment_platform_disabled":
        return "当前设备暂不支持在线支付，请使用兑换码或联系客服。"
      case "payment_not_configured":
        return "在线支付暂未配置完成，请稍后或联系客服。"
      case "wechat_identity_required":
        return "当前账号未绑定微信身份，无法在线购买，请使用兑换码或联系客服。"
      case "payment_provider_failed":
        return "支付服务暂时不可用，请稍后重试或联系客服。"
      case "invalid_state":
        return "订单状态已变化，请刷新后重试。"
      case "redemption_invalid":
        return "兑换码无效、已使用或已停用。"
      case "redemption_expired":
        return "兑换码已过期。"
      case "invalid_params":
        return "请求参数不合法，请检查后重试。"
      default:
        break
    }
  }
  if (err instanceof Error && err.message) return err.message
  return fallback
}

export function requestWeChatPayment(params: PaymentParams): Promise<void> {
  return new Promise((resolve, reject) => {
    Taro.requestPayment({
      timeStamp: params.timeStamp,
      nonceStr: params.nonceStr,
      package: params.package,
      signType: params.signType as "MD5" | "HMAC-SHA256" | "RSA",
      paySign: params.paySign,
      success: () => resolve(),
      fail: (err) => reject(err),
    })
  })
}

export function isPaymentCancel(err: unknown): boolean {
  const text = String((err as { errMsg?: string } | null)?.errMsg || "").toLowerCase()
  return text.includes("cancel")
}

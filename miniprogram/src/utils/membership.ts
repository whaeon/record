import Taro from "@tarojs/taro"
import { ApiError } from "./request"

export interface MembershipLimitInfo {
  feature: string
  message: string
}

interface LimitErrorBody {
  feature?: unknown
  limit?: unknown
  used?: unknown
  required_plan?: unknown
}

function numberText(value: unknown): string {
  return typeof value === "number" && Number.isFinite(value) ? String(value) : ""
}

// membershipLimitError recognizes the shared server-side quota/membership
// errors and produces a consistent, user-facing message for gated actions.
export function membershipLimitError(err: unknown): MembershipLimitInfo | null {
  if (!(err instanceof ApiError)) return null
  if (err.code !== "quota_exceeded" && err.code !== "membership_required") return null
  const body = (err.body && typeof err.body === "object" ? err.body : {}) as LimitErrorBody
  const feature = typeof body.feature === "string" ? body.feature : ""
  const limit = numberText(body.limit)
  const used = numberText(body.used)
  switch (feature) {
    case "strategies":
      return {
        feature,
        message: `免费版最多创建 ${limit || "3"} 个交易策略${used ? `，当前已有 ${used} 个` : ""}。升级专业版可创建更多策略。`,
      }
    case "backtests_monthly":
      return {
        feature,
        message: `免费版每自然月可创建 ${limit || "3"} 次回测${used ? `，本月已使用 ${used} 次` : ""}。升级专业版可提升每月次数。`,
      }
    case "backtest_range":
      return {
        feature,
        message: `免费版单次回测最多支持 ${limit || "30"} 个交易日。升级专业版可回测全部历史区间。`,
      }
    case "tracking_history":
      return {
        feature,
        message: `免费版仅可查看最近 ${limit || "20"} 个交易日的策略追踪。升级专业版可查看全部历史并补齐历史。`,
      }
    default:
      return {
        feature: feature || "membership",
        message: "当前操作超出免费版额度，升级专业版可获得更多权益。",
      }
  }
}

export function openMembershipCenter(): void {
  Taro.navigateTo({ url: "/pages/membership/index" })
}

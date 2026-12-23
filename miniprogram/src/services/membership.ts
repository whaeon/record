import type { CheckinResult, MembershipMe, MembershipPlan, PointsLedger } from "../types/api"
import { request } from "../utils/request"

export function listMembershipPlans(): Promise<MembershipPlan[]> {
  return request<MembershipPlan[]>({ path: "/api/membership/plans", auth: false })
}

export function getMembershipMe(): Promise<MembershipMe> {
  return request<MembershipMe>({ path: "/api/membership/me" })
}

export function checkin(): Promise<CheckinResult> {
  return request<CheckinResult>({ path: "/api/membership/checkin", method: "POST" })
}

export function getPointsLedger(limit = 20): Promise<PointsLedger> {
  return request<PointsLedger>({ path: "/api/membership/points/ledger", data: { limit } })
}

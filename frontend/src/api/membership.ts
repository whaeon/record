import { apiFetch, parseJson } from "@/lib/http"

export type MembershipLimits = {
  strategy_limit: number
  monthly_backtest_limit: number
  backtest_max_days: number
  tracking_history_days: number
}

export type MembershipPlan = {
  code: string
  name: string
  is_paid: boolean
  sort_order: number
  limits: MembershipLimits
}

export type MembershipStatus = {
  active: boolean
  plan_code: string
  plan_name: string
  is_paid: boolean
  started_at: string
  expires_at: string
  expired: boolean
  source: string
}

export type PointTransaction = {
  id: number
  delta: number
  balance_after: number
  type: string
  reason: string
  ref_type?: string
  ref_id?: string
  created_at: string
}

export type PointsLedger = {
  balance: number
  transactions: PointTransaction[]
}

export type PointsAdjustment = {
  balance: number
  transaction: PointTransaction
}

export async function listMembershipPlans(): Promise<MembershipPlan[]> {
  const res = await apiFetch("/api/membership/plans")
  return parseJson<MembershipPlan[]>(res)
}

export async function grantUserMembership(
  userId: number,
  input: { plan_code: string; duration_days: number; extend?: boolean; reason: string },
): Promise<MembershipStatus> {
  const res = await apiFetch(`/api/admin/users/${userId}/membership/grant`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<MembershipStatus>(res)
}

export async function revokeUserMembership(userId: number, reason: string): Promise<MembershipStatus> {
  const res = await apiFetch(`/api/admin/users/${userId}/membership/revoke`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ reason }),
  })
  return parseJson<MembershipStatus>(res)
}

export async function adjustUserPoints(
  userId: number,
  input: { delta: number; reason: string },
): Promise<PointsAdjustment> {
  const res = await apiFetch(`/api/admin/users/${userId}/points`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<PointsAdjustment>(res)
}

export async function getUserPointsLedger(userId: number, limit = 20): Promise<PointsLedger> {
  const res = await apiFetch(`/api/admin/users/${userId}/points/ledger?limit=${limit}`)
  return parseJson<PointsLedger>(res)
}

import { apiFetch, parseJson } from "@/lib/http"

export type PaymentConfig = {
  enabled: boolean
  ios_enabled: boolean
  configured: boolean
  redemption_enabled: boolean
  points_per_yuan: number
}

export type PaymentProduct = {
  code: string
  kind: "membership" | "points"
  name: string
  price_cents: number
  duration_days: number
  points: number
  plan_code: string
  active: boolean
  sort_order: number
}

export type PaymentOrder = {
  id: number
  order_no: string
  user_id: number
  username: string
  product_code: string
  product_kind: "membership" | "points"
  product_name: string
  price_cents: number
  duration_days: number
  points: number
  plan_code: string
  platform: string
  status: "pending" | "paid" | "delivered" | "closed" | "failed" | "refunding" | "refunded"
  transaction_id: string
  paid_at: string
  delivered_at: string
  closed_at: string
  error: string
  refund_no: string
  refund_id: string
  refund_amount_cents: number
  refund_reason: string
  refund_status: string
  refunded_at: string
  created_at: string
  updated_at: string
}

export type RedemptionCode = {
  id: number
  code: string
  kind: "membership" | "points"
  plan_code: string
  duration_days: number
  points: number
  status: "unused" | "used" | "disabled"
  batch_no: string
  note: string
  expires_at: string
  created_by: number
  created_at: string
  used_by: number
  used_at: string
  disabled_at: string
}

export async function getAdminPaymentConfig(): Promise<PaymentConfig> {
  const res = await apiFetch("/api/admin/payment/config")
  return parseJson<PaymentConfig>(res)
}

export async function updateAdminPaymentConfig(input: { enabled?: boolean; ios_enabled?: boolean; points_per_yuan?: number }): Promise<PaymentConfig> {
  const res = await apiFetch("/api/admin/payment/config", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<PaymentConfig>(res)
}

export async function listAdminPaymentProducts(): Promise<PaymentProduct[]> {
  const res = await apiFetch("/api/admin/payment/products")
  return parseJson<PaymentProduct[]>(res)
}

export async function updateAdminPaymentProduct(
  code: string,
  input: Partial<Pick<PaymentProduct, "name" | "price_cents" | "duration_days" | "points" | "active" | "sort_order">>,
): Promise<PaymentProduct> {
  const res = await apiFetch(`/api/admin/payment/products/${encodeURIComponent(code)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<PaymentProduct>(res)
}

export async function listAdminPaymentOrders(params: { status?: string; q?: string; limit?: number } = {}): Promise<PaymentOrder[]> {
  const query = new URLSearchParams()
  if (params.status) query.set("status", params.status)
  if (params.q?.trim()) query.set("q", params.q.trim())
  if (params.limit) query.set("limit", String(params.limit))
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/admin/payment/orders${suffix}`)
  return parseJson<PaymentOrder[]>(res)
}

export async function syncAdminPaymentOrder(id: number): Promise<PaymentOrder> {
  const res = await apiFetch(`/api/admin/payment/orders/${id}/sync`, { method: "POST" })
  return parseJson<PaymentOrder>(res)
}

export async function closeAdminPaymentOrder(id: number): Promise<PaymentOrder> {
  const res = await apiFetch(`/api/admin/payment/orders/${id}/close`, { method: "POST" })
  return parseJson<PaymentOrder>(res)
}

export async function refundAdminPaymentOrder(id: number, reason: string): Promise<PaymentOrder> {
  const res = await apiFetch(`/api/admin/payment/orders/${id}/refund`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ reason }),
  })
  return parseJson<PaymentOrder>(res)
}

export async function listAdminRedemptionCodes(
  params: { status?: string; kind?: string; batch_no?: string; q?: string; limit?: number } = {},
): Promise<RedemptionCode[]> {
  const query = new URLSearchParams()
  if (params.status) query.set("status", params.status)
  if (params.kind) query.set("kind", params.kind)
  if (params.batch_no?.trim()) query.set("batch_no", params.batch_no.trim())
  if (params.q?.trim()) query.set("q", params.q.trim())
  if (params.limit) query.set("limit", String(params.limit))
  const suffix = query.toString() ? `?${query.toString()}` : ""
  const res = await apiFetch(`/api/admin/redemption-codes${suffix}`)
  return parseJson<RedemptionCode[]>(res)
}

export async function generateAdminRedemptionCodes(input: {
  kind: "membership" | "points"
  plan_code?: string
  duration_days?: number
  points?: number
  count: number
  batch_no?: string
  note?: string
  expires_at?: string
}): Promise<RedemptionCode[]> {
  const res = await apiFetch("/api/admin/redemption-codes/batch", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  })
  return parseJson<RedemptionCode[]>(res)
}

export async function disableAdminRedemptionCode(id: number): Promise<RedemptionCode> {
  const res = await apiFetch(`/api/admin/redemption-codes/${id}/disable`, { method: "POST" })
  return parseJson<RedemptionCode>(res)
}

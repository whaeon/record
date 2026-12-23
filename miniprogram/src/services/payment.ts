import type { PaymentConfig, PaymentOrder, PaymentOrderResult, PaymentProduct, RedeemResult } from "../types/api"
import { request } from "../utils/request"

export function getPaymentConfig(): Promise<PaymentConfig> {
  return request<PaymentConfig>({ path: "/api/membership/payment/config", auth: false, silent: true })
}

export function listPaymentProducts(): Promise<PaymentProduct[]> {
  return request<PaymentProduct[]>({ path: "/api/membership/products", auth: false, silent: true })
}

export function createPaymentOrder(productCode: string, platform: string): Promise<PaymentOrderResult> {
  return request<PaymentOrderResult>({
    path: "/api/membership/orders",
    method: "POST",
    data: { product_code: productCode, platform },
    silent: true,
  })
}

export function createCustomPaymentOrder(amountYuan: number, platform: string): Promise<PaymentOrderResult> {
  return request<PaymentOrderResult>({
    path: "/api/membership/orders",
    method: "POST",
    data: { custom_amount_yuan: amountYuan, platform },
    silent: true,
  })
}

export function getPaymentOrder(id: number): Promise<PaymentOrder> {
  return request<PaymentOrder>({ path: `/api/membership/orders/${id}`, silent: true })
}

export function listPaymentOrders(limit = 20): Promise<PaymentOrder[]> {
  return request<PaymentOrder[]>({ path: "/api/membership/orders", data: { limit }, silent: true })
}

export function closePaymentOrder(id: number): Promise<PaymentOrder> {
  return request<PaymentOrder>({ path: `/api/membership/orders/${id}/close`, method: "POST", silent: true })
}

export function redeemCode(code: string): Promise<RedeemResult> {
  return request<RedeemResult>({
    path: "/api/membership/redeem",
    method: "POST",
    data: { code },
    silent: true,
  })
}

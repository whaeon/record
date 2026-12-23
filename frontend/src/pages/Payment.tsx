import { useCallback, useEffect, useState, type FormEvent } from "react"
import {
  Banknote,
  CheckCircle2,
  Copy,
  CreditCard,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Ticket,
  XCircle,
} from "lucide-react"
import { toast } from "sonner"
import {
  closeAdminPaymentOrder,
  disableAdminRedemptionCode,
  generateAdminRedemptionCodes,
  getAdminPaymentConfig,
  listAdminPaymentOrders,
  listAdminPaymentProducts,
  listAdminRedemptionCodes,
  refundAdminPaymentOrder,
  syncAdminPaymentOrder,
  updateAdminPaymentConfig,
  updateAdminPaymentProduct,
  type PaymentConfig,
  type PaymentOrder,
  type PaymentProduct,
  type RedemptionCode,
} from "@/api/payment"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select } from "@/components/ui/select"
import { ApiError } from "@/lib/http"
import { errorMessage, toastApiError } from "@/lib/notify"

const ORDER_STATUS_OPTIONS = [
  { value: "", label: "全部状态" },
  { value: "pending", label: "待支付" },
  { value: "delivered", label: "已发货" },
  { value: "paid", label: "已支付" },
  { value: "closed", label: "已关闭" },
  { value: "failed", label: "失败" },
  { value: "refunding", label: "退款中" },
  { value: "refunded", label: "已退款" },
]

const ORDER_STATUS_META: Record<string, { label: string; className: string }> = {
  pending: { label: "待支付", className: "bg-info/10 text-info" },
  paid: { label: "已支付", className: "bg-info/10 text-info" },
  delivered: { label: "已发货", className: "bg-success/10 text-success" },
  closed: { label: "已关闭", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
  failed: { label: "失败", className: "bg-error/10 text-error" },
  refunding: { label: "退款中", className: "bg-warning/10 text-warning" },
  refunded: { label: "已退款", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
}

const CODE_STATUS_META: Record<string, { label: string; className: string }> = {
  unused: { label: "未使用", className: "bg-success/10 text-success" },
  used: { label: "已使用", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
  disabled: { label: "已停用", className: "bg-error/10 text-error" },
}

const KIND_OPTIONS = [
  { value: "membership", label: "会员兑换码" },
  { value: "points", label: "积分兑换码" },
]

const CODE_KIND_FILTERS = [{ value: "", label: "全部类型" }, ...KIND_OPTIONS]
const CODE_STATUS_FILTERS = [
  { value: "", label: "全部状态" },
  { value: "unused", label: "未使用" },
  { value: "used", label: "已使用" },
  { value: "disabled", label: "已停用" },
]

function fmtTime(iso: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.replace("T", " ").slice(0, 16)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function yuan(cents: number): string {
  return `¥${(cents / 100).toFixed(2)}`
}

function statusBadge(status: string) {
  const meta = ORDER_STATUS_META[status] || { label: status, className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" }
  return (
    <span className={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${meta.className}`}>
      {meta.label}
    </span>
  )
}

function codeBadge(status: string) {
  const meta = CODE_STATUS_META[status] || { label: status, className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" }
  return (
    <span className={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${meta.className}`}>
      {meta.label}
    </span>
  )
}

function paymentError(err: unknown, fallback: string): string {
  if (err instanceof ApiError && err.body && typeof err.body === "object") {
    const code = (err.body as { code?: string }).code
    switch (code) {
      case "payment_not_configured":
        return "微信支付商户参数未配置，请先在服务端配置商户号/API v3 密钥/证书"
      case "payment_provider_failed":
        return "微信支付接口调用失败，请检查商户配置或稍后重试"
      case "invalid_state":
        return "当前订单状态不允许此操作"
      default:
        break
    }
  }
  return errorMessage(err, fallback)
}

export default function PaymentPage() {
  const [config, setConfig] = useState<PaymentConfig | null>(null)
  const [products, setProducts] = useState<PaymentProduct[]>([])
  const [orders, setOrders] = useState<PaymentOrder[]>([])
  const [codes, setCodes] = useState<RedemptionCode[]>([])
  const [loading, setLoading] = useState(true)
  const [ordersLoading, setOrdersLoading] = useState(false)
  const [codesLoading, setCodesLoading] = useState(false)
  const [error, setError] = useState("")
  const [configBusy, setConfigBusy] = useState(false)
  const [rateInput, setRateInput] = useState("10")

  const [orderStatus, setOrderStatus] = useState("")
  const [orderQuery, setOrderQuery] = useState("")
  const [codeStatus, setCodeStatus] = useState("")
  const [codeKind, setCodeKind] = useState("")

  const [productTarget, setProductTarget] = useState<PaymentProduct | null>(null)
  const [productName, setProductName] = useState("")
  const [productPrice, setProductPrice] = useState("")
  const [productDuration, setProductDuration] = useState("")
  const [productPoints, setProductPoints] = useState("")
  const [productActive, setProductActive] = useState(true)
  const [productError, setProductError] = useState("")
  const [productBusy, setProductBusy] = useState(false)

  const [refundTarget, setRefundTarget] = useState<PaymentOrder | null>(null)
  const [refundReason, setRefundReason] = useState("")
  const [refundError, setRefundError] = useState("")
  const [refundBusy, setRefundBusy] = useState(false)
  const [orderActionId, setOrderActionId] = useState(0)

  const [codeKindGen, setCodeKindGen] = useState<"membership" | "points">("membership")
  const [codeDuration, setCodeDuration] = useState("30")
  const [codePoints, setCodePoints] = useState("100")
  const [codeCount, setCodeCount] = useState("5")
  const [codeNote, setCodeNote] = useState("")
  const [codeBatch, setCodeBatch] = useState("")
  const [codeExpires, setCodeExpires] = useState("")
  const [codeError, setCodeError] = useState("")
  const [codeBusy, setCodeBusy] = useState(false)
  const [lastGenerated, setLastGenerated] = useState<RedemptionCode[]>([])

  const loadBase = useCallback(async () => {
    const [cfg, prods] = await Promise.all([getAdminPaymentConfig(), listAdminPaymentProducts()])
    setConfig(cfg)
    setRateInput(String(cfg.points_per_yuan || 10))
    setProducts(prods)
  }, [])

  const loadOrders = useCallback(async () => {
    setOrdersLoading(true)
    try {
      setOrders(await listAdminPaymentOrders({ status: orderStatus, q: orderQuery, limit: 100 }))
    } catch (err) {
      toastApiError(err, "加载订单失败")
    } finally {
      setOrdersLoading(false)
    }
  }, [orderStatus, orderQuery])

  const loadCodes = useCallback(async () => {
    setCodesLoading(true)
    try {
      setCodes(await listAdminRedemptionCodes({ status: codeStatus, kind: codeKind, limit: 100 }))
    } catch (err) {
      toastApiError(err, "加载兑换码失败")
    } finally {
      setCodesLoading(false)
    }
  }, [codeStatus, codeKind])

  const loadInitial = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      await loadBase()
    } catch (err) {
      setError(paymentError(err, "加载支付配置失败"))
    } finally {
      setLoading(false)
    }
  }, [loadBase])

  useEffect(() => {
    void loadInitial()
  }, [loadInitial])

  useEffect(() => {
    void loadOrders()
  }, [loadOrders])

  useEffect(() => {
    void loadCodes()
  }, [loadCodes])

  async function refreshAll() {
    await Promise.all([loadBase(), loadOrders(), loadCodes()])
  }

  async function toggleConfig(patch: { enabled?: boolean; ios_enabled?: boolean; points_per_yuan?: number }) {
    setConfigBusy(true)
    try {
      const next = await updateAdminPaymentConfig(patch)
      setConfig(next)
      toast.success("支付配置已更新")
    } catch (err) {
      toast.error(paymentError(err, "更新支付配置失败"))
    } finally {
      setConfigBusy(false)
    }
  }

  async function saveRate() {
    const rate = Number(rateInput)
    if (!Number.isInteger(rate) || rate <= 0 || rate > 1000) {
      toast.error("积分兑换比例需为 1-1000 的整数")
      return
    }
    await toggleConfig({ points_per_yuan: rate })
  }

  function openProduct(p: PaymentProduct) {
    setProductTarget(p)
    setProductName(p.name)
    setProductPrice((p.price_cents / 100).toFixed(2))
    setProductDuration(String(p.duration_days))
    setProductPoints(String(p.points))
    setProductActive(p.active)
    setProductError("")
  }

  async function onSaveProduct(e: FormEvent) {
    e.preventDefault()
    if (!productTarget) return
    const priceValue = Number(productPrice)
    if (!productName.trim()) {
      setProductError("请填写商品名称")
      return
    }
    if (!Number.isFinite(priceValue) || priceValue <= 0) {
      setProductError("价格必须大于 0")
      return
    }
    setProductBusy(true)
    setProductError("")
    try {
      await updateAdminPaymentProduct(productTarget.code, {
        name: productName.trim(),
        price_cents: Math.round(priceValue * 100),
        duration_days: productTarget.kind === "membership" ? Number(productDuration) : undefined,
        points: productTarget.kind === "points" ? Number(productPoints) : undefined,
        active: productActive,
      })
      toast.success("商品已更新")
      setProductTarget(null)
      await loadBase()
    } catch (err) {
      setProductError(paymentError(err, "更新商品失败"))
    } finally {
      setProductBusy(false)
    }
  }

  async function onOrderAction(order: PaymentOrder, action: "sync" | "close") {
    setOrderActionId(order.id)
    try {
      const next = action === "sync" ? await syncAdminPaymentOrder(order.id) : await closeAdminPaymentOrder(order.id)
      toast.success(action === "sync" ? `订单状态：${ORDER_STATUS_META[next.status]?.label || next.status}` : "订单已关闭")
      await loadOrders()
    } catch (err) {
      toast.error(paymentError(err, action === "sync" ? "同步订单失败" : "关闭订单失败"))
    } finally {
      setOrderActionId(0)
    }
  }

  function openRefund(order: PaymentOrder) {
    setRefundTarget(order)
    setRefundReason("")
    setRefundError("")
  }

  async function onRefund(e: FormEvent) {
    e.preventDefault()
    if (!refundTarget) return
    const reason = refundReason.trim()
    if (!reason) {
      setRefundError("请填写退款原因")
      return
    }
    setRefundBusy(true)
    setRefundError("")
    try {
      const next = await refundAdminPaymentOrder(refundTarget.id, reason)
      toast.success(next.status === "refunded" ? "退款已完成" : "退款已提交，等待微信处理")
      setRefundTarget(null)
      await loadOrders()
    } catch (err) {
      setRefundError(paymentError(err, "退款失败"))
    } finally {
      setRefundBusy(false)
    }
  }

  async function onCreateCodes(e: FormEvent) {
    e.preventDefault()
    const count = Number(codeCount)
    const duration = Number(codeDuration)
    const points = Number(codePoints)
    if (!Number.isInteger(count) || count <= 0 || count > 200) {
      setCodeError("数量需为 1-200 的整数")
      return
    }
    if (codeKindGen === "membership" && (!Number.isInteger(duration) || duration <= 0 || duration > 3650)) {
      setCodeError("会员天数需为 1-3650 的整数")
      return
    }
    if (codeKindGen === "points" && (!Number.isInteger(points) || points <= 0)) {
      setCodeError("积分需为正整数")
      return
    }
    setCodeBusy(true)
    setCodeError("")
    try {
      const created = await generateAdminRedemptionCodes({
        kind: codeKindGen,
        plan_code: codeKindGen === "membership" ? "pro" : undefined,
        duration_days: codeKindGen === "membership" ? duration : undefined,
        points: codeKindGen === "points" ? points : undefined,
        count,
        batch_no: codeBatch.trim() || undefined,
        note: codeNote.trim() || undefined,
        expires_at: codeExpires.trim() || undefined,
      })
      setLastGenerated(created)
      toast.success(`已生成 ${created.length} 个兑换码`)
      await loadCodes()
    } catch (err) {
      setCodeError(paymentError(err, "生成兑换码失败"))
    } finally {
      setCodeBusy(false)
    }
  }

  async function onDisableCode(item: RedemptionCode) {
    try {
      await disableAdminRedemptionCode(item.id)
      toast.success("兑换码已停用")
      await loadCodes()
    } catch (err) {
      toast.error(paymentError(err, "停用兑换码失败"))
    }
  }

  async function copyText(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      toast.success("已复制")
    } catch {
      toast.error("复制失败，请手动选择复制")
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-md:gap-3">
      <PageHeader
        icon={CreditCard}
        title="支付管理"
        description="管理微信支付开关、商品价格、会员/积分订单、退款与兑换码。"
        actions={
          <Button type="button" variant="outline" size="sm" onClick={() => void refreshAll()} disabled={loading}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            刷新
          </Button>
        }
        className="shrink-0"
      />

      {error ? (
        <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs text-error" role="alert">
          {error}
        </p>
      ) : null}

      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto pb-4">
        <section className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:p-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2 text-sm font-medium">
              <Banknote className="size-4 text-muted-foreground" />
              支付开关与商户配置
            </div>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 font-medium ${config?.configured ? "bg-success/10 text-success" : "bg-warning/10 text-warning"}`}>
                {config?.configured ? <CheckCircle2 className="size-3.5" /> : <XCircle className="size-3.5" />}
                {config?.configured ? "商户参数已配置" : "商户参数未配置"}
              </span>
            </div>
          </div>
          <p className="mt-1 text-xs leading-5 text-muted-foreground">
            开关用于维护、故障降级、灰度或支付能力未就绪阶段；提审版本的展示能力须与线上真实能力一致。
          </p>
          <div className="mt-4 grid gap-3 lg:grid-cols-3">
            <div className="flex items-center justify-between gap-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-3">
              <div>
                <div className="text-xs font-medium">在线支付总开关</div>
                <div className="mt-0.5 text-[11px] text-muted-foreground">关闭后拒绝新订单，已有权益不受影响</div>
              </div>
              <Button
                type="button"
                size="sm"
                variant={config?.enabled ? "default" : "outline"}
                disabled={configBusy || !config}
                onClick={() => void toggleConfig({ enabled: !config?.enabled })}
              >
                {configBusy ? <Loader2 className="animate-spin" /> : null}
                {config?.enabled ? "已开启" : "已关闭"}
              </Button>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-3">
              <div>
                <div className="text-xs font-medium">iOS 在线支付</div>
                <div className="mt-0.5 text-[11px] text-muted-foreground">默认关闭，iOS 客户端展示兑换码/客服入口</div>
              </div>
              <Button
                type="button"
                size="sm"
                variant={config?.ios_enabled ? "default" : "outline"}
                disabled={configBusy || !config}
                onClick={() => void toggleConfig({ ios_enabled: !config?.ios_enabled })}
              >
                {config?.ios_enabled ? "已开启" : "已关闭"}
              </Button>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-3 lg:col-span-1">
              <div className="min-w-0">
                <div className="text-xs font-medium">自定义充值比例</div>
                <div className="mt-0.5 text-[11px] text-muted-foreground">每 1 元充值多少积分</div>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <Input
                  value={rateInput}
                  onChange={(e) => setRateInput(e.target.value)}
                  inputMode="numeric"
                  className="h-8 w-16 rounded-full bg-background px-2 text-center font-mono text-xs"
                  aria-label="每元积分"
                />
                <Button type="button" size="sm" variant="outline" disabled={configBusy} onClick={() => void saveRate()}>
                  保存
                </Button>
              </div>
            </div>
          </div>
        </section>

        <section className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:p-5">
          <div className="flex items-center justify-between gap-3">
            <div className="text-sm font-medium">商品与价格</div>
            <span className="text-xs text-muted-foreground">共 {products.length} 个商品</span>
          </div>
          {loading ? <div className="mt-3"><ListSkeleton rows={3} /></div> : (
            <div className="mt-3 grid gap-2 lg:grid-cols-2">
              {products.map((p) => (
                <div key={p.code} className="flex items-center justify-between gap-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-2.5">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-xs font-medium">{p.name}</span>
                      <span className="rounded-full bg-[var(--ui-surface-subtle)] px-2 py-0.5 font-mono text-[10px] text-muted-foreground">{p.code}</span>
                      <span className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${p.active ? "bg-success/10 text-success" : "bg-[var(--ui-surface-subtle)] text-muted-foreground"}`}>
                        {p.active ? "上架" : "下架"}
                      </span>
                    </div>
                    <div className="mt-1 text-[11px] text-muted-foreground">
                      {p.kind === "membership" ? `会员 · ${p.duration_days} 天` : `积分 · ${p.points}`} · <span className="font-mono text-foreground">{yuan(p.price_cents)}</span>
                    </div>
                  </div>
                  <Button type="button" variant="outline" size="xs" onClick={() => openProduct(p)}>
                    <Pencil />
                    编辑
                  </Button>
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:p-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="text-sm font-medium">订单与退款</div>
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-44">
                <Search className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={orderQuery}
                  onChange={(e) => setOrderQuery(e.target.value)}
                  placeholder="订单号 / 用户 / 商品"
                  className="h-8 rounded-full bg-[var(--ui-surface-subtle)] pl-8 text-xs"
                  aria-label="搜索订单"
                />
              </div>
              <Select size="sm" width="auto" value={orderStatus} onChange={setOrderStatus} options={ORDER_STATUS_OPTIONS} aria-label="订单状态筛选" />
            </div>
          </div>
          {ordersLoading ? <div className="mt-3"><ListSkeleton rows={4} /></div> : orders.length === 0 ? (
            <div className="mt-3"><EmptyState icon={CreditCard} title="暂无订单" description="当前筛选条件下没有支付订单。" /></div>
          ) : (
            <div className="mt-3 divide-y divide-border rounded-2xl border border-border">
              {orders.map((o) => (
                <div key={o.id} className="grid gap-2 px-3.5 py-3 md:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto] md:items-center">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-xs font-medium">{o.product_name}</span>
                      {statusBadge(o.status)}
                      {o.refund_status ? <span className="text-[10px] text-muted-foreground">退款 {o.refund_status}</span> : null}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[10px] text-muted-foreground">
                      <span>{o.order_no}</span>
                      <span>@{o.username || `#${o.user_id}`}</span>
                      <span>{o.platform || "—"}</span>
                    </div>
                  </div>
                  <div className="text-xs">
                    <div className="font-mono">{yuan(o.price_cents)}</div>
                    <div className="mt-1 text-[10px] text-muted-foreground">{fmtTime(o.created_at)} · {o.transaction_id || "未支付"}</div>
                    {o.error ? <div className="mt-1 max-w-72 truncate text-[10px] text-error" title={o.error}>{o.error}</div> : null}
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 md:justify-end">
                    <Button type="button" variant="outline" size="xs" disabled={orderActionId === o.id} onClick={() => void onOrderAction(o, "sync")}>
                      {orderActionId === o.id ? <Loader2 className="animate-spin" /> : <RefreshCw />}
                      同步
                    </Button>
                    {o.status === "pending" || o.status === "failed" ? (
                      <Button type="button" variant="outline" size="xs" disabled={orderActionId === o.id} onClick={() => void onOrderAction(o, "close")}>
                        关闭
                      </Button>
                    ) : null}
                    {o.status === "delivered" ? (
                      <Button type="button" variant="outline" size="xs" onClick={() => openRefund(o)}>
                        退款
                      </Button>
                    ) : null}
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] md:p-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2 text-sm font-medium">
              <Ticket className="size-4 text-muted-foreground" />
              兑换码
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select size="sm" width="auto" value={codeKind} onChange={setCodeKind} options={CODE_KIND_FILTERS} aria-label="兑换码类型筛选" />
              <Select size="sm" width="auto" value={codeStatus} onChange={setCodeStatus} options={CODE_STATUS_FILTERS} aria-label="兑换码状态筛选" />
            </div>
          </div>

          <form onSubmit={onCreateCodes} className="mt-4 grid gap-3 rounded-2xl border border-border bg-[var(--ui-surface-subtle)] p-3.5">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">类型</Label>
                <Select value={codeKindGen} onChange={(v) => setCodeKindGen(v as "membership" | "points")} options={KIND_OPTIONS} aria-label="兑换码生成类型" />
              </div>
              {codeKindGen === "membership" ? (
                <div className="grid gap-1.5">
                  <Label className="text-xs text-muted-foreground">会员天数</Label>
                  <Input value={codeDuration} onChange={(e) => setCodeDuration(e.target.value)} inputMode="numeric" aria-label="会员天数" />
                </div>
              ) : (
                <div className="grid gap-1.5">
                  <Label className="text-xs text-muted-foreground">积分数量</Label>
                  <Input value={codePoints} onChange={(e) => setCodePoints(e.target.value)} inputMode="numeric" aria-label="积分数量" />
                </div>
              )}
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">生成数量</Label>
                <Input value={codeCount} onChange={(e) => setCodeCount(e.target.value)} inputMode="numeric" aria-label="生成数量" />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">批次号（可选）</Label>
                <Input value={codeBatch} onChange={(e) => setCodeBatch(e.target.value)} placeholder="缺省自动生成" aria-label="批次号" />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">有效期至（可选）</Label>
                <Input type="date" value={codeExpires} onChange={(e) => setCodeExpires(e.target.value)} aria-label="有效期" />
              </div>
            </div>
            <div className="flex flex-wrap items-end gap-3">
              <div className="grid min-w-56 flex-1 gap-1.5">
                <Label className="text-xs text-muted-foreground">备注（可选）</Label>
                <Input value={codeNote} onChange={(e) => setCodeNote(e.target.value)} placeholder="例如：客服售卖、活动赠送" aria-label="兑换码备注" />
              </div>
              <Button type="submit" size="sm" disabled={codeBusy}>
                {codeBusy ? <Loader2 className="animate-spin" /> : <Plus />}
                生成兑换码
              </Button>
            </div>
            {codeError ? <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2 text-xs text-error" role="alert">{codeError}</p> : null}
          </form>

          {lastGenerated.length > 0 ? (
            <div className="mt-3 rounded-2xl border border-success/25 bg-success/5 p-3.5">
              <div className="flex items-center justify-between gap-3 text-xs font-medium text-success">
                <span>本次生成 {lastGenerated.length} 个兑换码</span>
                <Button type="button" variant="outline" size="xs" onClick={() => void copyText(lastGenerated.map((c) => c.code).join("\n"))}>
                  <Copy />
                  复制全部
                </Button>
              </div>
              <div className="mt-2 grid gap-1 font-mono text-xs sm:grid-cols-2">
                {lastGenerated.map((c) => (
                  <div key={c.id} className="flex items-center justify-between gap-2 rounded-lg bg-[var(--ui-surface-subtle)] px-2.5 py-1.5">
                    <span>{c.code}</span>
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => void copyText(c.code)} aria-label={`复制 ${c.code}`}>
                      <Copy className="size-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            </div>
          ) : null}

          {codesLoading ? <div className="mt-3"><ListSkeleton rows={4} /></div> : codes.length === 0 ? (
            <div className="mt-3"><EmptyState icon={Ticket} title="暂无兑换码" description="可批量生成会员兑换码或积分兑换码。" /></div>
          ) : (
            <div className="mt-3 max-h-80 divide-y divide-border overflow-y-auto rounded-2xl border border-border">
              {codes.map((c) => (
                <div key={c.id} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono font-medium">{c.code}</span>
                      {codeBadge(c.status)}
                      <span className="text-[11px] text-muted-foreground">
                        {c.kind === "membership" ? `专业版 ${c.duration_days} 天` : `${c.points} 积分`}
                      </span>
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[10px] text-muted-foreground">
                      <span>批次 {c.batch_no || "—"}</span>
                      {c.note ? <span>备注 {c.note}</span> : null}
                      {c.expires_at ? <span>有效期至 {fmtTime(c.expires_at)}</span> : null}
                      {c.status === "used" ? <span>用于用户 #{c.used_by} · {fmtTime(c.used_at)}</span> : null}
                    </div>
                  </div>
                  {c.status === "unused" ? (
                    <Button type="button" variant="outline" size="xs" onClick={() => void onDisableCode(c)}>
                      停用
                    </Button>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </section>
      </div>

      <Dialog open={productTarget !== null} onOpenChange={(open) => !productBusy && !open && setProductTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>编辑商品</DialogTitle>
            <DialogDescription>{productTarget ? `${productTarget.code} · ${productTarget.kind === "membership" ? "会员套餐" : "积分包"}` : ""}</DialogDescription>
          </DialogHeader>
          <form onSubmit={onSaveProduct} className="grid gap-3">
            <div className="grid gap-1.5">
              <Label className="text-xs text-muted-foreground">名称</Label>
              <Input value={productName} onChange={(e) => setProductName(e.target.value)} required />
            </div>
            <div className="grid gap-1.5">
              <Label className="text-xs text-muted-foreground">价格（元）</Label>
              <Input value={productPrice} onChange={(e) => setProductPrice(e.target.value)} inputMode="decimal" required />
            </div>
            {productTarget?.kind === "membership" ? (
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">会员天数</Label>
                <Input value={productDuration} onChange={(e) => setProductDuration(e.target.value)} inputMode="numeric" required />
              </div>
            ) : (
              <div className="grid gap-1.5">
                <Label className="text-xs text-muted-foreground">积分数量</Label>
                <Input value={productPoints} onChange={(e) => setProductPoints(e.target.value)} inputMode="numeric" required />
              </div>
            )}
            <label className="flex items-center gap-2 text-xs">
              <input type="checkbox" checked={productActive} onChange={(e) => setProductActive(e.target.checked)} />
              上架销售
            </label>
            {productError ? <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2 text-xs text-error" role="alert">{productError}</p> : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setProductTarget(null)} disabled={productBusy}>取消</Button>
              <Button type="submit" disabled={productBusy}>
                {productBusy ? <Loader2 className="animate-spin" /> : null}
                保存商品
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={refundTarget !== null} onOpenChange={(open) => !refundBusy && !open && setRefundTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>订单退款</DialogTitle>
            <DialogDescription>
              {refundTarget ? `订单 ${refundTarget.order_no} · ${yuan(refundTarget.price_cents)}；退款仅退回支付资金，不自动回收已发放权益。` : ""}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={onRefund} className="grid gap-3">
            <div className="grid gap-1.5">
              <Label className="text-xs text-muted-foreground">退款原因（必填）</Label>
              <Input value={refundReason} onChange={(e) => setRefundReason(e.target.value)} placeholder="例如：用户申请退款" required />
            </div>
            {refundError ? <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2 text-xs text-error" role="alert">{refundError}</p> : null}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setRefundTarget(null)} disabled={refundBusy}>取消</Button>
              <Button type="submit" variant="destructive" disabled={refundBusy}>
                {refundBusy ? <Loader2 className="animate-spin" /> : null}
                确认退款
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}

import { Button, Input, Text, View } from "@tarojs/components"
import Taro, { useLoad, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { checkin, getMembershipMe, getPointsLedger, listMembershipPlans } from "../../services/membership"
import {
  closePaymentOrder,
  createCustomPaymentOrder,
  createPaymentOrder,
  getPaymentConfig,
  getPaymentOrder,
  listPaymentProducts,
} from "../../services/payment"
import type {
  MembershipLimits,
  MembershipMe,
  MembershipPlan,
  MembershipQuota,
  PaymentConfig,
  PaymentOrder,
  PaymentParams,
  PaymentProduct,
  PointsLedger,
} from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatDateTime, formatShortDateTime } from "../../utils/format"
import {
  canUseOnlinePayment,
  detectPaymentPlatform,
  formatYuan,
  isPaymentCancel,
  paymentErrorMessage,
  paymentUnavailableText,
  requestWeChatPayment,
} from "../../utils/payment"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

type PurchaseTarget = "membership" | "recharge" | ""
type RechargeMode = "pack" | "custom"

function quotaText(quota: MembershipQuota): string {
  if (quota.limit <= 0) return `${quota.used} / 不限`
  return `${quota.used} / ${quota.limit}${quota.remaining >= 0 ? `（剩 ${quota.remaining}）` : ""}`
}

function limitCount(value: number): string {
  return value > 0 ? `${value}` : "不限"
}

function backtestRangeText(days: number): string {
  return days > 0 ? `最多 ${days} 个交易日` : "全部历史不限"
}

function trackingText(days: number): string {
  return days > 0 ? `最近 ${days} 个交易日` : "全部历史不限"
}

function planLimitsText(limits: MembershipLimits): string[] {
  return [
    `策略数量：${limitCount(limits.strategy_limit)}`,
    `每月回测：${limits.monthly_backtest_limit > 0 ? `${limits.monthly_backtest_limit} 次` : "不限"}`,
    `回测区间：${backtestRangeText(limits.backtest_max_days)}`,
    `策略追踪：${trackingText(limits.tracking_history_days)}`,
  ]
}

function planOptionName(name: string): string {
  return name.replace(/^专业版\s*/, "") || name
}

export default function MembershipPage() {
  const [authorized, setAuthorized] = useState(true)
  const [me, setMe] = useState<MembershipMe | null>(null)
  const [plans, setPlans] = useState<MembershipPlan[]>([])
  const [ledger, setLedger] = useState<PointsLedger | null>(null)
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [ledgerLoading, setLedgerLoading] = useState(false)
  const [ledgerError, setLedgerError] = useState("")
  const [checking, setChecking] = useState(false)
  const [checkinError, setCheckinError] = useState("")
  const [platform] = useState(() => detectPaymentPlatform())
  const [products, setProducts] = useState<PaymentProduct[]>([])
  const [paymentConfig, setPaymentConfig] = useState<PaymentConfig | null>(null)
  const [selectedPlanCode, setSelectedPlanCode] = useState("")
  const [selectedPackCode, setSelectedPackCode] = useState("")
  const [rechargeMode, setRechargeMode] = useState<RechargeMode>("pack")
  const [customAmount, setCustomAmount] = useState("")
  const [payingKey, setPayingKey] = useState("")
  const [payStatus, setPayStatus] = useState("")
  const [purchaseError, setPurchaseError] = useState("")
  const [purchaseTarget, setPurchaseTarget] = useState<PurchaseTarget>("")

  const loadLedger = useCallback(async (showError = false) => {
    setLedgerLoading(true)
    if (showError) setLedgerError("")
    try {
      const res = await getPointsLedger(20)
      setLedger(res)
      setLedgerError("")
    } catch (err) {
      if (showError && !(err instanceof ApiError && err.status === 401)) {
        setLedgerError(getErrorMessage(err, "加载积分流水失败"))
      }
    } finally {
      setLedgerLoading(false)
    }
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const [meRes, plansRes] = await Promise.all([getMembershipMe(), listMembershipPlans()])
      setMe(meRes)
      setPlans(plansRes)
      const ledgerRes = await getPointsLedger(20)
      setLedger(ledgerRes)
      setLedgerError("")
      const [productList, payConfig] = await Promise.all([
        listPaymentProducts().catch(() => [] as PaymentProduct[]),
        getPaymentConfig().catch(() => null),
      ])
      setProducts(productList)
      setPaymentConfig(payConfig)
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载会员信息失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/membership/index")) {
      setAuthorized(false)
      return
    }
    void load()
  })

  usePullDownRefresh(() => {
    void load()
  })

  if (!authorized) return null

  const onlinePayEnabled = canUseOnlinePayment(paymentConfig, platform)
  const membershipProducts = products.filter((p) => p.kind === "membership")
  const pointProducts = products.filter((p) => p.kind === "points")
  const selectedPlan = membershipProducts.find((p) => p.code === selectedPlanCode) || membershipProducts[0] || null
  const selectedPack = pointProducts.find((p) => p.code === selectedPackCode) || pointProducts[0] || null

  const waitForOrder = async (orderId: number): Promise<PaymentOrder | null> => {
    for (let attempt = 0; attempt < 10; attempt += 1) {
      try {
        const order = await getPaymentOrder(orderId)
        if (order.status === "delivered" || order.status === "closed" || order.status === "failed" || order.status === "refunded") {
          return order
        }
      } catch {
        // transient poll failure: retry until the loop ends
      }
      await new Promise((resolve) => setTimeout(resolve, 1500))
    }
    return null
  }

  const completePurchase = async (
    payingId: string,
    target: PurchaseTarget,
    createOrder: () => Promise<{ order: PaymentOrder; payment: PaymentParams }>,
  ): Promise<boolean> => {
    if (payingKey) return false
    setPayingKey(payingId)
    setPurchaseTarget(target)
    setPurchaseError("")
    setPayStatus("正在创建订单…")
    try {
      const result = await createOrder()
      setPayStatus("等待微信支付…")
      try {
        await requestWeChatPayment(result.payment)
      } catch (payErr) {
        try {
          const state = await getPaymentOrder(result.order.id)
          if (state.status === "delivered") {
            showErrorToast("支付成功，权益已到账")
            setPayStatus("")
            await load()
            return true
          }
          if (state.status === "pending" || state.status === "failed" || state.status === "paid") {
            await closePaymentOrder(result.order.id).catch(() => undefined)
          }
        } catch {
          // ignore cleanup close failure; order can be closed by admin/timeout
        }
        setPayStatus("")
        setPurchaseError(isPaymentCancel(payErr) ? "已取消支付" : "支付未完成，请稍后重试或联系客服。")
        return false
      }
      setPayStatus("正在确认支付结果…")
      const order = await waitForOrder(result.order.id)
      if (order?.status === "delivered") {
        showErrorToast("支付成功，权益已到账")
        setPayStatus("")
        await load()
        return true
      }
      if (order && (order.status === "closed" || order.status === "failed")) {
        setPurchaseError("订单未完成，请重新尝试或联系客服。")
        setPayStatus("")
        return false
      }
      setPayStatus("支付结果确认中，请稍后下拉刷新会员状态。")
      return false
    } catch (err) {
      setPurchaseError(paymentErrorMessage(err, "创建支付订单失败，请稍后重试"))
      setPayStatus("")
      return false
    } finally {
      setPayingKey("")
    }
  }

  const onBuyPlan = async () => {
    if (!selectedPlan || payingKey) return
    await completePurchase(selectedPlan.code, "membership", () => createPaymentOrder(selectedPlan.code, platform.key))
  }

  const customYuan = Number(customAmount)
  const customPoints = Number.isInteger(customYuan) && customYuan > 0
    ? customYuan * (paymentConfig?.points_per_yuan || 10)
    : 0

  const onBuyPack = async () => {
    if (!selectedPack || payingKey) return
    await completePurchase(selectedPack.code, "recharge", () => createPaymentOrder(selectedPack.code, platform.key))
  }

  const onBuyCustom = async () => {
    if (!Number.isInteger(customYuan) || customYuan < 1 || customYuan > 100000) {
      setPurchaseTarget("recharge")
      setPurchaseError("请输入最低 1 元的整数充值金额")
      return
    }
    const ok = await completePurchase("custom", "recharge", () => createCustomPaymentOrder(customYuan, platform.key))
    if (ok) setCustomAmount("")
  }

  const onCheckin = async () => {
    if (!me || checking || me.checkin.checked_in_today) return
    setChecking(true)
    setCheckinError("")
    try {
      const res = await checkin()
      setMe((current) => current ? {
        ...current,
        checkin: res.checkin,
        points: { balance: res.balance },
      } : current)
      if (res.already_checked_in) {
        showErrorToast("今日已签到")
      } else {
        showErrorToast(`签到成功，积分 +${res.reward}`)
      }
      await loadLedger(false)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setCheckinError(getErrorMessage(err, "签到失败，请稍后重试"))
      }
    } finally {
      setChecking(false)
    }
  }

  const activePlanCode = me?.membership.plan_code || "free"
  const rechargeButtonLabel = rechargeMode === "pack"
    ? (selectedPack ? `立即充值 · ${formatYuan(selectedPack.price_cents)}` : "选择积分包")
    : (customYuan > 0 ? `立即充值 · ¥${customYuan}` : "立即充值")

  return (
    <PageShell fab={false}>
      {loading && !loaded ? <LoadingPanel title="正在读取会员信息" desc="加载会员权益、积分与签到状态" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="会员信息加载失败" desc={error} onRetry={() => void load()} /> : null}
      {loaded && me ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}

          <View className="gl-vip-hero">
            <View className="gl-vip-top">
              <View className="gl-grow">
                <Text className="gl-vip-eyebrow">当前会员</Text>
                <View className="gl-vip-title-row">
                  <Text className="gl-vip-plan">
                    {me.membership.active ? me.membership.plan_name : me.membership.expired ? "会员已过期" : "免费版"}
                  </Text>
                  <Text className="gl-vip-badge">
                    {me.membership.active ? "生效中" : me.membership.expired ? "已过期" : "基础版"}
                  </Text>
                </View>
                <Text className="gl-vip-sub">
                  {me.membership.active
                    ? me.membership.expires_at
                      ? `有效期至 ${formatDateTime(me.membership.expires_at)}`
                      : "会员权益生效中"
                    : me.membership.expired && me.membership.expires_at
                      ? `已于 ${formatDateTime(me.membership.expires_at)} 到期`
                      : "基础行情与个人数据功能可免费使用"}
                </Text>
              </View>
              <View className="gl-vip-points">
                <Text className="gl-vip-points-label">积分余额</Text>
                <Text className="gl-vip-points-value gl-mono">{me.points.balance}</Text>
              </View>
            </View>
            <View className="gl-vip-divider" />
            <View className="gl-vip-checkin">
              <View className="gl-grow">
                <Text className="gl-vip-checkin-title">
                  {me.checkin.checked_in_today ? "今日已签到" : `每日签到 · +${me.checkin.next_reward} 积分`}
                </Text>
                <Text className="gl-vip-checkin-desc">
                  {me.checkin.checked_in_today
                    ? `连续 ${me.checkin.current_streak} 天 · 下次连续第 ${me.checkin.next_streak} 天 +${me.checkin.next_reward} 积分`
                    : `连续 ${me.checkin.current_streak} 天 · 连续第 7 天额外 +20 积分`}
                </Text>
              </View>
              <Button
                className="gl-btn small"
                loading={checking}
                disabled={checking || me.checkin.checked_in_today}
                onClick={() => void onCheckin()}
              >
                {me.checkin.checked_in_today ? "已签到" : "立即签到"}
              </Button>
            </View>
          </View>
          {checkinError ? <View className="gl-field-error">{checkinError}</View> : null}
          {me.membership.expired && me.membership.expires_at ? (
            <View className="gl-membership-expired-note">会员已到期，当前按免费版额度使用；已有数据仍可查看和管理。</View>
          ) : null}

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">会员权益</Text>
              <Text className="gl-section-note">免费 / 专业版对比</Text>
            </View>
            {plans.map((plan) => (
              <View key={plan.code} className={`gl-plan-card ${plan.code === activePlanCode ? "active" : ""}`}>
                <View className="gl-plan-head">
                  <Text className="gl-plan-name">{plan.name}</Text>
                  {plan.code === activePlanCode ? (
                    <Text className="gl-badge info">当前套餐</Text>
                  ) : plan.is_paid ? (
                    <Text className="gl-badge neutral">会员</Text>
                  ) : (
                    <Text className="gl-badge neutral">免费</Text>
                  )}
                </View>
                <View className="gl-plan-limits">
                  {planLimitsText(plan.limits).map((line) => (
                    <Text className="gl-plan-limit" key={`${plan.code}-${line}`}>{line}</Text>
                  ))}
                </View>
              </View>
            ))}

            {onlinePayEnabled ? (
              <>
                <View className="gl-vip-subhead">
                  <Text className="gl-vip-subhead-title">选择开通方案</Text>
                  <Text className="gl-vip-subhead-note">{platform.label}</Text>
                </View>
                {membershipProducts.length > 0 ? (
                  <View className="gl-plan-options">
                    {membershipProducts.map((product) => {
                      const selected = selectedPlan?.code === product.code
                      return (
                        <View
                          className={`gl-plan-option ${selected ? "selected" : ""}`}
                          key={product.code}
                          onClick={() => { if (!payingKey) { setSelectedPlanCode(product.code); setPurchaseError(""); setPayStatus("") } }}
                        >
                          <Text className="gl-option-name">{planOptionName(product.name)}</Text>
                          <Text className="gl-option-duration">{product.duration_days} 天</Text>
                          <Text className="gl-option-price gl-mono">{formatYuan(product.price_cents)}</Text>
                        </View>
                      )
                    })}
                  </View>
                ) : (
                  <View className="gl-caption">暂无可开通方案。</View>
                )}
                {membershipProducts.length > 0 ? (
                  <Button
                    className="gl-btn gl-vip-cta"
                    loading={payingKey === selectedPlan?.code}
                    disabled={!!payingKey || !selectedPlan}
                    onClick={() => void onBuyPlan()}
                  >
                    {payingKey === selectedPlan?.code
                      ? "正在创建订单…"
                      : selectedPlan
                        ? `立即开通 · ${formatYuan(selectedPlan.price_cents)}`
                        : "选择方案"}
                  </Button>
                ) : null}
                {purchaseTarget === "membership" && payStatus ? <View className="gl-pay-status">{payStatus}</View> : null}
                {purchaseTarget === "membership" && purchaseError ? <View className="gl-field-error">{purchaseError}</View> : null}
                <View className="gl-vip-foot">
                  <Text className="gl-foot-note">开通后立即生效，已有数据保留；购买咨询可联系客服。</Text>
                  <Button className="gl-btn ghost small" onClick={() => Taro.navigateTo({ url: "/pages/contact/index" })}>
                    联系客服
                  </Button>
                </View>
              </>
            ) : (
              <View className="gl-pay-note gl-mt-16">{paymentUnavailableText(paymentConfig, platform)}</View>
            )}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">积分充值</Text>
              <Text className="gl-section-note">1 元 = {paymentConfig?.points_per_yuan || 10} 积分</Text>
            </View>
            {onlinePayEnabled ? (
              <>
                <View className="gl-segment full">
                  <View className={`gl-segment-item ${rechargeMode === "pack" ? "active" : ""}`} onClick={() => { if (!payingKey) { setRechargeMode("pack"); setPurchaseError(""); setPayStatus("") } }}>积分包</View>
                  <View className={`gl-segment-item ${rechargeMode === "custom" ? "active" : ""}`} onClick={() => { if (!payingKey) { setRechargeMode("custom"); setPurchaseError(""); setPayStatus("") } }}>自定义金额</View>
                </View>
                <View className="gl-recharge-body">
                  {rechargeMode === "pack" ? (
                    pointProducts.length > 0 ? (
                      <View className="gl-pack-grid">
                        {pointProducts.map((product) => {
                          const selected = selectedPack?.code === product.code
                          return (
                            <View
                              className={`gl-pack-option ${selected ? "selected" : ""}`}
                              key={product.code}
                              onClick={() => { if (!payingKey) { setSelectedPackCode(product.code); setPurchaseError(""); setPayStatus("") } }}
                            >
                              <Text className="gl-pack-points gl-mono">{product.points}</Text>
                              <Text className="gl-pack-label">积分</Text>
                              <Text className="gl-pack-price gl-mono">{formatYuan(product.price_cents)}</Text>
                            </View>
                          )
                        })}
                      </View>
                    ) : (
                      <View className="gl-caption">暂无可充值积分包。</View>
                    )
                  ) : (
                    <View className="gl-custom-box">
                      <Input
                        className="gl-input gl-mono"
                        type="number"
                        value={customAmount}
                        placeholder="输入充值金额（元）"
                        placeholderClass="gl-placeholder"
                        onInput={(e) => { setCustomAmount(e.detail.value); setPurchaseError("") }}
                      />
                      <View className="gl-foot-note">
                        {customPoints > 0
                          ? `预计到账 ${customPoints} 积分（实际到账以支付结果为准）。`
                          : "最低充值 1 元，按整数元充值。"}
                      </View>
                    </View>
                  )}
                </View>
                <Button
                  className="gl-btn gl-vip-cta"
                  loading={rechargeMode === "pack" ? payingKey === selectedPack?.code : payingKey === "custom"}
                  disabled={!!payingKey || (rechargeMode === "pack" && !selectedPack)}
                  onClick={() => void (rechargeMode === "pack" ? onBuyPack() : onBuyCustom())}
                >
                  {payingKey === "custom" && rechargeMode === "custom" ? "正在创建订单…" : rechargeButtonLabel}
                </Button>
                {purchaseTarget === "recharge" && payStatus ? <View className="gl-pay-status">{payStatus}</View> : null}
                {purchaseTarget === "recharge" && purchaseError ? <View className="gl-field-error">{purchaseError}</View> : null}
                <View className="gl-foot-note gl-mt-16">积分不可提现；到账积分以支付成功后的订单为准。</View>
              </>
            ) : (
              <View className="gl-pay-note gl-mt-16">{paymentUnavailableText(paymentConfig, platform)}</View>
            )}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">我的额度</Text>
              <Text className="gl-section-note">{me.membership.plan_name}</Text>
            </View>
            <View className="gl-quota-list">
              <View className="gl-quota-row">
                <Text className="gl-quota-key">交易策略</Text>
                <Text className="gl-quota-value gl-mono">{quotaText(me.usage.strategies)}</Text>
              </View>
              <View className="gl-quota-row">
                <Text className="gl-quota-key">本月回测（{me.usage.backtest_month}）</Text>
                <Text className="gl-quota-value gl-mono">{quotaText(me.usage.backtests_this_month)}</Text>
              </View>
              <View className="gl-quota-row">
                <Text className="gl-quota-key">单次回测区间</Text>
                <Text className="gl-quota-value">{backtestRangeText(me.limits.backtest_max_days)}</Text>
              </View>
              <View className="gl-quota-row">
                <Text className="gl-quota-key">策略追踪范围</Text>
                <Text className="gl-quota-value">{trackingText(me.limits.tracking_history_days)}</Text>
              </View>
            </View>
            {!me.usage.tracking_unlimited && me.usage.tracking_earliest_date ? (
              <View className="gl-foot-note">当前可查看 {me.usage.tracking_earliest_date} 及之后的策略追踪快照。</View>
            ) : null}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">积分流水</Text>
              <Button className="gl-btn ghost" loading={ledgerLoading} disabled={ledgerLoading} onClick={() => void loadLedger(true)}>
                刷新
              </Button>
            </View>
            {ledgerError ? <View className="gl-field-error">{ledgerError}</View> : null}
            {ledgerLoading && !ledger ? (
              <View className="gl-caption">正在读取积分流水…</View>
            ) : !ledger || ledger.transactions.length === 0 ? (
              <View className="gl-state compact">
                <View className="gl-state-title">暂无积分流水</View>
                <View className="gl-state-desc">每日签到、积分充值或客服调整后会显示在这里。</View>
              </View>
            ) : (
              <View className="gl-ledger-list">
                {ledger.transactions.map((tx) => (
                  <View className="gl-ledger-row" key={tx.id}>
                    <View className="gl-grow">
                      <Text className="gl-ledger-reason">{tx.reason || "积分变动"}</Text>
                      <Text className="gl-ledger-time gl-mono">
                        {formatShortDateTime(tx.created_at)} · 余额 {tx.balance_after}
                      </Text>
                    </View>
                    <Text className={`gl-ledger-delta gl-mono ${tx.delta > 0 ? "plus" : "minus"}`}>
                      {tx.delta > 0 ? "+" : ""}{tx.delta}
                    </Text>
                  </View>
                ))}
              </View>
            )}
          </View>
        </>
      ) : null}
    </PageShell>
  )
}

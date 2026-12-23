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
  redeemCode,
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
  const [payingCode, setPayingCode] = useState("")
  const [payStatus, setPayStatus] = useState("")
  const [purchaseError, setPurchaseError] = useState("")
  const [redeemInput, setRedeemInput] = useState("")
  const [redeeming, setRedeeming] = useState(false)
  const [redeemError, setRedeemError] = useState("")
  const [redeemSuccess, setRedeemSuccess] = useState("")
  const [customAmount, setCustomAmount] = useState("")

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
    payingKey: string,
    createOrder: () => Promise<{ order: PaymentOrder; payment: PaymentParams }>,
  ): Promise<boolean> => {
    if (payingCode) return false
    setPayingCode(payingKey)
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
      setPayingCode("")
    }
  }

  const onBuyProduct = async (product: PaymentProduct) => {
    await completePurchase(product.code, () => createPaymentOrder(product.code, platform.key))
  }

  const customYuan = Number(customAmount)
  const customPoints = Number.isInteger(customYuan) && customYuan > 0
    ? customYuan * (paymentConfig?.points_per_yuan || 10)
    : 0

  const onBuyCustom = async () => {
    if (!Number.isInteger(customYuan) || customYuan < 1 || customYuan > 100000) {
      setPurchaseError("请输入最低 1 元的整数充值金额")
      return
    }
    const ok = await completePurchase("custom", () => createCustomPaymentOrder(customYuan, platform.key))
    if (ok) setCustomAmount("")
  }

  const onRedeem = async () => {
    const code = redeemInput.trim()
    if (!code) {
      setRedeemError("请输入兑换码")
      return
    }
    setRedeeming(true)
    setRedeemError("")
    setRedeemSuccess("")
    try {
      const res = await redeemCode(code)
      if (res.kind === "membership") {
        setRedeemSuccess("会员兑换成功，权益已生效。")
      } else {
        setRedeemSuccess(`积分兑换成功，当前积分 ${res.points_balance ?? 0}。`)
      }
      setRedeemInput("")
      showErrorToast(res.kind === "membership" ? "会员兑换成功" : "积分兑换成功")
      await load()
    } catch (err) {
      setRedeemError(paymentErrorMessage(err, "兑换失败，请稍后重试"))
    } finally {
      setRedeeming(false)
    }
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

  return (
    <PageShell fab={false}>
      {loading && !loaded ? <LoadingPanel title="正在读取会员信息" desc="加载会员权益、积分与签到状态" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="会员信息加载失败" desc={error} onRetry={() => void load()} /> : null}
      {loaded && me ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}

          <View className="gl-card">
            <View className="gl-membership-hero">
              <View className="gl-grow">
                <Text className="gl-caption">当前会员</Text>
                <View className="gl-membership-title-row">
                  <Text className="gl-membership-plan">
                    {me.membership.active ? me.membership.plan_name : me.membership.expired ? "会员已过期" : "免费版"}
                  </Text>
                  <Text className={`gl-badge ${me.membership.active ? "success" : me.membership.expired ? "warning" : "neutral"}`}>
                    {me.membership.active ? "生效中" : me.membership.expired ? "已过期" : "基础版"}
                  </Text>
                </View>
                {me.membership.active && me.membership.expires_at ? (
                  <Text className="gl-membership-sub">有效期至 {formatDateTime(me.membership.expires_at)}</Text>
                ) : (
                  <Text className="gl-membership-sub">
                    {me.membership.expired && me.membership.expires_at
                      ? `已于 ${formatDateTime(me.membership.expires_at)} 到期`
                      : "基础行情与个人数据功能可免费使用"}
                  </Text>
                )}
              </View>
              <View className="gl-membership-points-box">
                <Text className="gl-stat-label">积分余额</Text>
                <Text className="gl-membership-points gl-mono">{me.points.balance}</Text>
              </View>
            </View>
            {me.membership.expired && me.membership.expires_at ? (
              <View className="gl-membership-expired-note">会员已到期，当前按免费版额度使用；已有数据仍可查看和管理。</View>
            ) : null}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">开通会员 / 充值积分</Text>
              <Text className="gl-section-note">{platform.label}</Text>
            </View>
            {onlinePayEnabled ? (
              <>
                {products.length > 0 ? (
                  <View className="gl-product-grid">
                    {products.map((product) => (
                      <View className="gl-product-card" key={product.code}>
                        <View className="gl-product-head">
                          <Text className="gl-product-name">{product.name}</Text>
                          <Text className={`gl-badge ${product.kind === "membership" ? "info" : "neutral"}`}>
                            {product.kind === "membership" ? "会员" : "积分"}
                          </Text>
                        </View>
                        <Text className="gl-product-desc">
                          {product.kind === "membership"
                            ? `开通 ${product.duration_days} 天专业版权益`
                            : `充值 ${product.points} 积分`}
                        </Text>
                        <View className="gl-product-foot">
                          <Text className="gl-product-price gl-mono">{formatYuan(product.price_cents)}</Text>
                          <Button
                            className="gl-btn small"
                            loading={payingCode === product.code}
                            disabled={!!payingCode}
                            onClick={() => void onBuyProduct(product)}
                          >
                            购买
                          </Button>
                        </View>
                      </View>
                    ))}
                  </View>
                ) : (
                  <View className="gl-caption">暂无可购买商品。</View>
                )}
                <View className="gl-custom-recharge">
                  <View className="gl-section-head">
                    <Text className="gl-section-title">自定义充值</Text>
                    <Text className="gl-section-note">1 元 = {paymentConfig?.points_per_yuan || 10} 积分</Text>
                  </View>
                  <View className="gl-redeem-row">
                    <Input
                      className="gl-input gl-grow gl-mono"
                      type="number"
                      value={customAmount}
                      placeholder="输入充值金额（最低 1 元）"
                      placeholderClass="gl-placeholder"
                      onInput={(e) => setCustomAmount(e.detail.value)}
                    />
                    <Button
                      className="gl-btn small"
                      loading={payingCode === "custom"}
                      disabled={!!payingCode}
                      onClick={() => void onBuyCustom()}
                    >
                      充值
                    </Button>
                  </View>
                  <View className="gl-foot-note">
                    {customPoints > 0
                      ? `预计到账 ${customPoints} 积分（实际到账以支付结果为准）。`
                      : "最低充值 1 元，按整数元充值；到账积分以支付成功后的订单为准。"}
                  </View>
                </View>
                {payStatus ? <View className="gl-pay-status">{payStatus}</View> : null}
                {purchaseError ? <View className="gl-field-error">{purchaseError}</View> : null}
              </>
            ) : (
              <View className="gl-pay-note">{paymentUnavailableText(paymentConfig, platform)}</View>
            )}

            <View className="gl-divider" />
            <View className="gl-section-head">
              <Text className="gl-section-title">兑换码</Text>
              <Text className="gl-section-note">会员 / 积分</Text>
            </View>
            <View className="gl-redeem-row">
              <Input
                className="gl-input gl-mono gl-grow"
                value={redeemInput}
                placeholder="输入兑换码"
                placeholderClass="gl-placeholder"
                maxlength={40}
                onInput={(e) => setRedeemInput(e.detail.value)}
              />
              <Button className="gl-btn small" loading={redeeming} disabled={redeeming} onClick={() => void onRedeem()}>
                兑换
              </Button>
            </View>
            {redeemError ? <View className="gl-field-error">{redeemError}</View> : null}
            {redeemSuccess ? <View className="gl-pay-success">{redeemSuccess}</View> : null}
            <View className="gl-action-wrap">
              <Button className="gl-btn secondary small" onClick={() => Taro.navigateTo({ url: "/pages/contact/index" })}>
                联系客服
              </Button>
            </View>
            <View className="gl-foot-note">购买咨询或兑换码问题可通过「联系我们」提交，我们会尽快处理。</View>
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
              <Text className="gl-section-title">每日签到</Text>
              <Text className="gl-section-note">连续 {me.checkin.current_streak} 天</Text>
            </View>
            <View className="gl-checkin-row">
              <View className="gl-grow">
                <Text className="gl-checkin-title">
                  {me.checkin.checked_in_today ? "今日已签到" : `签到得 ${me.checkin.next_reward} 积分`}
                </Text>
                <Text className="gl-caption">
                  {me.checkin.checked_in_today
                    ? `下次签到连续第 ${me.checkin.next_streak} 天，+${me.checkin.next_reward} 积分`
                    : "每日签到 +5 积分，连续第 7 天额外 +20 积分"}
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
            {checkinError ? <View className="gl-field-error">{checkinError}</View> : null}
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">套餐权益</Text>
              <Text className="gl-section-note">免费 / 会员对比</Text>
            </View>
            {plans.map((plan) => (
              <View key={plan.code} className={`gl-plan-card ${plan.code === activePlanCode ? "active" : ""}`}>
                <View className="gl-plan-head">
                  <Text className="gl-plan-name">{plan.name}</Text>
                  {plan.code === activePlanCode ? (
                    <Text className="gl-badge success">当前套餐</Text>
                  ) : plan.is_paid ? (
                    <Text className="gl-badge info">会员</Text>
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
                <View className="gl-state-desc">每日签到可获得积分，积分来自活动或客服调整时也会显示在这里。</View>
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

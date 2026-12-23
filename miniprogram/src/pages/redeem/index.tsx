import { Button, Input, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useState } from "react"
import { PageShell } from "../../components/PageShell"
import { getMembershipMe } from "../../services/membership"
import { redeemCode } from "../../services/payment"
import type { MembershipMe, RedeemResult } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { paymentErrorMessage } from "../../utils/payment"

export default function RedeemPage() {
  const [code, setCode] = useState("")
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState("")
  const [result, setResult] = useState<RedeemResult | null>(null)
  const [successText, setSuccessText] = useState("")
  const [me, setMe] = useState<MembershipMe | null>(null)

  useLoad(() => {
    if (!requireLoginOrRedirect("/pages/redeem/index")) return
  })

  const onRedeem = async () => {
    const value = code.trim()
    if (!value) {
      setError("请输入兑换码")
      return
    }
    setSubmitting(true)
    setError("")
    setResult(null)
    setSuccessText("")
    try {
      const res = await redeemCode(value)
      setResult(res)
      setSuccessText(res.kind === "membership" ? "会员兑换成功，权益已生效。" : `积分兑换成功，当前积分 ${res.points_balance ?? 0}。`)
      setCode("")
      getMembershipMe().then(setMe).catch(() => undefined)
    } catch (err) {
      setError(paymentErrorMessage(err, "兑换失败，请稍后重试"))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <PageShell fab={false}>
      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">兑换中心</Text>
          <Text className="gl-section-note">会员 / 积分</Text>
        </View>
        <Text className="gl-redeem-intro">输入兑换码，兑换成功后会员权益或积分立即到账当前账号。</Text>
        <View className="gl-field">
          <Text className="gl-label">兑换码</Text>
          <Input
            className="gl-input gl-mono"
            value={code}
            placeholder="输入兑换码"
            placeholderClass="gl-placeholder"
            maxlength={40}
            onInput={(e) => { setCode(e.detail.value); setError("") }}
            onConfirm={() => void onRedeem()}
          />
        </View>
        <View className="gl-mt-24">
          <Button className="gl-btn" loading={submitting} disabled={submitting} onClick={() => void onRedeem()}>立即兑换</Button>
        </View>
        {error ? <View className="gl-field-error">{error}</View> : null}
        {successText ? <View className="gl-pay-success">{successText}</View> : null}
        {result && me ? (
          <View className="gl-redeem-result">
            <View className="gl-redeem-result-item">
              <Text className="gl-stat-label">当前会员</Text>
              <Text className="gl-redeem-result-value">{me.membership.active ? me.membership.plan_name : me.membership.expired ? "会员已过期" : "免费版"}</Text>
            </View>
            <View className="gl-redeem-result-item">
              <Text className="gl-stat-label">积分余额</Text>
              <Text className="gl-redeem-result-value gl-mono">{me.points.balance}</Text>
            </View>
          </View>
        ) : null}
      </View>

      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">兑换说明</Text>
        </View>
        <View className="gl-rows">
          <View className="gl-kv"><Text className="gl-kv-key">使用范围</Text><Text className="gl-kv-value">会员权益或积分充值</Text></View>
          <View className="gl-kv"><Text className="gl-kv-key">到账方式</Text><Text className="gl-kv-value">兑换成功后立即到账</Text></View>
          <View className="gl-kv"><Text className="gl-kv-key">账号限制</Text><Text className="gl-kv-value">仅限当前登录账号使用</Text></View>
        </View>
        <View className="gl-foot-note">兑换码问题可通过「联系我们」提交，我们会尽快处理。</View>
        <View className="gl-action-wrap">
          <Button className="gl-btn secondary small" onClick={() => Taro.navigateTo({ url: "/pages/contact/index" })}>联系客服</Button>
        </View>
      </View>
    </PageShell>
  )
}

import { Button, Input, Text, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import "./index.scss"
import { useState } from "react"
import { hasSession, loginWithPassword, loginWithPlatform } from "../../services/auth"
import { syncNavigationBar } from "../../platform/device"
import { ApiError, getErrorMessage } from "../../utils/request"

type LoginMode = "platform" | "password"

export default function LoginPage() {
  const [redirect, setRedirect] = useState("")
  const [mode, setMode] = useState<LoginMode>("platform")
  const [agreed, setAgreed] = useState(false)
  const [username, setUsername] = useState("")
  const [password, setPassword] = useState("")
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")

  useLoad((options: Record<string, string | undefined>) => {
    syncNavigationBar()
    const target = options.redirect ? decodeURIComponent(options.redirect) : ""
    setRedirect(target)
    if (hasSession()) {
      Taro.reLaunch({ url: target || "/pages/index/index" })
    }
  })

  const ensureAgreement = (): boolean => {
    if (agreed) return true
    setError("请先阅读并勾选同意《用户协议》和《隐私政策》")
    return false
  }

  const onPlatformLogin = async () => {
    if (!ensureAgreement()) return
    setLoading(true)
    setError("")
    try {
      const result = await loginWithPlatform()
      Taro.showToast({
        title: result.registered ? "已注册普通用户并登录" : "登录成功",
        icon: "none",
        duration: 1200,
      })
      Taro.reLaunch({ url: redirect || "/pages/index/index" })
    } catch (err) {
      let message = getErrorMessage(err, "微信登录失败，请使用用户名密码登录")
      if (err instanceof ApiError) {
        if (err.code === "account_disabled") message = "账号已被禁用，请联系管理员"
        else if (err.code === "wechat_unavailable" || err.status === 503) message = "微信登录暂不可用，请使用用户名密码登录"
        else if (err.code === "wechat_auth_failed" || err.status === 401) message = "微信授权失败，请重试"
        else if (err.code === "invalid_params") message = "登录参数无效，请重试"
      }
      setError(message)
    } finally {
      setLoading(false)
    }
  }

  const onPasswordLogin = async () => {
    if (!ensureAgreement()) return
    const name = username.trim()
    if (!name || !password) {
      setError("请输入用户名和密码")
      return
    }
    setLoading(true)
    setError("")
    try {
      await loginWithPassword(name, password)
      Taro.showToast({ title: "登录成功", icon: "none", duration: 1000 })
      Taro.reLaunch({ url: redirect || "/pages/index/index" })
    } catch (err) {
      let message = getErrorMessage(err, "登录失败，请稍后重试")
      if (err instanceof ApiError) {
        if (err.code === "account_disabled") message = "账号已被禁用，请联系管理员"
        else if (err.status === 401) message = "用户名或密码错误"
        else if (err.status === 503) message = "服务暂时不可用，请稍后重试"
      }
      setError(message)
    } finally {
      setLoading(false)
    }
  }

  const openDoc = (key: string) => {
    Taro.navigateTo({ url: `/pages/legal/index?key=${key}` })
  }

  return (
    <View className="gl-auth-page">
      <View className="gl-auth-ring r1" />
      <View className="gl-auth-ring r2" />
      <View className="gl-auth-inner">
        <View className="gl-auth-brand">
          <View className="gl-auth-mark">观</View>
          <View className="gl-auth-wordmark">观澜</View>
        </View>

        <View className="gl-auth-hero">
          <View className="gl-auth-eyebrow">RESEARCH LEDGER · 历史与复盘</View>
          <View className="gl-auth-title">历史为镜，复盘为舟</View>
          <View className="gl-auth-desc">策略研究、历史回测与每日复盘工具。仅提供历史数据与工具性计算，不构成投资建议。</View>
        </View>

        <View className="gl-auth-card">
          <View className="gl-auth-tabs">
            <View className="gl-segment">
              <View className={`gl-segment-item ${mode === "platform" ? "active" : ""}`} onClick={() => { setMode("platform"); setError("") }}>
                微信登录
              </View>
              <View className={`gl-segment-item ${mode === "password" ? "active" : ""}`} onClick={() => { setMode("password"); setError("") }}>
                账号密码
              </View>
            </View>
          </View>

          {mode === "platform" ? (
            <View>
              <View className="gl-auth-note">
                微信授权一键登录，首次登录自动创建普通用户账号与独立数据空间。
              </View>
              <View className="gl-auth-submit">
                <Button className="gl-btn" loading={loading} disabled={loading} onClick={onPlatformLogin}>
                  {loading ? "登录中…" : "微信一键登录 / 注册"}
                </Button>
              </View>
            </View>
          ) : (
            <View>
              <View className="gl-auth-note">使用已有账号的用户名和密码登录；新用户请使用微信一键注册。</View>
              <View className="gl-auth-field">
                <Text className="gl-label">用户名</Text>
                <Input
                  className="gl-input"
                  value={username}
                  placeholder="请输入用户名"
                  placeholderClass="gl-placeholder"
                  maxlength={64}
                  onInput={(e) => setUsername(e.detail.value)}
                />
              </View>
              <View className="gl-auth-field">
                <Text className="gl-label">密码</Text>
                <Input
                  className="gl-input"
                  password
                  value={password}
                  placeholder="请输入密码"
                  placeholderClass="gl-placeholder"
                  maxlength={128}
                  onInput={(e) => setPassword(e.detail.value)}
                  onConfirm={onPasswordLogin}
                />
              </View>
              <View className="gl-auth-submit">
                <Button className="gl-btn" loading={loading} disabled={loading} onClick={onPasswordLogin}>
                  {loading ? "登录中…" : "登录"}
                </Button>
              </View>
            </View>
          )}

          {error ? <View className="gl-auth-error">{error}</View> : null}
        </View>

        <View className="gl-auth-agree">
          <View className={`gl-auth-check ${agreed ? "checked" : ""}`} onClick={() => setAgreed(!agreed)}>
            {agreed ? "✓" : ""}
          </View>
          <View className="gl-auth-agree-text">
            <Text>登录即表示同意 </Text>
            <Text className="gl-auth-link" onClick={() => openDoc("user_agreement")}>《用户协议》</Text>
            <Text>、</Text>
            <Text className="gl-auth-link" onClick={() => openDoc("privacy")}>《隐私政策》</Text>
            <Text> 与 </Text>
            <Text className="gl-auth-link" onClick={() => openDoc("securities_disclosure")}>《证券信息说明》</Text>
          </View>
        </View>

        <View className="gl-auth-foot">观澜仅提供历史数据展示与规则计算工具，不提供预测、荐股或买卖点分析。</View>
      </View>
    </View>
  )
}

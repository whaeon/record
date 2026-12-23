import { Button, Text, View } from "@tarojs/components"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { MINIPROGRAM_VERSION } from "../../config/version"
import { getMe, hasSession, logout } from "../../services/auth"
import { listBacktests } from "../../services/backtests"
import { listNotes } from "../../services/notes"
import { listStrategies } from "../../services/strategies"
import { getMembershipMe } from "../../services/membership"
import { checkMiniProgramVersion } from "../../services/version"
import type { Me, MembershipMe, VersionCheckResult } from "../../types/api"
import { goLogin } from "../../utils/authGuard"
import { formatDateTime } from "../../utils/format"
import { getStoredUser } from "../../utils/session"
import { ApiError, getErrorMessage, showErrorToast } from "../../utils/request"

const EMPTY_USER: Me = { id: 0, username: "", name: "", role: "user", status: "active" }

function roleLabel(role: Me["role"]): string {
  return role === "admin" ? "管理员" : "普通用户"
}

function versionMeta(res: VersionCheckResult): { text: string; badge: string } {
  if (!res.has_active) return { text: "暂无生效版本", badge: "neutral" }
  if (!res.compatible) return { text: `不兼容 · 需 v${res.latest_version}`, badge: "error" }
  if (res.update_required) return { text: `需更新 · v${res.latest_version}`, badge: "warning" }
  if (res.update_available) return { text: `发现 v${res.latest_version}`, badge: "info" }
  return { text: "已是最新", badge: "success" }
}

const MENU_LINKS = [
  { key: "user_agreement", label: "用户协议", desc: "服务内容、账号规则与责任约定" },
  { key: "privacy", label: "隐私政策", desc: "信息收集、使用与保护说明" },
  { key: "securities_disclosure", label: "证券信息说明", desc: "历史数据边界与风险提示" },
  { key: "calculation_methods", label: "数据与计算口径说明", desc: "行情、指标、追踪与回测计算口径" },
  { key: "about", label: "关于观澜", desc: "产品定位、服务边界与运营信息" },
]

export default function ProfilePage() {
  const [loggedIn, setLoggedIn] = useState(false)
  const [user, setUser] = useState<Me>(EMPTY_USER)
  const [strategyCount, setStrategyCount] = useState(0)
  const [backtestCount, setBacktestCount] = useState(0)
  const [noteCount, setNoteCount] = useState(0)
  const [membership, setMembership] = useState<MembershipMe | null>(null)
  const [version, setVersion] = useState<VersionCheckResult | null>(null)
  const [versionText, setVersionText] = useState("检查中…")
  const [versionBadge, setVersionBadge] = useState("neutral")
  const [checkingVersion, setCheckingVersion] = useState(false)
  const [versionError, setVersionError] = useState("")

  const applyUser = useCallback((next: Me) => {
    setUser(next)
  }, [])

  const loadVersion = useCallback(async (showToast = false) => {
    setCheckingVersion(true)
    setVersionText("检查中…")
    setVersionBadge("neutral")
    setVersionError("")
    try {
      const res = await checkMiniProgramVersion(true)
      const meta = versionMeta(res)
      setVersion(res)
      setVersionText(meta.text)
      setVersionBadge(meta.badge)
      if (showToast) showErrorToast(res.has_active ? "版本信息已更新" : "未登记生效版本")
    } catch (err) {
      setVersionText("版本检查不可用")
      setVersionBadge("neutral")
      setVersionError(getErrorMessage(err, "版本检查失败"))
      if (showToast) showErrorToast(getErrorMessage(err, "版本检查失败"))
    } finally {
      setCheckingVersion(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  const loadStats = useCallback(async () => {
    if (!hasSession()) return
    try {
      const [strategies, backtests, notes] = await Promise.all([
        listStrategies().catch(() => []),
        listBacktests(200).catch(() => []),
        listNotes().catch(() => []),
      ])
      setStrategyCount(strategies.length)
      setBacktestCount(backtests.length)
      setNoteCount(notes.length)
    } catch {
      // stats are advisory; ignore transient errors
    }
  }, [])

  const loadMembership = useCallback(async () => {
    if (!hasSession()) return
    try {
      const fresh = await getMembershipMe()
      setMembership(fresh)
    } catch {
      setMembership(null)
    }
  }, [])

  const refreshUser = useCallback(async () => {
    try {
      const fresh = await getMe()
      applyUser(fresh)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setLoggedIn(false)
        setUser(EMPTY_USER)
      }
    }
  }, [applyUser])

  useDidShow(() => {
    const logged = hasSession()
    setLoggedIn(logged)
    if (logged) {
      const stored = getStoredUser()
      if (stored) applyUser(stored)
      void refreshUser()
      void loadStats()
      void loadMembership()
    } else {
      setUser(EMPTY_USER)
      setStrategyCount(0)
      setBacktestCount(0)
      setNoteCount(0)
      setMembership(null)
    }
    void loadVersion(false)
  })

  usePullDownRefresh(() => {
    if (loggedIn) {
      void refreshUser()
      void loadStats()
      void loadMembership()
    }
    void loadVersion(false)
  })

  const onLogout = () => {
    Taro.showModal({
      title: "退出登录",
      content: "确认退出当前账号？本机登录凭证将被清除。",
      confirmText: "退出",
      success: (res) => {
        if (res.confirm) logout()
      },
    })
  }

  const openLegal = (key: string) => {
    Taro.navigateTo({ url: `/pages/legal/index?key=${key}` })
  }

  const avatarText = user.username.slice(0, 1).toUpperCase() || "观"
  const versionNotes = version && version.has_active ? version.release_notes : ""
  const menuIcons: Record<string, string> = {
    user_agreement: "约",
    privacy: "隐",
    securities_disclosure: "证",
    calculation_methods: "算",
    about: "观",
  }
  return (
    <PageShell dock current="profile" fab={false}>
      {loggedIn ? (
        <>
          <View className="gl-card">
            <View className="gl-profile-hero clickable" onClick={() => Taro.navigateTo({ url: "/pages/profile-edit/index" })}>
              <View className="gl-avatar">{avatarText}</View>
              <View className="gl-profile-main">
                <View className="gl-row gl-between">
                  <View className="gl-profile-name">{user.name}</View>
                  <View className="gl-edit-chip">编辑</View>
                </View>
                <View className="gl-profile-username">@{user.username}</View>
                <View className="gl-profile-badges">
                  <Text className="gl-badge info">{roleLabel(user.role)}</Text>
                  <Text className="gl-badge success">微信登录</Text>
                </View>
              </View>
            </View>
            <View className="gl-grid-3 gl-profile-stats">
              <View className="gl-stat"><View className="gl-stat-label">交易策略</View><View className="gl-stat-value sm">{strategyCount}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">回测记录</View><View className="gl-stat-value sm">{backtestCount}</View></View>
              <View className="gl-stat"><View className="gl-stat-label">复盘记录</View><View className="gl-stat-value sm">{noteCount}</View></View>
            </View>
          </View>

          <View className="gl-card gl-member-card" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
            <View className="gl-section-head">
              <Text className="gl-section-title">会员与积分</Text>
              <Text className="gl-section-note">会员中心 →</Text>
            </View>
            {membership ? (
              <View className="gl-member-summary">
                <View className="gl-member-stat">
                  <Text className="gl-stat-label">当前会员</Text>
                  <View className="gl-member-plan-row">
                    <Text className="gl-member-plan">
                      {membership.membership.active ? membership.membership.plan_name : membership.membership.expired ? "会员已过期" : "免费版"}
                    </Text>
                    <Text className={`gl-badge ${membership.membership.active ? "success" : membership.membership.expired ? "warning" : "neutral"}`}>
                      {membership.membership.active ? "生效中" : membership.membership.expired ? "已过期" : "基础版"}
                    </Text>
                  </View>
                  <Text className="gl-member-foot">
                    {membership.membership.active && membership.membership.expires_at
                      ? `有效期至 ${formatDateTime(membership.membership.expires_at)}`
                      : "基础行情与个人数据功能免费使用"}
                  </Text>
                </View>
                <View className="gl-member-stat">
                  <Text className="gl-stat-label">积分余额</Text>
                  <Text className="gl-member-points gl-mono">{membership.points.balance}</Text>
                  <Text className="gl-member-foot">
                    {membership.checkin.checked_in_today
                      ? `今日已签到 · 连续 ${membership.checkin.current_streak} 天`
                      : `今日签到 +${membership.checkin.next_reward} 积分`}
                  </Text>
                </View>
              </View>
            ) : (
              <Text className="gl-caption">正在读取会员与积分信息…</Text>
            )}
          </View>

        </>
      ) : (
        <View className="gl-card">
          <View className="gl-section-head">
            <Text className="gl-section-title">欢迎来到观澜</Text>
            <Text className="gl-section-note">游客模式</Text>
          </View>
          <View className="gl-secondary" style={{ lineHeight: "1.7" }}>
            游客可浏览市场全景、个股行情与 K 线。登录后可查看个人策略指标、追踪、回测与复盘，数据按账号独立保存。
          </View>
          <View className="gl-form-actions">
            <Button className="gl-btn" onClick={() => goLogin("/pages/profile/index")}>登录 / 注册</Button>
          </View>
          <View className="gl-mt-16">
            <Button className="gl-btn secondary" onClick={() => openLegal("securities_disclosure")}>查看证券信息说明</Button>
          </View>
        </View>
      )}

      {loggedIn ? (
        <View className="gl-card">
          <View className="gl-section-head">
            <Text className="gl-section-title">账号与数据</Text>
          </View>
          <View className="gl-rows">
            <View className="gl-menu-item" onClick={() => Taro.navigateTo({ url: "/pages/password/index" })}>
              <View className="gl-menu-icon">锁</View>
              <View className="gl-menu-main">
                <View className="gl-menu-title">登录与安全</View>
                <View className="gl-menu-desc">设置或修改登录密码</View>
              </View>
              <Text className="gl-menu-arrow">→</Text>
            </View>
            <View className="gl-menu-item" onClick={() => Taro.navigateTo({ url: "/pages/notes/index" })}>
              <View className="gl-menu-icon">记</View>
              <View className="gl-menu-main">
                <View className="gl-menu-title">复盘归档</View>
                <View className="gl-menu-desc">查看和编辑全部复盘笔记</View>
              </View>
              <Text className="gl-menu-arrow">→</Text>
            </View>
          </View>
        </View>
      ) : null}

      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">平台文档</Text>
          <Text className="gl-section-note">规则与说明</Text>
        </View>
        <View className="gl-rows">
          {MENU_LINKS.map((item) => (
            <View className="gl-menu-item" key={item.key} onClick={() => openLegal(item.key)}>
              <View className="gl-menu-icon">{menuIcons[item.key] || "文"}</View>
              <View className="gl-menu-main">
                <View className="gl-menu-title">{item.label}</View>
                <View className="gl-menu-desc">{item.desc}</View>
              </View>
              <Text className="gl-menu-arrow">→</Text>
            </View>
          ))}
          <View className="gl-menu-item" onClick={() => Taro.navigateTo({ url: "/pages/contact/index" })}>
            <View className="gl-menu-icon">联</View>
            <View className="gl-menu-main">
              <View className="gl-menu-title">联系我们</View>
              <View className="gl-menu-desc">提交产品建议、问题反馈或数据疑问</View>
            </View>
            <Text className="gl-menu-arrow">→</Text>
          </View>
        </View>
      </View>

      <View className="gl-card">
        <View className="gl-section-head">
          <Text className="gl-section-title">版本信息</Text>
          <Text className={`gl-badge ${versionBadge}`}>{versionText}</Text>
        </View>
        <View className="gl-kv"><Text className="gl-kv-key">当前版本</Text><Text className="gl-kv-value gl-mono">v{MINIPROGRAM_VERSION}</Text></View>
        <View className="gl-kv"><Text className="gl-kv-key">线上版本</Text><Text className="gl-kv-value gl-mono">{version && version.has_active ? `v${version.latest_version}` : "—"}</Text></View>
        <View className="gl-kv"><Text className="gl-kv-key">最低兼容版本</Text><Text className="gl-kv-value gl-mono">{version && version.min_supported_version ? `v${version.min_supported_version}` : "不限"}</Text></View>
        {versionNotes ? <View className="gl-release-notes">{versionNotes}</View> : null}
        {versionError ? <View className="gl-field-error">{versionError}</View> : null}
        <View className="gl-action-wrap">
          <Button className="gl-btn secondary small" loading={checkingVersion} disabled={checkingVersion} onClick={() => void loadVersion(true)}>
            检查更新
          </Button>
        </View>
      </View>

      {loggedIn ? (
        <View className="gl-logout-wrap">
          <Button className="gl-btn danger" onClick={onLogout}>退出登录</Button>
        </View>
      ) : null}
    </PageShell>
  )
}

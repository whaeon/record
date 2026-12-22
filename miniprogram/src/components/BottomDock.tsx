import { Image, View, Text } from "@tarojs/components"
import Taro from "@tarojs/taro"
import { isDarkTheme } from "../platform/device"
import { hasSession } from "../services/auth"
import homeWhite from "../assets/icons/home-white.png"
import homeInk from "../assets/icons/home-ink.png"
import homeMuted from "../assets/icons/home-muted.png"
import strategyWhite from "../assets/icons/strategy-white.png"
import strategyInk from "../assets/icons/strategy-ink.png"
import strategyMuted from "../assets/icons/strategy-muted.png"
import backtestsWhite from "../assets/icons/backtests-white.png"
import backtestsInk from "../assets/icons/backtests-ink.png"
import backtestsMuted from "../assets/icons/backtests-muted.png"
import profileWhite from "../assets/icons/profile-white.png"
import profileInk from "../assets/icons/profile-ink.png"
import profileMuted from "../assets/icons/profile-muted.png"

type TabKey = "overview" | "strategy" | "backtests" | "profile"

interface Tab {
  key: TabKey
  label: string
  path: string
  auth: boolean
}

const TABS: Tab[] = [
  { key: "overview", label: "首页", path: "/pages/index/index", auth: false },
  { key: "strategy", label: "策略", path: "/pages/metrics/index", auth: true },
  { key: "backtests", label: "回测", path: "/pages/backtests/index", auth: true },
  { key: "profile", label: "我的", path: "/pages/profile/index", auth: false },
]

const ICONS: Record<string, { white: string; ink: string; muted: string }> = {
  overview: { white: homeWhite, ink: homeInk, muted: homeMuted },
  strategy: { white: strategyWhite, ink: strategyInk, muted: strategyMuted },
  backtests: { white: backtestsWhite, ink: backtestsInk, muted: backtestsMuted },
  profile: { white: profileWhite, ink: profileInk, muted: profileMuted },
}

interface Props {
  current: TabKey | string
}

export function BottomDock({ current }: Props) {
  const dark = isDarkTheme()
  const onTap = (tab: Tab) => {
    if (tab.key === current) return
    if (tab.auth && !hasSession()) {
      Taro.navigateTo({ url: `/pages/login/index?redirect=${encodeURIComponent(tab.path)}` })
      return
    }
    Taro.reLaunch({ url: tab.path })
  }

  return (
    <View className="gl-dock-wrap">
      <View className="gl-dock">
        {TABS.map((tab) => {
          const active = current === tab.key
          const iconSet = ICONS[tab.key]
          const colorKey = active ? (dark ? "ink" : "white") : "muted"
          return (
            <View
              key={tab.key}
              className={`gl-dock-item ${active ? "active" : ""}`}
              onClick={() => onTap(tab)}
            >
              <Image className="gl-dock-icon-img" src={iconSet[colorKey]} mode="aspectFit" />
              <Text className="gl-dock-label">{tab.label}</Text>
            </View>
          )
        })}
      </View>
    </View>
  )
}

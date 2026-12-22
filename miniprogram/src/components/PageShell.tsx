import { View } from "@tarojs/components"
import { useDidShow } from "@tarojs/taro"
import type { ReactNode } from "react"
import { syncNavigationBar } from "../platform/device"
import { BottomDock } from "./BottomDock"
import { ReviewFab } from "./ReviewFab"

interface Props {
  children: ReactNode
  dock?: boolean
  current?: string
  fab?: boolean
  className?: string
}

export function PageShell({ children, dock = false, current, fab = true, className = "" }: Props) {
  useDidShow(() => {
    syncNavigationBar()
  })
  return (
    <View className={`gl-page ${dock ? "" : "no-dock"} ${fab ? "has-fab" : "no-fab"} ${className}`}>
      {children}
      {dock ? <BottomDock current={current || "overview"} /> : null}
      {fab ? <ReviewFab hasDock={dock} /> : null}
    </View>
  )
}

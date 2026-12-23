import Taro, { useLoad } from "@tarojs/taro"
import { View } from "@tarojs/components"

// 策略指标与策略追踪已合并至 /pages/metrics/index；保留旧路由兼容跳转。
export default function TrackingRedirectPage() {
  useLoad(() => {
    Taro.redirectTo({ url: "/pages/metrics/index" })
  })
  return <View />
}

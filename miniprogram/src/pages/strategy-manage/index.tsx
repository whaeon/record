import Taro, { useLoad } from "@tarojs/taro"
import { View } from "@tarojs/components"

// 策略管理已改为策略页内抽屉；保留旧路由兼容跳转。
export default function StrategyManageRedirectPage() {
  useLoad(() => {
    Taro.redirectTo({ url: "/pages/metrics/index" })
  })
  return <View />
}

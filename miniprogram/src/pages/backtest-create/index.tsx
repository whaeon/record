import Taro, { useLoad } from "@tarojs/taro"
import { View } from "@tarojs/components"

// 新建回测已并入回测主页面；保留旧路由兼容跳转。
export default function BacktestCreateRedirectPage() {
  useLoad(() => {
    Taro.redirectTo({ url: "/pages/backtests/index?mode=create" })
  })
  return <View />
}

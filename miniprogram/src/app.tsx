import { PropsWithChildren } from "react"
import { useDidShow, useLaunch } from "@tarojs/taro"
import { syncNavigationBar } from "./platform/device"
import { checkVersionGate } from "./utils/versionGate"
import "./app.scss"

function App({ children }: PropsWithChildren) {
  useLaunch(() => {
    syncNavigationBar()
    void checkVersionGate(true)
  })

  useDidShow(() => {
    syncNavigationBar()
    void checkVersionGate(true)
  })

  return children
}

export default App

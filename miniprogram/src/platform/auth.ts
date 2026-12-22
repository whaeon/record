import Taro from "@tarojs/taro"

// Platform provider selection is compile-time, so pages and services do not
// branch on WeChat vs Douyin. Only WeChat is enabled on the backend today;
// Douyin can be added here + a server provider without rewriting pages.
export function platformProvider(): "wechat" | "douyin" {
  return process.env.TARO_ENV === "tt" ? "douyin" : "wechat"
}

export function getPlatformLoginCode(): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    if (typeof Taro.login !== "function") {
      reject(new Error("当前平台不支持平台授权登录"))
      return
    }
    Taro.login({
      success: (res) => {
        if (res.code) resolve(res.code)
        else reject(new Error("平台登录未返回授权码"))
      },
      fail: (err) => reject(new Error(err.errMsg || "平台登录失败")),
    })
  })
}

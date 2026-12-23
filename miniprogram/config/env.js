// 小程序构建期环境地址预设。界面不展示环境切换，测试/生产地址由构建参数决定。
const API_BASE_PRESETS = {
  // 本机微信开发者工具模拟器
  local: "http://127.0.0.1:8080",
  // 真机局域网调试：使用运行 API 的电脑局域网 IP（当前为 10.0.0.114）
  lan: "http://10.0.0.114:8080",
  // 正式环境（web 与 /api 同域反向代理；需配置到微信小程序 request 合法域名）
  prod: "https://ceyan.ccwu.cc",
}

function normalizeBaseUrl(value) {
  return String(value || "").trim().replace(/\/+$/, "")
}

function resolveApiBase(envName = process.env.API_ENV || "local", override = process.env.API_BASE_URL) {
  const custom = normalizeBaseUrl(override)
  if (custom) return custom
  return normalizeBaseUrl(API_BASE_PRESETS[envName] || API_BASE_PRESETS.local)
}

module.exports = { API_BASE_PRESETS, normalizeBaseUrl, resolveApiBase }

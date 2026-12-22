#!/usr/bin/env node
// Cross-platform build entry: node scripts/build.js <weapp|tt|h5> <local|lan|prod|custom> [extra taro args]
const path = require("path")
const { spawnSync } = require("child_process")
const { API_BASE_PRESETS, normalizeBaseUrl, resolveApiBase } = require("../config/env")

const target = process.argv[2] || "weapp"
const envName = process.argv[3] || process.env.API_ENV || "local"
const extraArgs = process.argv.slice(4)

if (!["weapp", "tt", "h5"].includes(target)) {
  console.error(`未知构建目标: ${target}（支持 weapp / tt / h5）`)
  process.exit(1)
}
if (!["local", "lan", "prod", "custom"].includes(envName)) {
  console.error(`未知环境: ${envName}（支持 local / lan / prod / custom）`)
  process.exit(1)
}

let apiBase = ""
if (envName === "custom") {
  apiBase = normalizeBaseUrl(process.env.API_BASE_URL)
  if (!apiBase) {
    console.error("custom 环境必须提供 API_BASE_URL，例如 API_BASE_URL=https://api.example.com")
    process.exit(1)
  }
} else {
  apiBase = resolveApiBase(envName, "")
}

console.log(`[build] target=${target} env=${envName} API_BASE_URL=${apiBase}`)

const taroBin = require.resolve("@tarojs/cli/bin/taro")
const result = spawnSync(
  process.execPath,
  [taroBin, "build", "--type", target, ...extraArgs],
  {
    cwd: path.resolve(__dirname, ".."),
    stdio: "inherit",
    env: {
      ...process.env,
      API_ENV: envName,
      API_BASE_URL: apiBase,
    },
  },
)
if (result.error) {
  console.error(result.error)
  process.exit(1)
}
process.exit(result.status === null ? 1 : result.status)

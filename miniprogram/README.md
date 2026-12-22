# 观澜小程序（原生 TypeScript）

`miniprogram/` 是独立的原生微信小程序工程（不使用 Taro / uni-app），只包含普通用户的策略研究能力，不包含任何管理端功能，也不提交上线发布。

T-132 交付工程骨架、DevTools 开发配置、请求/鉴权/版本检查层与核心 API 适配；完整只读页面与写操作页面分别由后续 T-133 / T-134 实现。

## 目录结构

```text
miniprogram/
├── project.config.json      # 微信开发者工具项目配置（miniprogramRoot: src/）
├── tsconfig.json            # 严格 TypeScript 配置（noEmit，DevTools TS 插件编译）
├── package.json             # 仅类型检查依赖（typescript + miniprogram-api-typings）
├── typings/index.d.ts       # miniprogram-api-typings 引用
└── src/
    ├── app.ts / app.json / app.wxss / theme.json / sitemap.json
    ├── styles/tokens.wxss   # 设计 tokens 映射（浅/深双主题）
    ├── config/
    │   ├── env.ts           # 环境 base URL 预设、切换与自定义地址
    │   └── version.ts       # 小程序版本号（与 package.json 保持一致）
    ├── utils/
    │   ├── session.ts       # Bearer token / 当前用户存储
    │   └── request.ts       # wx.request Promise 封装、统一错误提示、401 回登录
    ├── services/
    │   ├── auth.ts          # 登录、/api/me、退出
    │   ├── version.ts       # 公开版本检查
    │   ├── overview.ts      # 首页概览（GET /api/miniprogram/overview）
    │   ├── strategies.ts    # 策略列表
    │   ├── metrics.ts       # 指标日期与指标查询
    │   ├── tracking.ts      # 策略命中池快照与快照日列表
    │   ├── backtests.ts     # 回测列表/详情/成交/逐日/创建/取消/星标
    │   └── notes.ts         # 复盘列表/详情/保存
    ├── types/api.ts         # API 类型约定
    └── pages/
        ├── login/           # 登录 + 环境地址切换 + 版本检查状态
        └── index/           # 首页壳（Bearer 受保护接口与版本检查状态）
```

## 本地开发（微信开发者工具）

1. 安装类型依赖并做一次 TypeScript 检查（可选，但建议）：

   ```bash
   cd miniprogram
   npm install
   npm run typecheck
   ```

   注：微信开发者工具使用 `project.config.json` 中的 `useCompilerPlugins: ["typescript"]` 直接编译 `src/` 下的 `.ts`，`npm install` 只用于本地类型检查与 IDE 提示，不会生成提交产物。

2. 启动本地后端：

   ```bash
   docker compose up -d db api
   ```

   本地 API 地址为 `http://127.0.0.1:8080`。

3. 打开微信开发者工具 → 导入项目：
   - 目录选择本仓库的 `miniprogram/`（不是 `src/`）
   - AppID 选择「测试号」或使用 `project.config.json` 中的 `touristappid`
   - 项目名：`guanlan-miniprogram`

4. 打开「详情 → 本地设置」：
   - 勾选「不校验合法域名、web-view（业务域名）、TLS 版本以及 HTTPS 证书」
   - 调试基础库建议 3.7.12 或与 `project.config.json` 保持一致

5. 编译后在模拟器中打开登录页：
   - 默认环境 `本地` 指向 `http://127.0.0.1:8080`
   - 使用后端已有账号登录（默认管理员由 `INITIAL_USERNAME` / `INITIAL_PASSWORD` 初始化，或在 Web `/users` 创建普通用户）
   - 登录成功后保存 Bearer token 并进入首页壳；首页会自动调用 `GET /api/me` 验证受保护接口，并调用 `GET /api/version/check` 获取版本信息
   - 若 token 过期/被重置（401），请求层会自动清除本地会话并 `reLaunch` 回登录页

## 环境切换与域名白名单

### 请求环境

`src/config/env.ts` 提供三个预设环境与自定义地址：

| 环境 | 默认 base URL | 用途 |
|---|---|---|
| `本地` | `http://127.0.0.1:8080` | DevTools 模拟器本地开发（需关闭域名校验） |
| `局域网` | `http://192.168.1.2:8080`（示例） | 真机调试时改为电脑局域网 IP |
| `生产` | `https://your-domain.example.com`（示例） | 公网 HTTPS 域名 |

登录页底部可直接选择预设环境，或填写自定义 base URL 并点击「应用地址」。选择保存在本地存储 `gl_env_config`，请求层每次发送前读取，无需重新编译。

### 合法域名配置（上线前）

微信小程序正式环境只允许配置 HTTPS 合法域名，不能使用 IP、localhost 或未备案 HTTP：

1. 在微信公众平台 → 开发管理 → 开发设置 → 服务器域名 → `request` 合法域名中添加你的 API 域名，例如 `https://api.example.com`。
2. 服务器需使用受信任的 HTTPS 证书（TLS 1.2+）。
3. 本地/局域网调试仅在开发者工具勾选「不校验合法域名」或使用真机调试时生效，不能替代正式域名配置。
4. 当前工程配置 `urlCheck: false` 只用于本地开发，不会也不应提交上线发布。

## 请求层与鉴权约定

- `utils/request.ts`
  - 统一拼接 `baseUrl + path`；GET 参数自行序列化为 query，避免平台差异。
  - 自动附加 `Authorization: Bearer <token>`（登录、版本检查等公开接口传 `auth: false`）。
  - 非 2xx 统一转 `ApiError(status, code, message, body)`；网络失败转 `NetworkError`。
  - 非静默请求会自动 `wx.showToast` 展示错误；页面也可使用 `getErrorMessage` 做内联提示。
  - 受保护请求收到 401 时清除 `gl_token` / `gl_user` 并跳回登录页。
- `utils/session.ts`：token 存 `gl_token`，当前用户存 `gl_user`；`services/auth.ts` 负责登录、`/api/me` 与退出。
- 启动版本检查：`app.ts` 调用 `GET /api/version/check?app=miniprogram&platform=wechat&current_version=0.1.0`，当前版本号在 `config/version.ts`，需与 `package.json` 保持一致。首页可手动重新检查并展示最新版本/最低兼容版本/发布说明。
- 统一错误提示：网络异常、鉴权失效、后端错误均通过同一请求层提示，避免各页面各自处理。

## 设计 tokens

`src/styles/tokens.wxss` 将 `docs/DESIGN.md` 的单色科技视觉与浅/深双主题映射为 `--gl-*` 变量：

- 浅色：冷灰画布 `#e9edf3`、白色半透明表面、墨黑文字/主操作
- 深色（`@media (prefers-color-scheme: dark)`）：近黑 `#030304`、低透深色表面、银白文字/主操作
- 状态色：success / warning / error / info 使用饱和语义色
- 形状与阴影：`--gl-radius-*`、`--gl-shadow-*`；页面 WXSS 只引用变量，不硬编码主题色
- `app.json` 开启 `darkmode` 并通过 `theme.json` 同步系统导航栏/页面背景；`app.wxss` 提供 `.page`、`.card`、`.button`、`.badge`、`.input` 等基础类

## API 适配清单

| 操作 | 适配函数 | 后端接口 |
|---|---|---|
| 登录 / 当前用户 / 退出 | `login` / `getMe` / `logout` | `POST /api/login`、`GET /api/me` |
| 版本检查（公开） | `checkMiniProgramVersion` | `GET /api/version/check` |
| 首页概览（T-132 新增精简聚合） | `getMiniOverview` | `GET /api/miniprogram/overview` |
| 策略列表 | `listStrategies` | `GET /api/strategies` |
| 指标日期 / 指标 | `listMetricDates` / `listMetrics` | `GET /api/metrics/dates`、`GET /api/metrics` |
| 策略追踪 | `getStrategyPicks` / `getStrategyPickDays` | `GET /api/strategies/:id/picks`、`GET /api/strategies/:id/pick-days` |
| 回测列表 / 详情 / 成交 / 逐日 | `listBacktests` / `getBacktest` / `getBacktestOrders` / `getBacktestDaily` | `GET /api/backtests*` |
| 回测创建 / 取消 / 星标 | `createBacktest` / `cancelBacktest` / `starBacktest` | `POST /api/backtests*` |
| 复盘列表 / 详情 / 保存 | `listNotes` / `getNote` / `saveNote` | `GET /api/notes`、`GET/PUT /api/notes/:date` |

管理端接口（`/api/admin/*`、`/api/schedule/*`、`/api/datasource/*`）故意不纳入小程序适配层。

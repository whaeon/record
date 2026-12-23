# 观澜跨端小程序（Taro + React + TypeScript）

`miniprogram/` 是观澜独立的跨端移动前端工程，使用 Taro 4.3 + React 18 + TypeScript，一套代码可构建到：

- 微信小程序：`dist/weapp/`
- 抖音小程序：`dist/tt/`
- H5：`dist/h5/`（调试与备用）

小程序不包含任何管理端功能，也不通过 WebView 嵌入 Web 页面或引导用户前往 Web 端。所有业务能力均调用同一套后端 API，用户数据隔离由 Bearer token 与后端 `user_<id>` schema 决定。

## 功能范围

- 游客可浏览：首页市场概览、个股搜索、个股详情与 K 线、涨跌停/停牌名单。
- 登录后可访问：策略指标、策略追踪、策略管理、策略回测（列表/新建/详情/取消/收藏/删除）、复盘归档与编辑、个人中心。
- 登录方式：
  - 微信一键登录 / 注册（首次登录自动创建普通用户并初始化独立数据空间）
  - 已有账号用户名密码登录（不提供用户名密码注册入口）
- 底部四栏导航：首页 / 策略 / 回测 / 我的。
- 复盘悬浮按钮：可拖动、松手吸附屏幕边缘、位置持久化；显示在主要业务页，隐藏于“我的”、登录、文档、密码、复盘页；点击打开底部快速复盘弹层（默认当天，可切换日期、编辑/预览、保存；查看全部复盘）。
- 用户中心：个人资料（头像/名称点击进入 `pages/profile-edit` 编辑显示名）、数据摘要、登录与安全（设置/修改登录密码）、复盘归档、关于观澜、用户协议、隐私政策、证券信息说明、数据与计算口径说明、联系我们、版本信息与更新提示。
- 联系我们：用户中心提供反馈入口，支持功能建议/问题反馈/数据疑问/其他分类、可选联系方式和 5–2000 字正文；后端存入 `public.contact_messages`，网页版管理员通过 `/contact-messages` 查看与处理。
- 日期选择：首页、指标筛选/录入、追踪补齐、新建回测的日期均使用 `DateSheetPicker` 从有历史数据的交易日中选择，并展示当日行情条数与覆盖不足提示；无历史数据时给出明确空态提示。
- 版本门禁：启动与前台恢复检查版本；低于最低兼容版本或需强制更新时阻断提示；可选更新展示发布说明。
- 不展示任何服务器地址、环境切换、部署信息或开发者身份 UI。

## 目录结构

```text
miniprogram/
├── config/                  # Taro 构建配置（按目标平台输出 dist/<target>）
├── babel.config.js
├── tsconfig.json
├── project.config.json      # 微信 DevTools 配置（miniprogramRoot: dist/weapp/）
└── src/
    ├── app.tsx / app.config.ts / app.scss   # 入口、路由、全局 tokens 与组件样式
    ├── config/version.ts                    # 小程序版本（当前 0.2.0）
    ├── platform/                            # 跨平台适配：storage / device / 导航栏
    ├── services/                            # 登录、版本、公开行情、策略、指标、追踪、回测、复盘、法律文档
    ├── utils/                               # request、session、authGuard、versionGate、format、markdown
    ├── types/                               # API 类型
    ├── components/
    │   ├── PageShell.tsx                    # 统一页头、四栏 Dock 与悬浮复盘入口
    │   ├── BottomDock.tsx                   # 首页 / 策略 / 回测 / 我的
    │   ├── ReviewFab.tsx                    # 可拖动复盘悬浮按钮 + 快速复盘弹层
    │   ├── LineChart.tsx                    # Canvas 2D 折线图
    │   └── StatePanel.tsx                   # 加载 / 空 / 错误态
    └── pages/
        ├── index/                           # 市场概览、个股搜索、盘面名单
        ├── stock-detail/                    # 个股详情与 K 线
        ├── metrics/                         # 策略指标
        ├── tracking/                        # 策略追踪
        ├── strategy-manage/                 # 策略管理
        ├── backtests/ backtest-create/ backtest-detail/
        ├── profile/                         # 独立用户中心
        ├── profile-edit/                    # 编辑个人资料（显示名）
        ├── contact/                         # 联系我们 / 用户反馈
        ├── login/                           # 双模式登录
        ├── password/                        # 登录与安全
        ├── legal/                           # 平台文档渲染
        ├── notes/ note-detail/              # 复盘归档与编辑
        └── ...
```

## 本地开发与构建

使用 Docker 的 Node 22 执行构建（或本机 Node 22）：

```bash
cd miniprogram
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm install"
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm run typecheck"
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm run build:weapp"
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm run build:tt"
```

产物：

- 微信小程序：`miniprogram/dist/weapp/`
- 抖音小程序：`miniprogram/dist/tt/`

### 构建环境地址

小程序运行时界面不提供服务器地址或环境切换入口，API 地址由构建期预设决定（`config/env.js`）：

| 环境 | 预设地址 | 用途 |
|---|---|---|
| `local` | `http://127.0.0.1:8080` | 本机微信开发者工具模拟器 |
| `lan` | `http://10.0.0.114:8080` | 真机局域网测试（手机与开发机在同一局域网） |
| `prod` | `https://ceyan.ccwu.cc` | 正式环境（Web 与 `/api` 同域反向代理；需加入微信小程序 request 合法域名） |
| `custom` | 环境变量 `API_BASE_URL` | 临时指定其他地址 |

常用命令：

```bash
# 本地模拟器（127.0.0.1）
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm run build:weapp:local"

# 真机局域网测试（10.0.0.114）
docker run --rm -v "$PWD":/app -w /app node:22-bookworm sh -c "npm run build:weapp:lan"

# 生产构建（已指向 https://ceyan.ccwu.cc；也可用 API_BASE_URL 临时覆盖）
docker run --rm -v "$PWD":/app -w /app -e API_BASE_URL=https://api.example.com node:22-bookworm sh -c "npm run build:weapp:custom"

# 抖音目标同样支持环境后缀
npm run build:tt:local
npm run build:tt:lan
npm run build:tt:prod
```

- 真机局域网测试前确认：后端监听 `0.0.0.0:8080`（Docker compose 已映射 8080 端口）、手机与电脑在同一局域网、Windows 防火墙允许 8080 端口入站；若开发机局域网 IP 变化，请修改 `config/env.js` 的 `lan` 预设。
- 正式环境 `prod=https://ceyan.ccwu.cc`（Web 与 `/api` 同域反向代理）；真机调试/正式发布前需在微信公众平台将该域名加入「request 合法域名」。
- 跨域：原生小程序请求不受浏览器 CORS 限制；H5/浏览器跨域由后端 CORS 中间件处理，默认允许 `https://ceyan.ccwu.cc`、`http://ceyan.ccwu.cc` 与本地开发地址，额外来源通过 `CORS_ALLOWED_ORIGINS` 配置。

## 微信开发者工具启动

1. 启动本地后端：

   ```bash
   docker compose up -d db api parser datasource
   ```

   默认 API 地址 `http://127.0.0.1:8080`。

2. 构建微信小程序产物并确认 `miniprogram/dist/weapp/` 已生成。`project.config.json` 中 `miniprogramRoot` 为 `dist/weapp/`，保留本地 appid/projectname（不要提交本地 `project.private.config.json`）。

3. 微信开发者工具 → 导入项目：
   - 目录选择 `miniprogram/`
   - AppID 使用 `project.config.json` 中配置或本地测试号
   - 项目名 `guanlan-miniprogram`

4. 本地设置：
   - 勾选「不校验合法域名、web-view（业务域名）、TLS 版本以及 HTTPS 证书」（仅本地开发）
   - 基础库建议 3.7.12 或与 `project.config.json` 一致

5. 模拟器测试使用 `build:weapp:local`（`127.0.0.1`）；真机局域网测试使用 `build:weapp:lan`（`10.0.0.114`），并保持本地后端与手机同一局域网、8080 端口可访问。

### 本地微信登录联调

没有真实微信 AppID/Secret 时，后端设置 `WECHAT_DEV_LOGIN=true`（本地 `.env` 已开启）后，小程序仍调用同一登录接口；服务端用稳定 `dev_id` 模拟微信 openid。界面不展示任何开发身份或环境配置。

正式环境配置 `WECHAT_APPID`、`WECHAT_SECRET` 并设置 `WECHAT_DEV_LOGIN=false`；同时在小程序平台管理后台配置 `request` 合法域名（必须 HTTPS）。

## 抖音小程序

同一套页面代码构建抖音目标：

```bash
npm run build:tt
```

使用抖音开发者工具导入 `miniprogram/dist/tt/`（项目配置与合法域名按抖音平台要求设置）。服务端已预留 `PlatformAuthProvider` 抽象，当前仅启用 `wechat` provider；后续接入抖音登录时只需新增服务端 provider 与 `platform/auth` 对应的登录适配，页面无需重写。

## 测试账号与登录验证

登录页提供：

- 微信一键登录 / 注册：首次自动创建普通用户。
- 账号密码：使用已有 Web 账号或 `POST /api/admin/users` 创建的账号；微信注册用户可在「我的 → 登录与安全」设置初始登录密码后使用用户名密码登录。

登录前必须勾选同意《用户协议》《隐私政策》《证券信息说明》；协议和说明可在登录页或「我的 → 平台文档」查看。

## 法律文档与占位符

平台文档由后端统一提供（公开接口，不依赖登录）：

| 文档 | key |
|---|---|
| 关于观澜 | `about` |
| 用户协议 | `user_agreement` |
| 隐私政策 | `privacy` |
| 证券信息说明 | `securities_disclosure` |
| 数据与计算口径说明 | `calculation_methods` |

当前文档中的运营主体名称、联系邮箱、注册地址、生效日期使用【占位符】。正式发布前需补齐并由合规/法务审阅；该项已放入 `docs/QUEUE.md` 想法池，与 Web 版协议/官网接入一并处理。

## API 与适配清单

| 页面 / 操作 | 服务函数 | 后端接口 |
|---|---|---|
| 登录配置 / 微信登录 | `getPlatformAuthConfig` / `loginWithPlatform` | `GET /api/miniprogram/auth/config`、`POST /api/miniprogram/auth/wechat/login` |
| 用户名密码登录 | `loginWithPassword` | `POST /api/login` |
| 当前用户 / 显示名 / 密码 | `getMe` / `updateMe` / `changePassword` | `GET /api/me`、`PUT /api/me`、`POST /api/me/password` |
| 版本检查 | `checkMiniProgramVersion` | `GET /api/version/check` |
| 法律文档 | `listLegalDocuments` / `getLegalDocument` | `GET /api/legal/docs`、`GET /api/legal/docs/:key` |
| 联系我们 / 用户反馈 | `submitContactMessage` | `POST /api/contact/messages` |
| 游客概览 / 登录概览 | `getMiniPublicOverview` / `getMiniOverview` | `GET /api/miniprogram/public/overview`、`GET /api/miniprogram/overview` |
| 可用历史交易日 | `getAvailableDates` | `GET /api/miniprogram/public/dates?limit=250` |
| 盘面名单 | `getMarketOverview` | `GET /api/miniprogram/public/market` |
| 个股搜索/详情/K线 | `searchStocks` / `getStock` / `getStockBars` | `GET /api/miniprogram/public/stocks/search`、`.../:code`、`.../:code/bars` |
| 策略列表 / 管理 | `listStrategies` / `createStrategy` / `updateStrategy` / `setStrategyActive` / `deleteStrategy` | `/api/strategies*` |
| 指标 | `listMetricDates` / `listMetrics` / `createMetric` / `updateMetric` | `/api/metrics*` |
| 追踪 | `getStrategyPicks` / `getStrategyPickDays` | `GET /api/strategies/:id/picks`、`.../pick-days` |
| 补齐历史 | `createScreeningJob` / `getScreeningJob` / `cancelScreeningJob` | `POST/GET /api/screening/jobs*` |
| 重算当日 | `runStrategyAutoMetrics` | `POST /api/strategies/:id/auto` |
| 回测 | `listBacktests` / `getBacktest` / `createBacktest` / `cancelBacktest` / `starBacktest` / `deleteBacktest` / 成交/逐日 | `/api/backtests*` |
| 复盘 | `listNotes` / `getNote` / `saveNote` | `GET /api/notes*`、`PUT /api/notes/:date` |

管理端接口（`/api/admin/*`、`/api/schedule/*`、`/api/datasource/*`、`/api/admin/parse/*`、`/api/admin/contact/messages*` 等）不纳入小程序适配层；网页版管理端新增「联系我们」用户反馈管理页 `/contact-messages`。

## 请求与鉴权约定

- `src/utils/request.ts`：统一拼接构建期 `API_BASE_URL`；GET 查询序列化；自动附加 `Authorization: Bearer <token>`；非 2xx 转 `ApiError(status, code, message, body)`，网络失败转 `NetworkError`；非静默请求统一 Toast；受保护请求收到 401 时清理会话并跳转登录页（保留当前路由 `redirect`）。
- `src/utils/session.ts`：token 存 `gl_token`，用户存 `gl_user`；版本门禁与登录状态读取本地会话。
- `src/utils/authGuard.ts`：受保护页面守卫；未登录跳转登录页并在登录成功后回到原目标。
- 平台能力访问集中在 `src/platform/` 与 Taro API，页面不直接调用 `wx.*`，便于后续抖音/其他平台扩展。

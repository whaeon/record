# 观澜 Windows 同花顺半自动执行 Agent

服务端通过 WebSocket（`/api/execution/ws`）**主动推送**执行单，不做轮询。Agent 收到后提示；按全局热键激活**同花顺远航版**，用快捷键 + 剪贴板填入代码、价格、数量，**停在最终提交前**，由你人工核对并点击买入/卖出。Agent 不保存券商账号密码，也不自动提交委托。

## 安装（Windows）

1. 安装 Python 3.11+（安装时勾选 Add Python to PATH）。
2. 进入本目录安装依赖：

```powershell
cd tools\ths-agent
pip install -r requirements.txt
```

3. 复制配置：

```powershell
copy config.example.json config.json
```

4. 使用 `list-windows.bat` 或 `python agent.py --list-windows` 查看窗口标题。然后编辑 `config.json`：
   - `base_url`：本地 `http://127.0.0.1:8080` 或公网 `https://ceyan.ccwu.cc`
   - `username`：观澜登录用户名（默认 `admin`）
   - `token`：可留空；留空时启动会交互式询问观澜登录密码，登录后拿临时 token（不写盘）。也可用环境变量 `GL_AGENT_TOKEN`
   - `dry_run`：默认 `true`（演练，不操作客户端）；确认流程后再改 `false`
   - `window_title_contains`：先运行 `python agent.py --list-windows` 查看同花顺远航版窗口标题，把关键词填准确
   - `open_buy_key` / `open_sell_key`：打开买入/卖出弹窗的快捷键（默认 `f1` / `f2`，请按你的远航版实际快捷键调整）
   - `fill_steps`：填单步骤，默认：粘贴代码 → Enter → Tab → 粘贴价格（手填模式自动跳过）→ Tab → 粘贴数量。**不要把步骤配成按最终提交键**

## 启动

最简单：在 Windows 资源管理器打开本目录，先双击 `install.bat` 安装依赖（首次会生成 `config.json`），编辑 `config.json` 后双击 `run-agent.bat`。

也可以命令行启动：

```powershell
python agent.py --config config.json
```

> 脚本必须在 **Windows 本机用 Windows Python** 运行，不能直接在 WSL 里运行（WSL 无法操作 Windows 桌面窗口和全局热键）。如果代码在 WSL 中，可复制整个 `tools/ths-agent` 目录到 Windows 盘（例如 `C:\Users\PC\guanlan-agent`）再运行。

看到「已连接服务端（服务端主动推送）」和热键列表即可。Web 端 `/execution` 页面会显示本地 Agent 在线数量。

### 全局热键（可在 config.json 修改）

| 热键 | 作用 |
|---|---|
| `Ctrl+Alt+B` | 取最早一条待填买入单，打开买入弹窗并填单（停在提交前） |
| `Ctrl+Alt+S` | 取最早一条待填卖出单，打开卖出弹窗并填单（停在提交前） |
| `Ctrl+Alt+D` | 弹窗填写实际成交价/累计成交数量，回执 `filled` 并更新实时账本（部分成交可再次确认） |
| `Ctrl+Alt+N` | 跳过当前单，回执 `skipped` |
| `Ctrl+Alt+P` | 暂停/恢复填单（仍接收推送） |

## 推荐首次使用流程

1. 保持 `dry_run: true`，在 Web `/execution` 页面新建一单，确认 Agent 控制台立即打印执行单内容。
2. 在同花顺远航版手动试一下买入/卖出弹窗打开后的焦点顺序，核对 `fill_steps` 是否需要调整。
3. 关掉 `dry_run`，打开同花顺并登录（由你手动登录，Agent 不碰账号密码）。
4. 按 `Ctrl+Alt+B`，检查代码/价格/数量是否填对；确认填对后，**人工点击买入/卖出提交**，再按 `Ctrl+Alt+D`。
5. 人工在同花顺提交后按 `Ctrl+Alt+D`，在弹出的窗口填写实际成交价与**累计实际成交数量**（默认带出限价/计划数量，支持分笔部分成交：未达到计划数量时执行单保持 `filling`，全部成交后置 `filled`），服务端按实际成交校验现金/T+1 并重放实时持仓账本；若窗口激活失败，用 `--list-windows` 找到准确标题并修改 `window_title_contains`；若热键不生效，尝试以管理员身份运行终端。
6. 建议先用最小数量验证；不要一开始就用大额自动填单。

## 协议

- 连接：`GET /api/execution/ws`，`Authorization: Bearer <token>`（WebSocket 握手头）
- 服务端 → Agent：
  - `{"type":"snapshot","intents":[...]}` 连接/重连时补发全部未完成单
  - `{"type":"intent","intent":{...}}` 新单立即推送 / 状态变更
- Agent → 服务端：
  - `{"type":"ack","intent_id":1,"status":"received|filling|filled|skipped|failed","message":"...","filled_price":12.34,"filled_shares":100,"filled_fee":5.0}`（`filled_price`/`filled_shares`/`filled_fee` 仅 `filled` 时携带；`filled_shares` 为累计成交数量、`filled_price` 为本笔成交价、`filled_fee` 可选为本笔实际费用，服务端按流水重放实时账本并拒绝现金不足/T+1 超卖回执）
- 服务端只记录状态，不连接券商、不自动提交委托。

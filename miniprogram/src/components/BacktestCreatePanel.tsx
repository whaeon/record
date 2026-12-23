import { Button, Input, Text, View } from "@tarojs/components"
import Taro from "@tarojs/taro"
import { useCallback, useEffect, useState } from "react"
import { DateSheetPicker, type DateOption } from "./DateSheetPicker"
import { SelectDropdown } from "./SelectDropdown"
import { ErrorPanel, LoadingPanel } from "./StatePanel"
import { TradeRuleEditor } from "./TradeRuleEditor"
import { createBacktest } from "../services/backtests"
import { getAvailableDates } from "../services/dates"
import { getIRSchema } from "../services/ir"
import { listStrategies } from "../services/strategies"
import type { BacktestConfig, IRSchema, Strategy } from "../types/api"
import {
  buildBacktestConfig,
  validateRuleDraft,
  type BacktestFormValues,
  type BacktestRules,
  type RuleDraft,
  type RuleKind,
} from "../utils/backtest"
import { membershipLimitError, type MembershipLimitInfo } from "../utils/membership"
import { ApiError, getErrorMessage, showErrorToast } from "../utils/request"

const EXECUTIONS: { key: "auto" | "minute" | "daily"; label: string }[] = [
  { key: "auto", label: "自动" },
  { key: "minute", label: "分钟" },
  { key: "daily", label: "日线" },
]

function backtestError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.status === 409) return "当前已有回测正在运行，请等待完成或取消后再创建"
    if (err.status === 404) return "策略不存在或已删除"
    if (err.status === 400) return err.message || "回测参数不合法"
    if (err.status === 503) return "数据源或解析服务暂时不可用，请稍后重试"
  }
  return getErrorMessage(err, fallback)
}

export function BacktestCreatePanel() {
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [schema, setSchema] = useState<IRSchema | null>(null)
  const [dateOptions, setDateOptions] = useState<DateOption[]>([])
  const [dateRange, setDateRange] = useState({ earliest: "", latest: "", total: 0 })

  const [strategyKey, setStrategyKey] = useState("")
  const [fromDate, setFromDate] = useState("")
  const [toDate, setToDate] = useState("")

  const [execution, setExecution] = useState<"" | "daily" | "minute" | "auto">("")
  const [capital, setCapital] = useState("")
  const [equityPct, setEquityPct] = useState("")
  const [maxTranches, setMaxTranches] = useState("")
  const [maxPositions, setMaxPositions] = useState("")
  const [maxHoldingDays, setMaxHoldingDays] = useState("")
  const [maxPositionPct, setMaxPositionPct] = useState("")
  const [maxTotalPct, setMaxTotalPct] = useState("")
  const [completeness, setCompleteness] = useState("")
  const [slippage, setSlippage] = useState("")
  const [commission, setCommission] = useState("")
  const [minCommission, setMinCommission] = useState("")
  const [stamp, setStamp] = useState("")
  const [transfer, setTransfer] = useState("")
  const [failedBoardStop, setFailedBoardStop] = useState(false)
  const [minBoardFills, setMinBoardFills] = useState("")

  const [entryRules, setEntryRules] = useState<RuleDraft[]>([])
  const [addRules, setAddRules] = useState<RuleDraft[]>([])
  const [reduceRules, setReduceRules] = useState<RuleDraft[]>([])
  const [clearRules, setClearRules] = useState<RuleDraft[]>([])
  const [activeRule, setActiveRule] = useState<RuleKind>("entry")
  const [fundsOpen, setFundsOpen] = useState(false)
  const [execOpen, setExecOpen] = useState(false)

  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")
  const [creating, setCreating] = useState(false)
  const [formError, setFormError] = useState("")
  const [formLimit, setFormLimit] = useState<MembershipLimitInfo | null>(null)

  const init = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const [list, availability, irSchema] = await Promise.all([
        listStrategies(),
        getAvailableDates(250).catch(() => null),
        getIRSchema(),
      ])
      setStrategies(list)
      setSchema(irSchema)
      const options: DateOption[] = availability
        ? availability.dates.map((d) => ({
            date: d.date,
            hint: `当日行情 ${d.bars} 只`,
            warn: availability.reference_rows > 0 && d.bars < availability.reference_rows * 0.9,
          }))
        : []
      setDateOptions(options)
      if (availability) setDateRange({ earliest: availability.earliest, latest: availability.latest, total: availability.total })
      if (options.length > 0) {
        setToDate((current) => (current && options.some((o) => o.date === current) ? current : options[0].date))
        setFromDate((current) => {
          if (current && options.some((o) => o.date === current)) return current
          const recent = options.slice(0, 21)
          const preferred = [...recent].reverse().find((o) => !o.warn) || recent[recent.length - 1] || options[0]
          return preferred.date
        })
      }
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(backtestError(err, "加载回测配置失败"))
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void init()
  }, [init])

  const selectedStrategy = strategies.find((s) => String(s.id) === strategyKey) || null
  const strategyOptions = strategies.map((s) => ({
    value: String(s.id),
    label: s.is_active ? s.name : `${s.name}（停用）`,
  }))
  const ruleTabs: { kind: RuleKind; label: string; count: number }[] = [
    { kind: "entry", label: "建仓", count: entryRules.length },
    { kind: "add", label: "加仓", count: addRules.length },
    { kind: "reduce", label: "减仓", count: reduceRules.length },
    { kind: "clear", label: "清仓", count: clearRules.length },
  ]
  const activeRuleTab = ruleTabs.find((tab) => tab.kind === activeRule) || ruleTabs[0]
  const executionLabel = EXECUTIONS.find((item) => item.key === execution)?.label || "待配置"
  const fundsSummary = `初始资金 ${capital ? `¥${capital}` : "待填"} · 每次权益 ${equityPct ? `${equityPct}%` : "待填"} · 最多 ${maxPositions || "待填"} 只 / ${maxHoldingDays || "待填"} 日 · 日内打板熔断${failedBoardStop ? "开启" : "关闭"}`
  const execSummary = `撮合 ${executionLabel} · 完整度 ${completeness ? `${completeness}%` : "待填"} · 滑点 ${slippage ? `${slippage}%` : "待填"} · 佣金 ${commission ? `${commission}%` : "待填"} · 印花税 ${stamp ? `${stamp}%` : "待填"}`

  const onSelectStrategy = (value: string) => {
    setStrategyKey(value)
    setFormError("")
    setFormLimit(null)
  }

  const validateAndBuild = (): {
    config?: BacktestConfig
    errors: string[]
    focus?: { rule?: RuleKind; funds?: boolean; exec?: boolean }
  } => {
    const basicErrors: string[] = []
    const ruleErrors: string[] = []
    const fundErrors: string[] = []
    const fundMissing: string[] = []
    const execErrors: string[] = []
    const execMissing: string[] = []
    const focus: { rule?: RuleKind; funds?: boolean; exec?: boolean } = {}

    const readNumber = (
      raw: string,
      label: string,
      section: "funds" | "exec",
      check: (value: number) => string,
    ): number => {
      const missing = section === "funds" ? fundMissing : execMissing
      const errors = section === "funds" ? fundErrors : execErrors
      if (!raw.trim()) {
        missing.push(label)
        return 0
      }
      const value = Number(raw)
      if (!Number.isFinite(value)) {
        errors.push(`${label}必须是有效数字`)
        return 0
      }
      const error = check(value)
      if (error) {
        errors.push(`${label}${error}`)
        return 0
      }
      return value
    }

    const sid = Number(strategyKey)
    if (!sid) basicErrors.push("请选择回测策略")
    if (!fromDate || !toDate) {
      basicErrors.push("请选择回测开始和结束交易日")
    } else if (!dateOptions.some((o) => o.date === fromDate) || !dateOptions.some((o) => o.date === toDate)) {
      basicErrors.push("请选择有历史数据的开始/结束交易日")
    } else if (fromDate > toDate) {
      basicErrors.push("回测开始日期不能晚于结束日期")
    }

    const ruleSets: { kind: RuleKind; label: string; list: RuleDraft[] }[] = [
      { kind: "entry", label: "建仓规则", list: entryRules },
      { kind: "add", label: "加仓规则", list: addRules },
      { kind: "reduce", label: "减仓规则", list: reduceRules },
      { kind: "clear", label: "清仓规则", list: clearRules },
    ]
    if (entryRules.length === 0) {
      ruleErrors.push("请至少配置一条建仓规则（否则不会产生持仓）")
      focus.rule = "entry"
    }
    for (const set of ruleSets) {
      for (let i = 0; i < set.list.length; i += 1) {
        const msg = validateRuleDraft(set.list[i], set.kind, schema!, i)
        if (msg) {
          ruleErrors.push(msg)
          if (!focus.rule) focus.rule = set.kind
        }
      }
    }

    const beforeFunds = fundErrors.length + fundMissing.length
    const cap = readNumber(capital, "初始资金", "funds", (n) => (n > 0 ? "" : "必须大于 0"))
    const eq = readNumber(equityPct, "每次买入权益比例", "funds", (n) => (n > 0 && n <= 100 ? "" : "必须在 0~100% 之间（不含 0）"))
    const tranches = readNumber(maxTranches, "同票最多买入笔数", "funds", (n) => (Number.isInteger(n) && n >= 1 && n <= 5 ? "" : "必须是 1~5 的整数"))
    const positions = readNumber(maxPositions, "最大持仓数", "funds", (n) => (Number.isInteger(n) && n >= 1 && n <= 20 ? "" : "必须是 1~20 的整数"))
    const holdDays = readNumber(maxHoldingDays, "最长持有交易日", "funds", (n) => (Number.isInteger(n) && n >= 1 && n <= 30 ? "" : "必须是 1~30 的整数"))
    const maxPosPct = readNumber(maxPositionPct, "单票上限", "funds", (n) => (n > 0 && n <= 100 ? "" : "必须在 0~100% 之间（不含 0）"))
    const maxTotPct = readNumber(maxTotalPct, "总仓上限", "funds", (n) => (n > 0 && n <= 100 ? "" : "必须在 0~100% 之间（不含 0）"))
    const boardFills = readNumber(minBoardFills, "允许打板成交笔数", "funds", (n) => (Number.isInteger(n) && n >= 1 && n <= 99 ? "" : "必须是 1~99 的整数"))
    if (fundErrors.length + fundMissing.length > beforeFunds) focus.funds = true

    const beforeExec = execErrors.length + execMissing.length
    if (!execution) execErrors.push("请选择撮合级别")
    const complete = readNumber(completeness, "完整度告警阈值", "exec", (n) => (n > 0 && n <= 100 ? "" : "必须在 0~100% 之间（不含 0）"))
    const slip = readNumber(slippage, "滑点", "exec", (n) => (n >= 0 ? "" : "不能为负数"))
    const comm = readNumber(commission, "佣金率", "exec", (n) => (n > 0 ? "" : "必须大于 0"))
    const minComm = readNumber(minCommission, "最低佣金", "exec", (n) => (n > 0 ? "" : "必须大于 0"))
    const stampRate = readNumber(stamp, "印花税", "exec", (n) => (n > 0 ? "" : "必须大于 0"))
    const transferRate = readNumber(transfer, "过户费", "exec", (n) => (n > 0 ? "" : "必须大于 0"))
    if (execErrors.length + execMissing.length > beforeExec) focus.exec = true

    const lines: string[] = []
    if (basicErrors.length > 0) lines.push(`基础设置：${basicErrors.join("；")}`)
    if (ruleErrors.length > 0) lines.push(`买卖规则：${ruleErrors.join("；")}`)
    const fundParts: string[] = []
    if (fundMissing.length > 0) fundParts.push(`请填写：${fundMissing.join("、")}`)
    fundParts.push(...fundErrors)
    if (fundParts.length > 0) lines.push(`资金与仓位：${fundParts.join("；")}`)
    const execParts: string[] = []
    execParts.push(...execErrors)
    if (execMissing.length > 0) execParts.push(`请填写：${execMissing.join("、")}`)
    if (execParts.length > 0) lines.push(`撮合与费用：${execParts.join("；")}`)

    if (lines.length > 0) {
      return { errors: lines, focus }
    }

    const formValues: BacktestFormValues = {
      execution: execution as BacktestFormValues["execution"],
      initialCapital: cap,
      equityPct: eq,
      maxTranches: tranches,
      maxPositions: positions,
      maxHoldingDays: holdDays,
      maxPositionPct: maxPosPct,
      maxTotalPct: maxTotPct,
      completeness: complete,
      slippage: slip,
      commission: comm,
      minCommission: minComm,
      stamp: stampRate,
      transfer: transferRate,
      failedBoardStop,
      minBoardFills: boardFills,
    }
    const rules: BacktestRules = { entry: entryRules, add: addRules, reduce: reduceRules, clear: clearRules }
    return { config: buildBacktestConfig(formValues, rules), errors: [] }
  }

  const onCreate = async () => {
    if (!schema || creating) return
    const built = validateAndBuild()
    if (!built.config) {
      setFormError(built.errors.join("\n"))
      setFormLimit(null)
      if (built.focus?.rule) setActiveRule(built.focus.rule)
      if (built.focus?.funds) setFundsOpen(true)
      if (built.focus?.exec) setExecOpen(true)
      Taro.showModal({
        title: "回测配置检查",
        content: built.errors.join("；\n"),
        showCancel: false,
        confirmText: "知道了",
      })
      return
    }
    const strategyId = Number(strategyKey)
    setCreating(true)
    setFormError("")
    setFormLimit(null)
    try {
      const run = await createBacktest({
        strategy_id: strategyId,
        from: fromDate,
        to: toDate,
        config: built.config,
      })
      showErrorToast("回测已创建并开始执行")
      Taro.navigateTo({ url: `/pages/backtest-detail/index?id=${run.id}` })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        const limit = membershipLimitError(err)
        if (limit) {
          setFormError(limit.message)
          setFormLimit(limit)
        } else {
          setFormError(backtestError(err, "创建回测失败"))
        }
      }
    } finally {
      setCreating(false)
    }
  }

  return (
    <>
      {loading && !loaded ? <LoadingPanel title="正在读取回测配置" desc="加载策略、日期与条件字段" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="回测配置加载失败" desc={error} onRetry={() => void init()} /> : null}
      {loaded && strategies.length === 0 ? (
        <View className="gl-card">
          <View className="gl-state">
            <View className="gl-state-title">还没有交易策略</View>
            <View className="gl-state-desc">请先在「策略」页创建交易策略，再回来配置回测。</View>
            <View className="gl-state-action" onClick={() => Taro.reLaunch({ url: "/pages/metrics/index" })}>去策略页</View>
          </View>
        </View>
      ) : null}
      {loaded && strategies.length > 0 && dateOptions.length === 0 ? (
        <View className="gl-card">
          <View className="gl-state">
            <View className="gl-state-title">暂无历史行情数据</View>
            <View className="gl-state-desc">需要先采集历史日线数据后才能按日期创建回测，请稍后再试。</View>
          </View>
        </View>
      ) : null}
      {loaded && strategies.length > 0 && dateOptions.length > 0 && schema ? (
        <>
          <View className="gl-card tight">
            <View className="gl-section-head">
              <Text className="gl-section-title">回测配置</Text>
              <Text className="gl-section-note">完整参数 · 可见可改</Text>
            </View>
            <Text className="gl-caption">
              买卖规则、资金与仓位、撮合与费用均不预填默认配置，请按需逐项填写；开始回测前会检测未填项并给出提示。提交时全部按本页内容执行，不会在后台附加隐藏交易剧本。
            </Text>
          </View>

          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">基础设置</Text>
              <Text className="gl-section-note">策略 / 区间</Text>
            </View>
            <View className="gl-field">
              <Text className="gl-label">回测策略</Text>
              <SelectDropdown
                value={strategyKey}
                options={strategyOptions}
                onChange={onSelectStrategy}
                placeholder="选择一条策略"
                emptyText="暂无可用策略"
              />
              {!selectedStrategy ? <Text className="gl-foot-note">请选择一条策略；提交时使用该策略当前最新 IR，不会自动选择策略。</Text> : null}
            </View>
            <View className="gl-label gl-mt-16">回测区间</View>
            <View className="gl-recover-dates">
              <View>
                <Text className="gl-label">开始日期</Text>
                <DateSheetPicker
                  value={fromDate}
                  options={dateOptions}
                  onChange={(value) => { setFromDate(value); setFormError("") }}
                  placeholder="选择交易日"
                  title="回测开始日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
              <View>
                <Text className="gl-label">结束日期</Text>
                <DateSheetPicker
                  value={toDate}
                  options={dateOptions}
                  onChange={(value) => { setToDate(value); setFormError("") }}
                  placeholder="选择交易日"
                  title="回测结束日期"
                  emptyText="暂无可用历史交易日数据"
                />
              </View>
            </View>
            <View className="gl-foot-note">
              可用历史行情：{dateRange.earliest || "—"} 至 {dateRange.latest || "—"} · 共 {dateRange.total} 个交易日。回测需要区间内 T/T+1/T+2 交易日均有日线数据。
            </View>
            {([fromDate, toDate].some((d) => dateOptions.find((o) => o.date === d)?.warn)) ? (
              <View className="gl-foot-note" style={{ color: "var(--warn)" }}>所选日期行情覆盖较少，回测结果可能不准确。</View>
            ) : null}
          </View>

          <View className="gl-card gl-rules-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">买卖规则（交易剧本）</Text>
              <Text className="gl-section-note">全部动作可增删改</Text>
            </View>
            <Text className="gl-caption">
              逐条配置建仓、加仓、减仓、清仓触发条件；条件字段来自当前系统统一条件核心。未配置的动作不会执行。
            </Text>
            <View className="gl-segment full gl-rule-tabs">
              {ruleTabs.map((tab) => (
                <View
                  key={tab.kind}
                  className={`gl-segment-item ${activeRule === tab.kind ? "active" : ""}`}
                  onClick={() => setActiveRule(tab.kind)}
                >
                  {tab.label}
                </View>
              ))}
            </View>
            <View className="gl-rule-panel" key={activeRule}>
              {activeRule === "entry" ? (
                <TradeRuleEditor
                  schema={schema}
                  kind="entry"
                  title="建仓条件"
                  hideTitle
                  hint="按顺序命中即建仓；打板可用「触及涨停价」"
                  rules={entryRules}
                  onChange={(next) => { setEntryRules(next); setFormError("") }}
                  emptyText="空：不建仓（不会产生新持仓）"
                />
              ) : activeRule === "add" ? (
                <TradeRuleEditor
                  schema={schema}
                  kind="add"
                  title="加仓条件"
                  hideTitle
                  hint={`同票最多 ${maxTranches || "—"} 笔`}
                  rules={addRules}
                  onChange={(next) => { setAddRules(next); setFormError("") }}
                  emptyText="空：不加仓"
                />
              ) : activeRule === "reduce" ? (
                <TradeRuleEditor
                  schema={schema}
                  kind="reduce"
                  title="减仓条件"
                  hideTitle
                  hint="按条件卖出可卖份额的一定比例"
                  rules={reduceRules}
                  onChange={(next) => { setReduceRules(next); setFormError("") }}
                  emptyText="空：不做减仓"
                />
              ) : (
                <TradeRuleEditor
                  schema={schema}
                  kind="clear"
                  title="清仓条件"
                  hideTitle
                  hint="命中即清掉全部可卖份额"
                  rules={clearRules}
                  onChange={(next) => { setClearRules(next); setFormError("") }}
                  emptyText="空：不做清仓"
                  allowCloseOnly
                />
              )}
            </View>
            <View className="gl-foot-note">
              当前查看{activeRuleTab.label}规则，共 {activeRuleTab.count} 条；组内按顺序首条命中生效，组间顺序：建仓 → 加仓 → 减仓 → 清仓。跌停或停牌卖不出时顺延。
            </View>
          </View>

          <View className="gl-card">
            <View className="gl-collapse-head" onClick={() => setFundsOpen((v) => !v)}>
              <View className="gl-collapse-main">
                <Text className="gl-section-title">资金与仓位</Text>
                {!fundsOpen ? (
                  <Text className="gl-collapse-summary">{fundsSummary}</Text>
                ) : null}
              </View>
              <Text className="gl-collapse-toggle">{fundsOpen ? "收起 ▴" : "展开 ▾"}</Text>
            </View>
            {fundsOpen ? (
              <View className="gl-collapse-body">
                <View className="gl-bt-grid">
                  <View className="gl-field gl-bt-full">
                    <Text className="gl-label">初始资金（元）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={capital} onInput={(e) => { setCapital(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">每次买入权益比例（%）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={equityPct} onInput={(e) => { setEquityPct(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">同票最多买入（笔）</Text>
                    <Input className="gl-input gl-mono" type="number" value={maxTranches} onInput={(e) => { setMaxTranches(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">最大持仓数（只）</Text>
                    <Input className="gl-input gl-mono" type="number" value={maxPositions} onInput={(e) => { setMaxPositions(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">最长持有（交易日）</Text>
                    <Input className="gl-input gl-mono" type="number" value={maxHoldingDays} onInput={(e) => { setMaxHoldingDays(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">单票上限（%）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={maxPositionPct} onInput={(e) => { setMaxPositionPct(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">总仓上限（%）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={maxTotalPct} onInput={(e) => { setMaxTotalPct(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                </View>
                <View className="gl-check-row" onClick={() => { setFailedBoardStop((v) => !v); setFormError("") }}>
                  <View className={`gl-check-box ${failedBoardStop ? "checked" : ""}`}>{failedBoardStop ? "✓" : ""}</View>
                  <View className="gl-check-main">
                    <Text className="gl-check-title">日内打板熔断</Text>
                    <Text className="gl-check-desc">当日建仓/加仓的打板成交达到下方笔数后，若当日已成交打板股炸板，停止后续买入/建仓；减仓、清仓仍允许。</Text>
                  </View>
                </View>
                <View className="gl-inline-field">
                  <View className="gl-inline-field-main">
                    <Text className="gl-label">允许打板成交笔数</Text>
                    <Text className="gl-caption">{failedBoardStop ? "达到该笔数后启用日内打板熔断（1~99）。" : "1~99 的整数；开启日内打板熔断后按该笔数生效。"}</Text>
                  </View>
                  <View className="gl-inline-field-control">
                    <Input
                      className="gl-input gl-mono gl-compact-input"
                      type="number"
                      value={minBoardFills}
                      onInput={(e) => { setMinBoardFills(e.detail.value); setFormError("") }}
                     placeholder="请填写" placeholderClass="gl-placeholder" />
                    <Text className="gl-inline-unit">笔</Text>
                  </View>
                </View>
                <View className="gl-foot-note">
                  每次买入金额 = 成交时账户权益 × 每次买入权益比例（默认）；亦可为单条规则单独指定比例或固定金额。最小持有 1 个交易日（T+1 才能卖出）。
                </View>
              </View>
            ) : null}
          </View>

          <View className="gl-card">
            <View className="gl-collapse-head" onClick={() => setExecOpen((v) => !v)}>
              <View className="gl-collapse-main">
                <Text className="gl-section-title">撮合与费用</Text>
                {!execOpen ? (
                  <Text className="gl-collapse-summary">{execSummary}</Text>
                ) : null}
              </View>
              <Text className="gl-collapse-toggle">{execOpen ? "收起 ▴" : "展开 ▾"}</Text>
            </View>
            {execOpen ? (
              <View className="gl-collapse-body">
                <View className="gl-field">
                  <Text className="gl-label">撮合级别</Text>
                  <View className="gl-segment full">
                    {EXECUTIONS.map((item) => (
                      <View
                        key={item.key}
                        className={`gl-segment-item ${execution === item.key ? "active" : ""}`}
                        onClick={() => { setExecution(item.key); setFormError("") }}
                      >
                        {item.label}
                      </View>
                    ))}
                  </View>
                  <Text className="gl-foot-note">
                    自动：有分钟数据用分钟，否则日线；分钟：缺少分钟数据回退日线并标注；日线：只用日线路径。
                  </Text>
                </View>
                <View className="gl-field">
                  <Text className="gl-label">成交假设（打板）</Text>
                  <View className="gl-readonly-field">触及涨停价即成交（当前仅支持该模式）</View>
                  <Text className="gl-foot-note">触板且非一字/开盘涨停才成交；跌停或停牌卖不出顺延；未触及成交价不计成交。</Text>
                </View>
                <View className="gl-bt-grid">
                  <View className="gl-field">
                    <Text className="gl-label">完整度告警阈值（%）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={completeness} onInput={(e) => { setCompleteness(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">滑点（%）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={slippage} onInput={(e) => { setSlippage(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                </View>

                <View className="gl-divider" />
                <View className="gl-section-head">
                  <Text className="gl-section-title">交易费用</Text>
                  <Text className="gl-section-note">按成交金额比例/固定值</Text>
                </View>
                <View className="gl-bt-grid">
                  <View className="gl-field">
                    <Text className="gl-label">佣金率（%·双边）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={commission} onInput={(e) => { setCommission(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">最低佣金（元）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={minCommission} onInput={(e) => { setMinCommission(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">印花税（%·卖出）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={stamp} onInput={(e) => { setStamp(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                  <View className="gl-field">
                    <Text className="gl-label">过户费（%·双边）</Text>
                    <Input className="gl-input gl-mono" type="digit" value={transfer} onInput={(e) => { setTransfer(e.detail.value); setFormError("") }}  placeholder="请填写" placeholderClass="gl-placeholder" />
                  </View>
                </View>
                <View className="gl-foot-note">
                  费用字段为百分比数值（如佣金率 0.025 表示万分之 2.5）；按 100 股整手成交，最小持有 1 个交易日（T+1），并使用涨跌停池数据校验。完整度低于阈值会在结果中提示；这些参数不会由系统在后台静默替换。
                </View>
              </View>
            ) : null}
          </View>

          {formError ? <View className="gl-field-error">{formError}</View> : null}
          {formLimit ? (
            <View className="gl-limit-cta" onClick={() => Taro.navigateTo({ url: "/pages/membership/index" })}>
              查看会员权益与额度 →
            </View>
          ) : null}
          <View className="gl-mt-24">
            <Button className="gl-btn" loading={creating} disabled={creating} onClick={() => void onCreate()}>确认配置并开始回测</Button>
          </View>
          <View className="gl-foot-note" style={{ textAlign: "center" }}>
            回测为历史模拟，不会写入手动或自动策略指标。
          </View>
        </>
      ) : null}
    </>
  )
}

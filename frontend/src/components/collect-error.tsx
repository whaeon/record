// 采集错误的统一分类。原始错误码/文本由后端产生，这里只做展示层归一化：
// 一个中文类别 + 一句建议动作，原始文本始终可通过折叠区复制。
// 规则按「越具体越先」排列，避免 timeout 之类的宽泛词盖住更准确的原因。

export type ErrorTone = "destructive" | "amber" | "muted"

export type ErrorKind = {
  key: string
  label: string
  hint: string
  tone: ErrorTone
}

const KINDS = {
  datasource_down: {
    key: "datasource_down",
    label: "数据源服务不可用",
    hint: "检查 datasource 容器与网络；恢复后点「重试」即可补齐本轮。",
    tone: "destructive",
  },
  contract: {
    key: "contract",
    label: "数据集契约不可用",
    hint: "数据源服务 /contract 异常，本轮无法判断采集集合；恢复后会自动重跑。",
    tone: "destructive",
  },
  rate_limited: {
    key: "rate_limited",
    label: "上游限流",
    hint: "等退避结束再重试，连续重试会加重限流；已抓到的数据不会丢。",
    tone: "amber",
  },
  circuit_open: {
    key: "circuit_open",
    label: "数据源熔断冷却中",
    hint: "冷却结束后自动恢复，期间会走备用源；不用手工处理。",
    tone: "amber",
  },
  upstream_timeout: {
    key: "upstream_timeout",
    label: "上游超时",
    hint: "上游响应过慢；稍后重试，反复超时说明要换源或错峰。",
    tone: "destructive",
  },
  all_sources_failed: {
    key: "all_sources_failed",
    label: "全部数据源失败",
    hint: "展开回退链确认每个源各自的失败原因，再决定换源还是等上游恢复。",
    tone: "destructive",
  },
  selection: {
    key: "selection",
    label: "自动选股失败",
    hint: "数据已采集，失败发生在选股计算；检查策略参数与当日数据是否齐全。",
    tone: "destructive",
  },
  busy: {
    key: "busy",
    label: "已有采集在运行",
    hint: "等当前轮结束再操作，不要重复触发。",
    tone: "amber",
  },
  not_ready: {
    key: "not_ready",
    label: "该日尚未收盘",
    hint: "日线/涨跌停池只能在收盘后采集；系统会自动跳过未收盘的交易日。",
    tone: "amber",
  },
  out_of_range: {
    key: "out_of_range",
    label: "上游无该日数据",
    hint: "多为上游保留窗口限制（历史数据只留近一段时间），换更近的日期即可。",
    tone: "amber",
  },
  invalid: {
    key: "invalid",
    label: "参数不合法",
    hint: "检查日期区间、数据集名称与参数格式。",
    tone: "muted",
  },
  unknown: {
    key: "unknown",
    label: "采集失败",
    hint: "展开原始错误与回退链定位具体原因。",
    tone: "destructive",
  },
} satisfies Record<string, ErrorKind>

const RULES: Array<{ re: RegExp; kind: ErrorKind }> = [
  { re: /data source service unavailable|datasource_unavailable|datasource.*unreachable|connection refused|no such host/i, kind: KINDS.datasource_down },
  { re: /circuit[\s-]?open/i, kind: KINDS.circuit_open },
  { re: /rate[\s_-]?limit/i, kind: KINDS.rate_limited },
  { re: /all_sources_failed|all sources failed/i, kind: KINDS.all_sources_failed },
  { re: /contract/i, kind: KINDS.contract },
  { re: /scheduler_busy|scheduler is already running/i, kind: KINDS.busy },
  { re: /out_of_range|no rows for this date|upstream has no rows/i, kind: KINDS.out_of_range },
  { re: /selection:/i, kind: KINDS.selection },
  { re: /invalid_params|invalid (date|run id|params)/i, kind: KINDS.invalid },
  { re: /timeout|timed out|deadline exceeded/i, kind: KINDS.upstream_timeout },
  { re: /upstream_error|upstream error/i, kind: KINDS.unknown },
]

export function describeErrorText(text: string | undefined | null): ErrorKind | null {
  if (!text) return null
  for (const rule of RULES) {
    if (rule.re.test(text)) return rule.kind
  }
  return KINDS.unknown
}

export function toneClass(tone: ErrorTone): string {
  if (tone === "destructive") return "text-destructive"
  if (tone === "amber") return "text-amber-600 dark:text-amber-400"
  return "text-muted-foreground"
}

export function toneChipClass(tone: ErrorTone): string {
  if (tone === "destructive") return "bg-destructive/10 text-destructive"
  if (tone === "amber") return "bg-amber-500/10 text-amber-600 dark:text-amber-400"
  return "bg-muted text-muted-foreground"
}

// 一轮采集的总体错误摘要：优先取 run.error，其次取第一个失败步骤，
// 最后才看「跳过」步骤，避免把「上游无该日数据」误报成服务故障。
export function summarizeRunError(
  runError: string | undefined,
  steps: Array<{ status: string; error?: string; detail?: string }>
): { kind: ErrorKind; source: string } | null {
  const failed = steps.find((s) => s.status === "failed" && (s.error || s.detail))
  const skipped = steps.find((s) => s.status === "skipped" && (s.error || s.detail))
  const text = runError || failed?.error || failed?.detail || skipped?.error || skipped?.detail
  const kind = describeErrorText(text)
  if (!kind) return null
  return { kind, source: text ?? "" }
}

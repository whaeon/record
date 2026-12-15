// 数据集与字段的展示层元数据。仅用于中文可读化，不改变任何接口字段名。
// 所有展示数据集处统一为「中文功能名（英文标识）——一句话用途」。

export type DatasetMeta = {
  label: string
  purpose: string
}

export const DATASET_META: Record<string, DatasetMeta> = {
  securities: { label: "股票名单", purpose: "用于搜股票" },
  daily_bars: { label: "每日行情", purpose: "用于看开高低收" },
  minute_bars: { label: "分钟行情", purpose: "用于分钟级回看与回测" },
  limit_pool: { label: "涨跌停名单", purpose: "用于看当日涨停跌停" },
  limit_reason: { label: "涨跌停原因", purpose: "涨跌停原因（来自同花顺）" },
  free_float: { label: "自由流通", purpose: "用于算真实换手和盘子大小" },
  suspension: { label: "停复牌", purpose: "用于判断当日是否停牌" },
}

// 「中文功能名（英文标识）——一句话用途」。未知数据集回退为原始标识。
export function datasetLabel(name: string): string {
  const meta = DATASET_META[name]
  if (!meta) return name
  return `${meta.label}（${name}）——${meta.purpose}`
}

// 仅中文名，用于下拉等空间受限处。
export function datasetShortLabel(name: string): string {
  return DATASET_META[name]?.label ?? name
}

export function datasetPurpose(name: string): string {
  return DATASET_META[name]?.purpose ?? ""
}

// 字段中文名。date 按上下文区分：筛选器用「查询日期」，表格列用「数据日期」。
const FIELD_LABELS: Record<string, string> = {
  code: "股票代码",
  name: "股票名称",
  board: "板块",
  list_date: "上市日期",
  is_st: "是否ST",
  ts: "分钟时间",
  open: "开盘价",
  high: "最高价",
  low: "最低价",
  close: "收盘价",
  pre_close: "昨收价",
  pct_chg: "涨跌幅",
  volume: "成交量",
  amount: "成交额",
  turnover: "换手率",
  status: "状态",
  limit_price: "涨停价",
  pct: "涨跌幅",
  consecutive_count: "连板数",
  free_float_shares: "自由流通股本",
  free_float_mktcap: "自由流通市值",
  effective_date: "股本变更日",
  suspend_start: "停牌开始日",
  suspend_end: "停牌结束日",
  suspend_duration: "停牌时长",
  reason: "停牌原因",
  market: "交易市场",
  resume_date: "预计复牌日",
  schema_version: "数据版本",
  fetched_at: "最后更新时间",
}

// 数据源内部标识 -> 中文可读名。仅用于展示，未知源回退原始标识。
const SOURCE_LABELS: Record<string, string> = {
  akshare: "akshare",
  tencent_batch: "腾讯批量",
  sina_batch: "新浪批量",
  eastmoney_ff: "东财 F10",
  csv_free_float: "CSV 导入",
}

export function sourceLabel(source: string): string {
  if (!source) return source
  return SOURCE_LABELS[source] ?? source
}

export type FieldContext = "filter" | "table"

// 字段中文名；date 按上下文区分（筛选器「查询日期」/ 表格「数据日期」）。
export function fieldLabel(field: string, context: FieldContext = "table"): string {
  if (field === "date") {
    return context === "filter" ? "查询日期" : "数据日期"
  }
  return FIELD_LABELS[field] ?? field
}

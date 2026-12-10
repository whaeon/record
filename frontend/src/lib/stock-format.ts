// 个股行情的展示层格式化。接口只回原始数值，单位换算与千分位都在这里完成。
// 约定：涨跌幅 %、成交额 亿/万（元）、成交量 手、流通市值 亿/万（元）。

export function formatPrice(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  return value.toFixed(2)
}

export function formatPct(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  const sign = value > 0 ? "+" : ""
  return `${sign}${value.toFixed(2)}%`
}

// 涨跌方向：红涨绿跌（A 股习惯）。返回 tailwind 文本色类。
export function pctToneClass(value: number | null | undefined): string {
  if (value === null || value === undefined || value === 0) return "text-muted-foreground"
  return value > 0 ? "text-red-600 dark:text-red-400" : "text-green-600 dark:text-green-400"
}

// 成交额（元）→ 亿/万。
export function formatAmount(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  const abs = Math.abs(value)
  if (abs >= 1e8) return `${(value / 1e8).toFixed(2)}亿`
  if (abs >= 1e4) return `${(value / 1e4).toFixed(2)}万`
  return value.toFixed(0)
}

// 成交量（股）→ 手（1 手 = 100 股）。
export function formatVolumeLots(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  return `${(value / 100).toLocaleString(undefined, { maximumFractionDigits: 0 })}手`
}

// 流通市值（元）→ 亿/万。
export function formatMktcap(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  const abs = Math.abs(value)
  if (abs >= 1e8) return `${(value / 1e8).toFixed(2)}亿`
  if (abs >= 1e4) return `${(value / 1e4).toFixed(2)}万`
  return value.toFixed(0)
}

export function formatTurnover(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—"
  return `${value.toFixed(2)}%`
}

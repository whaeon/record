// 数据集、字段与诊断源名的展示元数据由 datasource 服务统一提供，
// 经 Go 代理 `/api/datasource/metadata` 读取；本模块只做一次性缓存与未知项兜底。
import { getDatasetMetadata, type DatasetMetadata } from "@/api/datasource"

let cache: DatasetMetadata = { datasets: {}, fields: {}, sources: {} }
let loadPromise: Promise<void> | null = null

export function loadDatasetMetadata(): Promise<void> {
  if (loadPromise) return loadPromise
  loadPromise = getDatasetMetadata()
    .then((meta) => {
      cache = meta
    })
    .catch(() => {
      // 元数据接口不可用时保留空缓存：界面回退显示原始标识，不阻塞业务页。
      loadPromise = null
    })
  return loadPromise
}

// 「中文功能名（英文标识）——一句话用途」。未知数据集回退为原始标识。
export function datasetLabel(name: string): string {
  const meta = cache.datasets[name]
  if (!meta) return name
  return `${meta.label}（${name}）——${meta.purpose}`
}

// 仅中文名，用于下拉等空间受限处。
export function datasetShortLabel(name: string): string {
  return cache.datasets[name]?.label ?? name
}

export function datasetPurpose(name: string): string {
  return cache.datasets[name]?.purpose ?? ""
}

// 数据源内部标识 -> 中文可读名。仅用于展示，未知源回退原始标识。
export function sourceLabel(source: string): string {
  if (!source) return source
  return cache.sources[source] ?? source
}

export type FieldContext = "filter" | "table"

// 字段中文名；date 按上下文区分（筛选器「查询日期」/ 表格「数据日期」）。
export function fieldLabel(field: string, context: FieldContext = "table"): string {
  if (field === "date") {
    return context === "filter" ? "查询日期" : cache.fields.date ?? "date"
  }
  return cache.fields[field] ?? field
}

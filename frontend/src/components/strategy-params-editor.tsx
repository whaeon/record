import type { StrategyParams } from "@/api/strategies"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

type NumericKey =
  | "amplitude_min"
  | "amplitude_max"
  | "high_over_preclose"
  | "free_float_mktcap_min"
  | "free_float_mktcap_max"
  | "max_consecutive"
  | "min_pct"
  | "max_price"

type BoolKey = "exclude_st" | "exclude_new" | "main_board_only" | "open_not_limit"

function toInput(value: number | null): string {
  return value === null || value === undefined ? "" : String(value)
}

function fromInput(raw: string): number | null {
  const t = raw.trim()
  if (t === "") return null
  const n = Number(t)
  return Number.isFinite(n) ? n : null
}

const NUMERIC_FIELDS: {
  key: NumericKey
  label: string
  placeholder: string
  step?: string
  suffix?: string
}[] = [
  { key: "amplitude_min", label: "振幅下限", placeholder: "不限", suffix: "%" },
  { key: "amplitude_max", label: "振幅上限", placeholder: "不限", suffix: "%" },
  { key: "high_over_preclose", label: "最高 > 昨收 ×", placeholder: "1.05", step: "0.01" },
  { key: "free_float_mktcap_min", label: "自由流通市值下限", placeholder: "不限", suffix: "亿" },
  { key: "free_float_mktcap_max", label: "自由流通市值上限", placeholder: "不限", suffix: "亿" },
  { key: "max_consecutive", label: "连板 <", placeholder: "3", step: "1" },
  { key: "min_pct", label: "涨幅 >", placeholder: "5", suffix: "%" },
  { key: "max_price", label: "股价上限", placeholder: "不限", suffix: "元" },
]

const BOOL_FIELDS: { key: BoolKey; label: string }[] = [
  { key: "exclude_st", label: "排除 ST" },
  { key: "exclude_new", label: "排除次新" },
  { key: "main_board_only", label: "仅主板" },
  { key: "open_not_limit", label: "开盘 ≠ 涨停" },
]

export function StrategyParamsEditor({
  value,
  onChange,
  idPrefix = "params",
}: {
  value: StrategyParams
  onChange: (next: StrategyParams) => void
  idPrefix?: string
}) {
  function setNumeric(key: NumericKey, raw: string) {
    onChange({ ...value, [key]: fromInput(raw) })
  }
  function setBool(key: BoolKey, checked: boolean) {
    onChange({ ...value, [key]: checked })
  }

  return (
    <div className="grid gap-3 rounded-lg border p-3">
      <p className="text-xs text-muted-foreground">
        可执行选股条件（人类说明仍保留在「策略内容」）。留空的数值表示不限制。
      </p>
      <div className="grid grid-cols-2 gap-2">
        {BOOL_FIELDS.map((f) => (
          <label key={f.key} className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 accent-primary"
              checked={value[f.key]}
              onChange={(e) => setBool(f.key, e.target.checked)}
            />
            {f.label}
          </label>
        ))}
      </div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {NUMERIC_FIELDS.map((f) => (
          <div key={f.key} className="grid gap-1">
            <Label htmlFor={`${idPrefix}-${f.key}`} className="text-xs text-muted-foreground">
              {f.label}
              {f.suffix ? `（${f.suffix}）` : ""}
            </Label>
            <Input
              id={`${idPrefix}-${f.key}`}
              type="number"
              inputMode="decimal"
              step={f.step}
              value={toInput(value[f.key])}
              placeholder={f.placeholder}
              onChange={(e) => setNumeric(f.key, e.target.value)}
              className="h-8"
            />
          </div>
        ))}
      </div>
    </div>
  )
}

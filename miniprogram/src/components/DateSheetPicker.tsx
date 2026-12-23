import { ScrollView, Text, View } from "@tarojs/components"
import { useState } from "react"

export interface DateOption {
  date: string
  hint?: string
  warn?: boolean
}

interface Props {
  value: string
  options: DateOption[]
  onChange: (value: string) => void
  placeholder?: string
  title?: string
  allowClear?: boolean
  clearLabel?: string
  emptyText?: string
  disabled?: boolean
  onOpenChange?: (open: boolean) => void
}

export function DateSheetPicker({
  value,
  options,
  onChange,
  placeholder = "选择日期",
  title = "选择交易日",
  allowClear = false,
  clearLabel = "不限",
  emptyText = "暂无可用历史交易日数据",
  disabled = false,
  onOpenChange,
}: Props) {
  const [open, setOpen] = useState(false)

  const setSheetOpen = (next: boolean) => {
    setOpen(next)
    onOpenChange?.(next)
  }

  const choose = (next: string) => {
    onChange(next)
    setSheetOpen(false)
  }

  return (
    <>
      <View
        className={`gl-date-pill gl-date-trigger-btn ${disabled ? "disabled" : ""}`}
        onClick={() => {
          if (!disabled) setSheetOpen(true)
        }}
      >
        <Text className={`gl-date-trigger-value ${value ? "" : "placeholder"}`}>{value || placeholder}</Text>
        <Text className="gl-date-trigger-caret">▾</Text>
      </View>

      {open ? (
        <View className="gl-mask" onClick={() => setSheetOpen(false)}>
          <View className="gl-sheet gl-date-sheet" onClick={(e) => e.stopPropagation()}>
            <View className="gl-sheet-handle" />
            <View className="gl-sheet-head">
              <View className="gl-sheet-head-main">
                <View className="gl-sheet-title">{title}</View>
                <View className="gl-sheet-sub">仅列出有历史行情数据的交易日</View>
              </View>
              <View className="gl-sheet-close" onClick={() => setSheetOpen(false)}>关闭</View>
            </View>

            {allowClear ? (
              <View className={`gl-date-option ${value === "" ? "selected" : ""}`} onClick={() => choose("")}>
                <Text className="gl-date-option-date">{clearLabel}</Text>
                {value === "" ? <Text className="gl-date-check">✓</Text> : null}
              </View>
            ) : null}

            <ScrollView scrollY className="gl-date-list">
              {options.length === 0 ? (
                <View className="gl-empty-line">{emptyText}</View>
              ) : (
                options.map((option) => (
                  <View
                    key={option.date}
                    className={`gl-date-option ${value === option.date ? "selected" : ""}`}
                    onClick={() => choose(option.date)}
                  >
                    <View className="gl-date-option-main">
                      <Text className="gl-date-option-date gl-mono">{option.date}</Text>
                      {option.hint ? <Text className="gl-date-option-hint">{option.hint}</Text> : null}
                    </View>
                    <View className="gl-row">
                      {option.warn ? (
                        <Text className="gl-badge warning">数据较少</Text>
                      ) : (
                        <Text className="gl-badge neutral">历史数据</Text>
                      )}
                      {value === option.date ? <Text className="gl-date-check">✓</Text> : null}
                    </View>
                  </View>
                ))
              )}
            </ScrollView>
          </View>
        </View>
      ) : null}
    </>
  )
}

import { ScrollView, Text, View } from "@tarojs/components"
import { useState } from "react"

export interface SelectOption {
  value: string
  label: string
}

interface Props {
  value: string
  options: SelectOption[]
  onChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
  className?: string
  triggerClassName?: string
  align?: "left" | "right"
  emptyText?: string
}

export function SelectDropdown({
  value,
  options,
  onChange,
  placeholder = "请选择",
  disabled = false,
  className = "",
  triggerClassName = "",
  align = "left",
  emptyText = "暂无可选项",
}: Props) {
  const [open, setOpen] = useState(false)
  const selected = options.find((opt) => opt.value === value) || null

  const choose = (next: string) => {
    onChange(next)
    setOpen(false)
  }

  const renderOptions = () => (
    <View className="gl-select-options">
      {options.map((opt) => {
        const active = opt.value === value
        return (
          <View
            key={opt.value}
            className={`gl-select-option ${active ? "active" : ""}`}
            onClick={() => choose(opt.value)}
          >
            <Text className="gl-select-option-text">{opt.label}</Text>
            {active ? <Text className="gl-select-check">✓</Text> : null}
          </View>
        )
      })}
    </View>
  )

  return (
    <View className={`gl-select-root ${open ? "open" : ""} ${className}`}>
      {open ? <View className="gl-select-backdrop" onClick={() => setOpen(false)} /> : null}
      <View
        className={`gl-select-trigger ${triggerClassName} ${disabled ? "disabled" : ""}`}
        onClick={() => {
          if (!disabled) setOpen((v) => !v)
        }}
      >
        <Text className={`gl-select-label ${selected ? "" : "placeholder"}`}>
          {selected ? selected.label : placeholder}
        </Text>
        <Text className="gl-select-caret">{open ? "▴" : "▾"}</Text>
      </View>
      {open ? (
        <View className={`gl-select-menu ${align === "right" ? "gl-select-menu-right" : ""}`}>
          {options.length === 0 ? (
            <View className="gl-select-empty">{emptyText}</View>
          ) : options.length > 6 ? (
            <ScrollView scrollY className="gl-select-scroll">
              {renderOptions()}
            </ScrollView>
          ) : renderOptions()}
        </View>
      ) : null}
    </View>
  )
}

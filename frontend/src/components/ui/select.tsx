import * as React from "react"
import { Select as SelectPrimitive } from "radix-ui"
import { Check, ChevronDown } from "lucide-react"
import { cn } from "cn"

export type SelectOption = {
  value: string
  label: React.ReactNode
  disabled?: boolean
}

const SIZES = {
  xs: "h-6 max-md:h-7 gap-1 rounded-md px-1.5 text-[11px] [&_svg]:size-3",
  sm: "h-7 max-md:h-8 gap-1.5 rounded-md px-2 text-xs [&_svg]:size-3.5",
  default: "h-8 max-md:h-9 gap-2 rounded-lg px-2.5 text-sm [&_svg]:size-3.5",
} as const

// Radix Select forbids an empty string item value; map it to a sentinel so
// call sites can keep using "" for "all/current".
const EMPTY = "__empty__"

// Select is the app-wide dropdown: same surface as inputs, custom chevron and
// a themed popup list instead of the browser-native menu.
export function Select({
  value,
  onChange,
  options,
  placeholder,
  valueLabel,
  size = "default",
  width = "full",
  className,
  disabled,
  id,
  "aria-label": ariaLabel,
}: {
  value: string
  onChange: (value: string) => void
  options: SelectOption[]
  placeholder?: string
  valueLabel?: React.ReactNode
  size?: keyof typeof SIZES
  width?: "full" | "auto"
  className?: string
  disabled?: boolean
  id?: string
  "aria-label"?: string
}) {
  const current = options.find((o) => o.value === value)
  const radixValue = value === "" ? EMPTY : value
  return (
    <SelectPrimitive.Root
      value={radixValue}
      onValueChange={(v) => onChange(v === EMPTY ? "" : v)}
      disabled={disabled}
    >
      <SelectPrimitive.Trigger
        id={id}
        aria-label={ariaLabel}
        className={cn(
          "flex min-w-0 items-center justify-between border border-input bg-[var(--ui-surface-subtle)] text-foreground shadow-none outline-none transition-colors",
          width === "full" ? "w-full" : "w-auto",
          "hover:bg-[var(--ui-surface-hover)] focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/30",
          "data-[state=open]:border-ring disabled:cursor-not-allowed disabled:opacity-60",
          SIZES[size],
          className
        )}
      >
        <span className={cn("min-w-0 truncate text-left", !current && "text-muted-foreground")}>
          {current ? (valueLabel ?? current.label) : (placeholder ?? "")}
        </span>
        <SelectPrimitive.Icon asChild>
          <ChevronDown className="shrink-0 text-muted-foreground" />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Content
          position="popper"
          sideOffset={4}
          className={cn(
            "z-50 max-h-72 min-w-[var(--radix-select-trigger-width)] overflow-hidden rounded-[var(--ui-radius)] border border-border bg-popover text-popover-foreground shadow-[var(--ui-shadow-md)] backdrop-blur-xl",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=open]:zoom-in-95"
          )}
        >
          <SelectPrimitive.Viewport className="max-h-72 overflow-y-auto p-1">
            {options.map((o) => (
              <SelectPrimitive.Item
                key={o.value}
                value={o.value === "" ? EMPTY : o.value}
                disabled={o.disabled}
                className={cn(
                  "relative flex cursor-pointer select-none items-center rounded-md py-1.5 pr-7 pl-2 text-sm outline-none",
                  "data-[highlighted]:bg-accent data-[highlighted]:text-accent-foreground",
                  "data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50"
                )}
              >
                <SelectPrimitive.ItemText>{o.label}</SelectPrimitive.ItemText>
                <SelectPrimitive.ItemIndicator className="absolute right-2">
                  <Check className="size-3.5" />
                </SelectPrimitive.ItemIndicator>
              </SelectPrimitive.Item>
            ))}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  )
}

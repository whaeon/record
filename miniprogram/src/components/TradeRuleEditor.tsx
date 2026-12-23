import { Input, Text, View } from "@tarojs/components"
import { useEffect, useState, type ReactNode } from "react"
import { SelectDropdown } from "./SelectDropdown"
import {
  OP_LABELS,
  fieldKind,
  fieldMetaOf,
  fieldsForTrade,
  type RuleDraft,
  type RuleKind,
} from "../utils/backtest"
import type { IRFieldMeta, IRSchema, TradeCondition, TradeSize } from "../types/api"

interface Props {
  schema: IRSchema
  kind: RuleKind
  title: string
  hint?: string
  rules: RuleDraft[]
  onChange: (rules: RuleDraft[]) => void
  emptyText?: string
  allowCloseOnly?: boolean
  hideTitle?: boolean
}

const LOGIC_OPTIONS = [
  { value: "and", label: "全部满足（且）" },
  { value: "or", label: "任一满足（或）" },
]
const BOOL_OPTIONS = [
  { value: "true", label: "是" },
  { value: "false", label: "否" },
]
const SIZE_OPTIONS = [
  { value: "default", label: "不单独指定（按每次权益比例）" },
  { value: "pct", label: "权益比例" },
  { value: "amount", label: "固定金额（元）" },
]
const AT_OPTIONS = [
  { value: "intraday", label: "盘中（按条件反解价格）" },
  { value: "open", label: "开盘" },
  { value: "close", label: "收盘" },
]

function NumberInput({
  value,
  onChange,
  className,
  allowNegative = false,
}: {
  value: number
  onChange: (value: number) => void
  className?: string
  allowNegative?: boolean
}) {
  const [draft, setDraft] = useState(Number.isFinite(value) ? String(value) : "")
  useEffect(() => {
    if (!Number.isFinite(value)) return
    const parsed = Number(draft)
    if (parsed !== value && draft !== "" && draft !== "-" && draft !== "." && draft !== "-.") {
      setDraft(String(value))
    }
  }, [value])
  return (
    <Input
      className={className || "gl-input gl-cond-input gl-mono"}
      type={allowNegative ? "text" : "digit"}
      value={draft}
      onInput={(e) => {
        const raw = e.detail.value
        setDraft(raw)
        if (raw.trim() === "" || raw === "-" || raw === "." || raw === "-.") {
          onChange(Number.NaN)
          return
        }
        const num = Number(raw)
        onChange(Number.isFinite(num) ? num : Number.NaN)
      }}
    />
  )
}

export function TradeRuleEditor({
  schema,
  kind,
  title,
  hint,
  rules,
  onChange,
  emptyText = "空：该动作不执行",
  allowCloseOnly = false,
  hideTitle = false,
}: Props) {
  const fieldOptions = fieldsForTrade(schema, allowCloseOnly)
  const boards = schema.boards || []
  const supportSize = kind === "entry" || kind === "add"

  const updateRule = (index: number, patch: Partial<RuleDraft>) => {
    onChange(rules.map((r, i) => (i === index ? { ...r, ...patch } : r)))
  }

  const moveRule = (index: number, delta: number) => {
    const target = index + delta
    if (target < 0 || target >= rules.length) return
    const next = rules.slice()
    const tmp = next[index]
    next[index] = next[target]
    next[target] = tmp
    onChange(next)
  }

  const addRule = () => {
    onChange([...rules, { logic: "and", conditions: [] }])
  }

  const addCondition = (ruleIndex: number) => {
    const cond: TradeCondition = { field: "", op: "", value: undefined }
    updateRule(ruleIndex, { conditions: [...(rules[ruleIndex]?.conditions || []), cond] })
  }

  const updateCondition = (ruleIndex: number, condIndex: number, patch: Partial<TradeCondition>) => {
    const rule = rules[ruleIndex]
    if (!rule) return
    updateRule(ruleIndex, {
      conditions: rule.conditions.map((c, i) => (i === condIndex ? { ...c, ...patch } : c)),
    })
  }

  const changeField = (ruleIndex: number, condIndex: number, fieldId: string) => {
    const meta = fieldMetaOf(schema, fieldId) || fieldOptions.find((f) => f.id === fieldId)
    if (!meta) return
    updateCondition(ruleIndex, condIndex, {
      field: meta.id,
      op: "",
      value: undefined,
      window: undefined,
      window2: undefined,
    })
  }

  const changeOp = (ruleIndex: number, condIndex: number, op: string) => {
    const rule = rules[ruleIndex]
    const cond = rule?.conditions[condIndex]
    if (!cond) return
    updateCondition(ruleIndex, condIndex, { op, value: undefined })
  }

  const renderValueControl = (meta: IRFieldMeta, cond: TradeCondition, ruleIndex: number, condIndex: number): ReactNode => {
    const kindValue = fieldKind(meta)
    if (kindValue === "bool") {
      return (
        <SelectDropdown
          value={typeof cond.value === "boolean" ? String(cond.value) : ""}
          options={BOOL_OPTIONS}
          onChange={(v) => updateCondition(ruleIndex, condIndex, { value: v === "true" })}
          placeholder="选择值"
          triggerClassName="gl-cond-pill gl-cond-pill-value"
          align="right"
        />
      )
    }
    if (kindValue === "board") {
      const current = cond.op === "in" && Array.isArray(cond.value) && cond.value.length > 0
        ? String(cond.value[0])
        : typeof cond.value === "string" ? cond.value : ""
      return (
        <SelectDropdown
          value={current}
          options={boards.map((b) => ({ value: b.value, label: b.label }))}
          onChange={(v) => updateCondition(ruleIndex, condIndex, { value: cond.op === "in" ? [v] : v })}
          placeholder="选择板块"
          triggerClassName="gl-cond-pill gl-cond-pill-value"
          align="right"
        />
      )
    }
    if (kindValue === "enum") {
      const options = meta.options || []
      const current = typeof cond.value === "string" && options.some((o) => o.value === cond.value) ? cond.value : ""
      return (
        <SelectDropdown
          value={current}
          options={options.map((o) => ({ value: o.value, label: o.label }))}
          onChange={(v) => updateCondition(ruleIndex, condIndex, { value: v })}
          placeholder="选择值"
          triggerClassName="gl-cond-pill gl-cond-pill-value"
          align="right"
        />
      )
    }
    if (cond.op === "between") {
      const arr = Array.isArray(cond.value) ? cond.value : []
      const low = typeof arr[0] === "number" && Number.isFinite(arr[0]) ? arr[0] : Number.NaN
      const high = typeof arr[1] === "number" && Number.isFinite(arr[1]) ? arr[1] : Number.NaN
      return (
        <View className="gl-cond-between">
          <NumberInput
            className="gl-input gl-cond-input gl-cond-between-input gl-mono"
            allowNegative
            value={low}
            onChange={(n) => updateCondition(ruleIndex, condIndex, { value: [n, high] })}
          />
          <Text className="gl-cond-between-sep">~</Text>
          <NumberInput
            className="gl-input gl-cond-input gl-cond-between-input gl-mono"
            allowNegative
            value={high}
            onChange={(n) => updateCondition(ruleIndex, condIndex, { value: [low, n] })}
          />
        </View>
      )
    }
    if (cond.op === "in") {
      const arr = Array.isArray(cond.value) ? cond.value : []
      return (
        <Input
          className="gl-input gl-cond-input gl-cond-in-input gl-mono"
          type="text"
          placeholder="逗号分隔"
          placeholderClass="gl-placeholder"
          value={arr.join(",")}
          onInput={(e) => {
            const nums = String(e.detail.value)
              .split(/[,，\s]+/)
              .map((s) => Number(s))
              .filter((n) => Number.isFinite(n))
            updateCondition(ruleIndex, condIndex, { value: nums })
          }}
        />
      )
    }
    return (
      <NumberInput
        className="gl-input gl-cond-input gl-cond-single-input gl-mono"
        allowNegative
        value={typeof cond.value === "number" ? cond.value : Number.NaN}
        onChange={(n) => updateCondition(ruleIndex, condIndex, { value: n })}
      />
    )
  }

  const renderCondition = (rule: RuleDraft, ruleIndex: number, cond: TradeCondition, condIndex: number) => {
    const meta = fieldMetaOf(schema, cond.field)
    const options = meta && !fieldOptions.some((f) => f.id === meta.id) ? [meta, ...fieldOptions] : fieldOptions
    const ops = meta?.ops || ["eq", "neq"]
    const win = (value: number, onChange: (n: number) => void, label: string) => (
      <View className="gl-cond-window-inline">
        <Text className="gl-cond-window-tag">{label}</Text>
        <NumberInput
          className="gl-input gl-cond-inline-input gl-mono"
          value={value}
          onChange={onChange}
        />
      </View>
    )
    return (
      <View className="gl-cond-card" key={`${ruleIndex}-${condIndex}-${cond.field}`}>
        <View className="gl-cond-line">
          {meta?.window2 ? win(typeof cond.window === "number" ? cond.window : Number.NaN, (n) => updateCondition(ruleIndex, condIndex, { window: n }), "短") : null}
          <View className="gl-cond-field-wrap">
            <SelectDropdown
              value={cond.field}
              options={options.map((f) => ({ value: f.id, label: f.label }))}
              onChange={(v) => changeField(ruleIndex, condIndex, v)}
              placeholder="选择字段"
              triggerClassName="gl-cond-pill gl-cond-pill-field"
            />
          </View>
          {meta?.window && !meta.window2 ? win(typeof cond.window === "number" ? cond.window : Number.NaN, (n) => updateCondition(ruleIndex, condIndex, { window: n }), "周") : null}
          {meta?.window2 ? win(typeof cond.window2 === "number" ? cond.window2 : Number.NaN, (n) => updateCondition(ruleIndex, condIndex, { window2: n }), "长") : null}
          <View className="gl-cond-op-wrap">
            <SelectDropdown
              value={cond.op}
              options={ops.map((op) => ({ value: op, label: OP_LABELS[op] || op }))}
              onChange={(v) => changeOp(ruleIndex, condIndex, v)}
              placeholder="操作符"
              triggerClassName="gl-cond-pill gl-cond-pill-op"
              align="right"
            />
          </View>
          <View className="gl-cond-value-wrap">
            {meta && cond.op ? renderValueControl(meta, cond, ruleIndex, condIndex) : null}
          </View>
          <View
            className="gl-cond-remove"
            onClick={() => updateRule(ruleIndex, { conditions: rule.conditions.filter((_, i) => i !== condIndex) })}
          >
            ×
          </View>
        </View>
      </View>
    )
  }

  const renderRuleExtra = (rule: RuleDraft, index: number) => {
    if (supportSize) {
      const sizeType = rule.size?.type || "default"
      return (
        <View className="gl-rule-extra">
          <Text className="gl-rule-extra-label">买入仓位</Text>
          <View className="gl-rule-extra-pick">
            <SelectDropdown
              value={sizeType}
              options={SIZE_OPTIONS}
              onChange={(v) => {
                if (v === "default") updateRule(index, { size: undefined })
                else updateRule(index, { size: { type: v as TradeSize["type"], value: Number.NaN } })
              }}
              triggerClassName="gl-cond-pill gl-rule-extra-pill"
            />
          </View>
          {rule.size ? (
            <NumberInput
              className="gl-input gl-cond-input gl-rule-extra-input gl-mono"
              value={rule.size.type === "pct"
                ? (Number.isFinite(rule.size.value) ? Math.round(rule.size.value * 100) : Number.NaN)
                : (Number.isFinite(rule.size.value) ? rule.size.value : Number.NaN)}
              onChange={(n) => updateRule(index, { size: { type: rule.size!.type, value: rule.size!.type === "pct" ? n / 100 : n } })}
            />
          ) : null}
          {rule.size ? <Text className="gl-rule-extra-unit">{rule.size.type === "pct" ? "%" : "元"}</Text> : null}
        </View>
      )
    }
    if (kind === "reduce") {
      return (
        <View className="gl-rule-extra">
          <Text className="gl-rule-extra-label">减仓比例</Text>
          <NumberInput
            className="gl-input gl-cond-input gl-rule-extra-input gl-mono"
            value={typeof rule.fraction === "number" && Number.isFinite(rule.fraction) ? Math.round(rule.fraction * 100) : Number.NaN}
            onChange={(n) => updateRule(index, { fraction: n / 100 })}
          />
          <Text className="gl-rule-extra-unit">%</Text>
        </View>
      )
    }
    if (kind === "clear") {
      return (
        <View className="gl-rule-extra">
          <Text className="gl-rule-extra-label">判断时点</Text>
          <View className="gl-rule-extra-pick">
            <SelectDropdown
              value={rule.at || ""}
              options={AT_OPTIONS}
              onChange={(v) => updateRule(index, { at: v as RuleDraft["at"] })}
              placeholder="选择时点"
              triggerClassName="gl-cond-pill gl-rule-extra-pill"
            />
          </View>
        </View>
      )
    }
    return null
  }

  return (
    <View className="gl-rule-group">
      <View className={`gl-rule-group-head ${hideTitle ? "no-title" : ""}`}>
        {hideTitle ? null : <Text className="gl-rule-group-title">{title}</Text>}
        {hint ? <Text className="gl-rule-group-hint">{hint}</Text> : null}
        <View className="gl-rule-group-add" onClick={addRule}>＋ 添加规则</View>
      </View>
      {rules.length === 0 ? (
        <View className="gl-rule-empty">{emptyText}</View>
      ) : (
        rules.map((rule, index) => (
          <View className="gl-rule-card" key={`${kind}-${index}`}>
            <View className="gl-rule-card-head">
              <Text className="gl-rule-card-title">规则 {index + 1}</Text>
              <View className="gl-rule-card-tools">
                <View className="gl-rule-logic-wrap">
                  <SelectDropdown
                    value={rule.logic}
                    options={LOGIC_OPTIONS}
                    onChange={(v) => updateRule(index, { logic: v === "or" ? "or" : "and" })}
                    triggerClassName="gl-cond-pill gl-cond-pill-logic"
                    align="right"
                  />
                </View>
                <View className={`gl-rule-tool ${index === 0 ? "disabled" : ""}`} onClick={() => moveRule(index, -1)}>↑</View>
                <View className={`gl-rule-tool ${index === rules.length - 1 ? "disabled" : ""}`} onClick={() => moveRule(index, 1)}>↓</View>
                <View className="gl-rule-tool danger" onClick={() => onChange(rules.filter((_, i) => i !== index))}>删除</View>
              </View>
            </View>
            <View className="gl-cond-list">
              {rule.conditions.length === 0 ? (
                <View className="gl-cond-empty">尚未添加触发条件</View>
              ) : (
                rule.conditions.map((cond, condIndex) => renderCondition(rule, index, cond, condIndex))
              )}
            </View>
            <View className="gl-rule-add-cond" onClick={() => addCondition(index)}>＋ 添加条件</View>
            {renderRuleExtra(rule, index)}
          </View>
        ))
      )}
    </View>
  )
}

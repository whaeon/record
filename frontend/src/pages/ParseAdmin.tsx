import { useCallback, useEffect, useMemo, useState } from "react"
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  BookMarked,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  FlaskConical,
  GraduationCap,
  Loader2,
  Plus,
  RefreshCw,
  Save,
  Search,
  ShieldCheck,
  Trash2,
  Wrench,
} from "lucide-react"
import { toast } from "sonner"
import {
  activateParseGrammar,
  createParseGrammar,
  deleteParseGrammar,
  getParseCorpus,
  getParseGrammar,
  getParseUnknownSamples,
  listParseGrammars,
  listParseUnknowns,
  publishParseGrammar,
  recheckParseUnknowns,
  setParseUnknownStatus,
  testParseGrammar,
  updateParseGrammar,
  validateParseGrammar,
  type GrammarDefinition,
  type GrammarEmit,
  type GrammarPatternToken,
  type GrammarSummary,
  type GrammarTemplate,
  type GrammarValidation,
  type GrammarVersion,
  type ParseClause,
  type ParseCorpus,
  type ParseRecheckResult,
  type ParseTestResponse,
  type ParseTestResult,
  type ParseUnknownItem,
  type ParseUnknownSamples,
} from "@/api/parseAdmin"
import { getMarketOverview } from "@/api/market"
import { previewSelection, type PreviewResult, type StrategyCondition } from "@/api/strategies"
import { DatePicker } from "@/components/date-picker"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ParseConfigExample, ParseGuideTour, type ParseGuideStep } from "@/components/parse-guide-tour"
import { SELECTION_OP_LABELS } from "@/lib/condition-meta"
import { conditionText } from "@/lib/strategy-ir"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { errorMessage, toastApiError } from "@/lib/notify"
import { useIRSchema } from "@/hooks/use-ir-schema"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { Select, type SelectOption } from "@/components/ui/select"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { cn } from "cn"

type TabKey = "unknowns" | "grammars" | "test" | "regression"

type RegressionChange = {
  text: string
  baselineWarnings: string[]
  draftWarnings: string[]
  baselineConditions: number
  draftConditions: number
}

type RegressionReport = {
  total: number
  recognizedClauses: number
  unrecognizedClauses: number
  changed: number
  newRecognized: string[]
  stillUnknown: string[]
  behaviorChanges: RegressionChange[]
}

type RegressionSources = {
  strategies: number
  revisions: number
  unknownSamples: number
  totalTexts: number
}

type DiffSummary = {
  aliases: { added: number; removed: number; changed: number }
  synonyms: { added: number; removed: number; changed: number }
  templates: { added: string[]; removed: string[]; changed: string[] }
  topLevel: string[]
}

const PARSE_GUIDE_SEEN_KEY = "parse.guide.seen.v1"

const FIRST_BOARD_TEMPLATE_JSON = `{
  "id": "shouban_first_board",
  "category": "连板与振幅",
  "priority": 100,
  "enabled": true,
  "pattern": [{ "kind": "literal", "text": "首板" }],
  "emit": [{ "field": "consecutive_count", "op": "eq", "value": 1 }],
  "examples": ["首板", "首板，非ST，股价低于25"]
}`

const TABS: Array<{ key: TabKey; label: string; icon: typeof BookMarked }> = [
  { key: "unknowns", label: "未识别工作台", icon: AlertTriangle },
  { key: "grammars", label: "语法版本与编辑", icon: BookMarked },
  { key: "test", label: "测试与命中预览", icon: FlaskConical },
  { key: "regression", label: "批量回归", icon: ShieldCheck },
]

const GRAMMAR_STATUS_META: Record<string, { label: string; className: string }> = {
  draft: { label: "草稿", className: "bg-info/10 text-info" },
  active: { label: "生效中", className: "bg-success/10 text-success" },
  archived: { label: "已归档", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
}

const UNKNOWN_STATUS_META: Record<string, { label: string; className: string }> = {
  open: { label: "待处理", className: "bg-warning/10 text-warning" },
  resolved: { label: "已解决", className: "bg-success/10 text-success" },
  ignored: { label: "已忽略", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
}

function cloneDefinition(def: GrammarDefinition): GrammarDefinition {
  return JSON.parse(JSON.stringify(def)) as GrammarDefinition
}

function formatTime(iso: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString("zh-CN", { hour12: false })
}

function stripWarning(w: string): string {
  return w.replace(/^未识别[：:]\s*/, "")
}

function stableStringify(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(stableStringify).join(",")}]`
  if (value && typeof value === "object") {
    const obj = value as Record<string, unknown>
    return `{${Object.keys(obj)
      .sort()
      .map((k) => `${JSON.stringify(k)}:${stableStringify(obj[k])}`)
      .join(",")}}`
  }
  return JSON.stringify(value)
}

function diffDefinitions(base: GrammarDefinition | undefined, next: GrammarDefinition | undefined): DiffSummary | null {
  if (!base || !next) return null
  const diffAlias = { added: 0, removed: 0, changed: 0 }
  const baseAliases = new Map((base.aliases ?? []).map((a) => [a.phrase, a.target]))
  const nextAliases = new Map((next.aliases ?? []).map((a) => [a.phrase, a.target]))
  for (const [phrase, target] of nextAliases) {
    if (!baseAliases.has(phrase)) diffAlias.added += 1
    else if (baseAliases.get(phrase) !== target) diffAlias.changed += 1
  }
  for (const phrase of baseAliases.keys()) {
    if (!nextAliases.has(phrase)) diffAlias.removed += 1
  }
  const diffSyn = { added: 0, removed: 0, changed: 0 }
  const baseSyns = new Map((base.synonyms ?? []).map((s) => [s.from, s.to]))
  const nextSyns = new Map((next.synonyms ?? []).map((s) => [s.from, s.to]))
  for (const [from, to] of nextSyns) {
    if (!baseSyns.has(from)) diffSyn.added += 1
    else if (baseSyns.get(from) !== to) diffSyn.changed += 1
  }
  for (const from of baseSyns.keys()) {
    if (!nextSyns.has(from)) diffSyn.removed += 1
  }
  const diffTpl: DiffSummary["templates"] = { added: [], removed: [], changed: [] }
  const baseTpl = new Map((base.templates ?? []).map((t) => [t.id, stableStringify(t)]))
  const nextTpl = new Map((next.templates ?? []).map((t) => [t.id, stableStringify(t)]))
  for (const [id, json] of nextTpl) {
    if (!baseTpl.has(id)) diffTpl.added.push(id)
    else if (baseTpl.get(id) !== json) diffTpl.changed.push(id)
  }
  for (const id of baseTpl.keys()) {
    if (!nextTpl.has(id)) diffTpl.removed.push(id)
  }
  const ignored = new Set(["aliases", "synonyms", "templates"])
  const topKeys = new Set([...Object.keys(base), ...Object.keys(next)])
  const topLevel = [...topKeys].filter((k) => !ignored.has(k) && stableStringify((base as Record<string, unknown>)[k]) !== stableStringify((next as Record<string, unknown>)[k]))
  return { aliases: diffAlias, synonyms: diffSyn, templates: diffTpl, topLevel }
}

function diffText(diff: DiffSummary | null): string {
  if (!diff) return "尚未加载版本定义"
  const parts: string[] = []
  const total = (d: { added: number; removed: number; changed: number }) => d.added + d.removed + d.changed
  if (total(diff.aliases) > 0) parts.push(`别名 +${diff.aliases.added}/-${diff.aliases.removed}/~${diff.aliases.changed}`)
  if (total(diff.synonyms) > 0) parts.push(`同义词 +${diff.synonyms.added}/-${diff.synonyms.removed}/~${diff.synonyms.changed}`)
  if (diff.templates.added.length > 0) parts.push(`模板新增 ${diff.templates.added.join("、")}`)
  if (diff.templates.removed.length > 0) parts.push(`模板删除 ${diff.templates.removed.join("、")}`)
  if (diff.templates.changed.length > 0) parts.push(`模板修改 ${diff.templates.changed.join("、")}`)
  if (diff.topLevel.length > 0) parts.push(`其他字段 ${diff.topLevel.join("、")}`)
  return parts.length > 0 ? parts.join("；") : "与 active 版本一致"
}

function buildRegressionReport(resp: ParseTestResponse): RegressionReport {
  const newRecognized = new Set<string>()
  const stillUnknown = new Set<string>()
  const behaviorChanges: RegressionChange[] = []
  for (const r of resp.results) {
    const draftWarnings = (r.warnings ?? []).map(stripWarning)
    const baselineWarnings = (r.baseline?.warnings ?? []).map(stripWarning)
    const draftSet = new Set(draftWarnings)
    for (const w of baselineWarnings) {
      if (!draftSet.has(w)) newRecognized.add(w)
    }
    for (const w of draftWarnings) stillUnknown.add(w)
    if (
      r.baseline &&
      (stableStringify(r.ir) !== stableStringify(r.baseline.ir) ||
        stableStringify(r.warnings) !== stableStringify(r.baseline.warnings))
    ) {
      behaviorChanges.push({
        text: r.text,
        baselineWarnings,
        draftWarnings,
        baselineConditions: r.baseline.ir?.conditions?.length ?? 0,
        draftConditions: r.ir?.conditions?.length ?? 0,
      })
    }
  }
  return {
    total: resp.results.length,
    recognizedClauses: resp.summary.recognized_clauses,
    unrecognizedClauses: resp.summary.unrecognized_clauses,
    changed: resp.summary.changed,
    newRecognized: [...newRecognized].sort(),
    stillUnknown: [...stillUnknown].sort(),
    behaviorChanges,
  }
}

function optionsWith(options: SelectOption[], current: string): SelectOption[] {
  if (current && !options.some((o) => o.value === current)) {
    return [{ value: current, label: `${current}（未在 schema 中）` }, ...options]
  }
  return options
}

function Blank() {
  return <span className="text-muted-foreground">—</span>
}

function StatusBadge({ type, status }: { type: "grammar" | "unknown"; status: string }) {
  const meta = (type === "grammar" ? GRAMMAR_STATUS_META : UNKNOWN_STATUS_META)[status] ?? {
    label: status,
    className: "bg-[var(--ui-surface-subtle)] text-muted-foreground",
  }
  return (
    <span className={cn("inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium", meta.className)}>
      {meta.label}
    </span>
  )
}

function RegressionReportView({
  report,
  sources,
}: {
  report: RegressionReport
  sources?: RegressionSources | null
}) {
  return (
    <div className="space-y-3 text-sm">
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        <div className="rounded-[14px] border border-border bg-[var(--ui-surface-subtle)] px-3 py-2">
          <div className="text-[11px] text-muted-foreground">回归文本</div>
          <div className="font-heading text-lg tabular-nums">{report.total}</div>
        </div>
        <div className="rounded-[14px] border border-border bg-success/5 px-3 py-2">
          <div className="text-[11px] text-muted-foreground">新识别片段</div>
          <div className="font-heading text-lg tabular-nums text-success">{report.newRecognized.length}</div>
        </div>
        <div className="rounded-[14px] border border-border bg-warning/5 px-3 py-2">
          <div className="text-[11px] text-muted-foreground">仍未知片段</div>
          <div className="font-heading text-lg tabular-nums text-warning">{report.stillUnknown.length}</div>
        </div>
        <div className="rounded-[14px] border border-border bg-info/5 px-3 py-2">
          <div className="text-[11px] text-muted-foreground">行为变化</div>
          <div className="font-heading text-lg tabular-nums text-info">{report.behaviorChanges.length}</div>
        </div>
      </div>
      <div className="text-xs text-muted-foreground">
        识别句数 {report.recognizedClauses} ｜ 未识别句数 {report.unrecognizedClauses} ｜ 变化文本 {report.changed}
        {sources ? ` ｜ 语料：策略 ${sources.strategies} 条、历史修订 ${sources.revisions} 条、未识别样本 ${sources.unknownSamples} 条，去重后 ${sources.totalTexts} 条` : ""}
      </div>
      <div className="grid gap-2">
        <div>
          <div className="mb-1 text-xs font-medium">新识别片段</div>
          {report.newRecognized.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {report.newRecognized.map((f) => (
                <span key={f} className="rounded border border-success/30 bg-success/10 px-1.5 py-0.5 text-[11px]">
                  {f}
                </span>
              ))}
            </div>
          ) : (
            <Blank />
          )}
        </div>
        <div>
          <div className="mb-1 text-xs font-medium">仍未知片段</div>
          {report.stillUnknown.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {report.stillUnknown.map((f) => (
                <span key={f} className="rounded border border-warning/30 bg-warning/10 px-1.5 py-0.5 text-[11px]">
                  {f}
                </span>
              ))}
            </div>
          ) : (
            <Blank />
          )}
        </div>
        <div>
          <div className="mb-1 text-xs font-medium">行为变化文本</div>
          {report.behaviorChanges.length > 0 ? (
            <div className="max-h-48 space-y-1 overflow-y-auto rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2">
              {report.behaviorChanges.map((c, i) => (
                <div key={`${c.text}-${i}`} className="rounded border border-border bg-[var(--ui-surface-subtle)] px-2 py-1.5 text-xs">
                  <div className="wrap-anywhere">{c.text}</div>
                  <div className="mt-1 text-[11px] text-muted-foreground">
                    条件数 {c.baselineConditions} → {c.draftConditions}
                    {c.baselineWarnings.length !== c.draftWarnings.length
                      ? `；未识别 ${c.baselineWarnings.length} → ${c.draftWarnings.length}`
                      : ""}
                    {c.draftWarnings.length > 0 ? `；未识别：${c.draftWarnings.join("、")}` : ""}
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <Blank />
          )}
        </div>
      </div>
    </div>
  )
}

function LiteralTokenEditor({
  token,
  disabled,
  onChange,
}: {
  token: GrammarPatternToken
  disabled: boolean
  onChange: (next: GrammarPatternToken) => void
}) {
  const display = Array.isArray(token.values)
    ? (token.values as unknown[]).map(String).join(" | ")
    : typeof token.text === "string"
      ? token.text
      : ""
  return (
    <Input
      value={display}
      disabled={disabled}
      placeholder="固定文本；多个词用 | 分隔"
      onChange={(e) => {
        const raw = e.target.value
        const next: GrammarPatternToken = { ...token }
        delete next.values
        delete next.text
        if (raw.includes("|")) {
          next.values = raw
            .split("|")
            .map((s) => s.trim())
            .filter(Boolean)
        } else {
          next.text = raw
        }
        onChange(next)
      }}
    />
  )
}

function TemplateEditor({
  template,
  readOnly,
  schema,
  operatorOptions,
  onChange,
}: {
  template: GrammarTemplate
  readOnly: boolean
  schema: ReturnType<typeof useIRSchema>["schema"]
  operatorOptions: string[]
  onChange: (next: GrammarTemplate) => void
}) {
  const fieldOptions = useMemo<SelectOption[]>(
    () =>
      (schema?.fields ?? []).map((f) => ({
        value: f.id,
        label: `${f.label}（${f.id}）`,
      })),
    [schema]
  )
  const opLabel = (op: string) => SELECTION_OP_LABELS[op] ? `${SELECTION_OP_LABELS[op]}（${op}）` : op
  const opOptions = useMemo<SelectOption[]>(
    () => operatorOptions.map((op) => ({ value: op, label: opLabel(op) })),
    [operatorOptions]
  )
  const captureNames = useMemo(
    () =>
      (template.pattern ?? [])
        .filter((t) => t.kind === "capture" || t.kind === "op")
        .map((t) => String(t.kind === "op" ? t.capture ?? "op" : t.name ?? ""))
        .filter(Boolean),
    [template.pattern]
  )

  function patch(partial: Partial<GrammarTemplate>) {
    onChange({ ...template, ...partial })
  }
  function patchToken(index: number, token: GrammarPatternToken) {
    const next = [...(template.pattern ?? [])]
    next[index] = token
    patch({ pattern: next })
  }
  function changeTokenKind(index: number, kind: string) {
    const old = template.pattern?.[index] ?? { kind: "" }
    const next: GrammarPatternToken = { kind }
    if (old.optional) next.optional = true
    if (kind === "literal") next.text = ""
    if (kind === "field") next.field = schema?.fields[0]?.id ?? ""
    if (kind === "capture") {
      next.name = "value"
      next.type = "number"
    }
    if (kind === "op") {
      next.capture = "op"
      next.ops = ["gt"]
    }
    patchToken(index, next)
  }
  function addToken() {
    patch({ pattern: [...(template.pattern ?? []), { kind: "literal", text: "" }] })
  }
  function removeToken(index: number) {
    patch({ pattern: (template.pattern ?? []).filter((_, i) => i !== index) })
  }
  function moveToken(index: number, delta: number) {
    const next = [...(template.pattern ?? [])]
    const target = index + delta
    if (target < 0 || target >= next.length) return
    ;[next[index], next[target]] = [next[target], next[index]]
    patch({ pattern: next })
  }

  function patchEmit(index: number, emit: GrammarEmit) {
    const next = [...(template.emit ?? [])]
    next[index] = emit
    patch({ emit: next })
  }
  function removeEmit(index: number) {
    patch({ emit: (template.emit ?? []).filter((_, i) => i !== index) })
  }
  function addEmit() {
    patch({
      emit: [
        ...(template.emit ?? []),
        { field: schema?.fields[0]?.id ?? "", op: "gt", value: 0 },
      ],
    })
  }

  const examplesText = (template.examples ?? []).join("\n")
  return (
    <div className="space-y-3">
      <div className="grid gap-2 md:grid-cols-4" data-guide="template-meta">
        <div className="grid gap-1">
          <label className="text-xs text-muted-foreground">模板 ID</label>
          <Input
            value={template.id}
            disabled={readOnly}
            onChange={(e) => patch({ id: e.target.value })}
            placeholder="唯一模板 ID"
          />
        </div>
        <div className="grid gap-1">
          <label className="text-xs text-muted-foreground">分类</label>
          <Input
            value={template.category ?? ""}
            disabled={readOnly}
            onChange={(e) => patch({ category: e.target.value })}
          />
        </div>
        <div className="grid gap-1">
          <label className="text-xs text-muted-foreground">优先级（大者先匹配）</label>
          <Input
            type="number"
            value={template.priority ?? 100}
            disabled={readOnly}
            onChange={(e) => patch({ priority: Number(e.target.value) || 0 })}
          />
        </div>
        <div className="flex items-end gap-2 pb-1">
          <label className="inline-flex items-center gap-1.5 text-xs">
            <input
              type="checkbox"
              checked={template.enabled !== false}
              disabled={readOnly}
              onChange={(e) => patch({ enabled: e.target.checked })}
            />
            启用
          </label>
        </div>
      </div>
      <div className="grid gap-1">
        <label className="text-xs text-muted-foreground">示例（每行一条，用于文档/测试参考）</label>
        <Textarea
          value={examplesText}
          disabled={readOnly}
          rows={3}
          onChange={(e) =>
            patch({
              examples: e.target.value
                .split("\n")
                .map((s) => s.trim())
                .filter(Boolean),
            })
          }
        />
      </div>

      <div className="rounded-[16px] border border-border" data-guide="template-pattern">
        <div className="flex items-center justify-between gap-2 border-b bg-[var(--ui-surface-subtle)] px-3 py-2">
          <div>
            <span className="text-xs font-medium">句式槽位（pattern）</span>
            <p className="text-[11px] font-normal text-muted-foreground">
              从左到右依次匹配：literal 固定词/词集合、field 字段别名、gap 可选字符间隔、capture 数值/文本捕获、op 操作符词、exclude 排除词；可选表示该槽位可省略。
            </p>
          </div>
          {!readOnly ? (
            <Button type="button" variant="outline" size="xs" onClick={addToken}>
              <Plus /> 添加槽位
            </Button>
          ) : null}
        </div>
        <div className="space-y-2 p-3">
          {(template.pattern ?? []).length === 0 ? (
            <p className="text-xs text-muted-foreground">暂无槽位。</p>
          ) : null}
          {(template.pattern ?? []).map((token, index) => (
            <div key={index} className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="w-9 shrink-0 text-[11px] text-muted-foreground">#{index + 1}</span>
                <Select
                  value={token.kind}
                  disabled={readOnly}
                  size="sm"
                  width="auto"
                  className="min-w-[6.5rem]"
                  aria-label="槽位类型"
                  options={[
                    { value: "literal", label: "固定词 literal" },
                    { value: "field", label: "字段别名 field" },
                    { value: "gap", label: "间隔 gap" },
                    { value: "capture", label: "捕获 capture" },
                    { value: "op", label: "操作符 op" },
                    { value: "exclude", label: "排除词 exclude" },
                  ]}
                  onChange={(v) => changeTokenKind(index, v)}
                />
                <label className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                  <input
                    type="checkbox"
                    checked={Boolean(token.optional)}
                    disabled={readOnly || token.kind === "gap"}
                    onChange={(e) => {
                      const next = { ...token }
                      if (e.target.checked) next.optional = true
                      else delete next.optional
                      patchToken(index, next)
                    }}
                  />
                  可选
                </label>
                <div className="flex-1" />
                {!readOnly ? (
                  <>
                    <Button type="button" variant="ghost" size="icon-xs" disabled={index === 0} onClick={() => moveToken(index, -1)} aria-label="上移槽位">
                      <ArrowUp />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-xs" disabled={index === (template.pattern?.length ?? 1) - 1} onClick={() => moveToken(index, 1)} aria-label="下移槽位">
                      <ArrowDown />
                    </Button>
                    <Button type="button" variant="ghost" size="icon-xs" onClick={() => removeToken(index)} aria-label="删除槽位">
                      <Trash2 />
                    </Button>
                  </>
                ) : null}
              </div>
              <div className="mt-2 grid gap-2">
                {token.kind === "literal" ? (
                  <LiteralTokenEditor token={token} disabled={readOnly} onChange={(next) => patchToken(index, next)} />
                ) : null}
                {token.kind === "field" ? (
                  <Select
                    value={String(token.field ?? "")}
                    disabled={readOnly}
                    size="sm"
                    aria-label="字段"
                    options={optionsWith(fieldOptions, String(token.field ?? ""))}
                    onChange={(v) => patchToken(index, { ...token, field: v })}
                  />
                ) : null}
                {token.kind === "gap" ? (
                  <div className="flex flex-wrap items-center gap-2 text-xs">
                    <label className="inline-flex items-center gap-1">
                      最少
                      <Input
                        type="number"
                        min={0}
                        className="h-7 w-20"
                        disabled={readOnly}
                        value={typeof token.min === "number" ? token.min : ""}
                        onChange={(e) => {
                          const next = { ...token }
                          if (e.target.value === "") delete next.min
                          else next.min = Number(e.target.value)
                          patchToken(index, next)
                        }}
                      />
                    </label>
                    <label className="inline-flex items-center gap-1">
                      最多
                      <Input
                        type="number"
                        min={0}
                        className="h-7 w-20"
                        disabled={readOnly}
                        value={typeof token.max === "number" ? token.max : ""}
                        placeholder="不限"
                        onChange={(e) => {
                          const next = { ...token }
                          if (e.target.value === "") delete next.max
                          else next.max = Number(e.target.value)
                          patchToken(index, next)
                        }}
                      />
                    </label>
                    <label className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                      <input
                        type="checkbox"
                        checked={Boolean(token.non_digits)}
                        disabled={readOnly}
                        onChange={(e) => {
                          const next = { ...token }
                          if (e.target.checked) next.non_digits = true
                          else delete next.non_digits
                          patchToken(index, next)
                        }}
                      />
                      不匹配数字
                    </label>
                  </div>
                ) : null}
                {token.kind === "capture" ? (
                  <div className="flex flex-wrap items-center gap-2">
                    <Input
                      className="h-7 w-36"
                      disabled={readOnly}
                      value={String(token.name ?? "")}
                      placeholder="捕获名"
                      onChange={(e) => patchToken(index, { ...token, name: e.target.value })}
                    />
                    <Select
                      value={String(token.type ?? "number")}
                      disabled={readOnly}
                      size="sm"
                      width="auto"
                      className="w-32"
                      aria-label="捕获类型"
                      options={[
                        { value: "number", label: "数值 number" },
                        { value: "int", label: "整数 int" },
                        { value: "period", label: "均线周期 period" },
                        { value: "text", label: "文本 text" },
                      ]}
                      onChange={(v) => patchToken(index, { ...token, type: v })}
                    />
                    {String(token.type) === "text" ? (
                      <Input
                        className="h-7 min-w-48 flex-1"
                        disabled={readOnly}
                        value={Array.isArray(token.values) ? (token.values as unknown[]).map(String).join(" | ") : ""}
                        placeholder="可选：允许的词，用 | 分隔"
                        onChange={(e) => {
                          const next = { ...token }
                          const vals = e.target.value
                            .split("|")
                            .map((s) => s.trim())
                            .filter(Boolean)
                          if (vals.length > 0) next.values = vals
                          else delete next.values
                          patchToken(index, next)
                        }}
                      />
                    ) : null}
                  </div>
                ) : null}
                {token.kind === "op" ? (
                  <div className="space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs text-muted-foreground">捕获名</span>
                      <Input
                        className="h-7 w-28"
                        disabled={readOnly}
                        value={String(token.capture ?? "op")}
                        onChange={(e) => patchToken(index, { ...token, capture: e.target.value })}
                      />
                    </div>
                    <div className="flex flex-wrap gap-2">
                      {opOptions.map((o) => {
                        const ops = Array.isArray(token.ops) ? (token.ops as string[]) : []
                        const checked = ops.includes(o.value)
                        return (
                          <label key={o.value} className="inline-flex items-center gap-1 rounded-[10px] border border-border bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px]">
                            <input
                              type="checkbox"
                              checked={checked}
                              disabled={readOnly}
                              onChange={(e) => {
                                const nextOps = e.target.checked
                                  ? [...ops, o.value]
                                  : ops.filter((x) => x !== o.value)
                                patchToken(index, { ...token, ops: nextOps })
                              }}
                            />
                            {o.label}
                          </label>
                        )
                      })}
                    </div>
                  </div>
                ) : null}
                {token.kind === "exclude" ? (
                  <p className="text-[11px] text-muted-foreground">匹配语法顶层 exclude_words 中的任一排除词。</p>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      </div>

      <div className="rounded-[16px] border border-border" data-guide="template-emit">
        <div className="flex items-center justify-between gap-2 border-b bg-[var(--ui-surface-subtle)] px-3 py-2">
          <div>
            <span className="text-xs font-medium">条件映射（emit）</span>
            <p className="text-[11px] font-normal text-muted-foreground">
              把 pattern 捕获到的值输出成统一条件：字段来自主应用条件 schema；操作符可固定或选捕获名，也可按文本中命中词切换；值可填捕获名/固定值（数组与布尔用 JSON）。
            </p>
          </div>
          {!readOnly ? (
            <Button type="button" variant="outline" size="xs" onClick={addEmit}>
              <Plus /> 添加条件
            </Button>
          ) : null}
        </div>
        <div className="space-y-2 p-3">
          {(template.emit ?? []).map((emit, index) => {
            const opIsObject = typeof emit.op === "object" && emit.op !== null
            return (
              <div key={index} className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="w-9 shrink-0 text-[11px] text-muted-foreground">#{index + 1}</span>
                  <div className="min-w-48 flex-1">
                    <Select
                      value={emit.field}
                      disabled={readOnly}
                      size="sm"
                      aria-label="输出字段"
                      options={optionsWith(fieldOptions, emit.field)}
                      onChange={(v) => patchEmit(index, { ...emit, field: v })}
                    />
                  </div>
                  <div className="min-w-40">
                    {!opIsObject ? (
                      <Select
                        value={typeof emit.op === "string" ? emit.op : ""}
                        disabled={readOnly}
                        size="sm"
                        aria-label="操作符"
                        options={optionsWith(
                          [
                            ...opOptions,
                            ...captureNames.map((name) => ({ value: name, label: `捕获：${name}` })),
                          ],
                          typeof emit.op === "string" ? emit.op : ""
                        )}
                        onChange={(v) => patchEmit(index, { ...emit, op: v })}
                      />
                    ) : (
                      <span className="inline-flex items-center rounded-[10px] border border-border bg-[var(--ui-surface-subtle)] px-2 py-1 text-[11px] text-muted-foreground">
                        按文本规则（见下方）
                      </span>
                    )}
                  </div>
                  {!readOnly ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      onClick={() => {
                        if (opIsObject) patchEmit(index, { ...emit, op: "gt" })
                        else patchEmit(index, { ...emit, op: { default: "gt", text_contains: [] } })
                      }}
                    >
                      {opIsObject ? "改回操作符" : "切换文本规则"}
                    </Button>
                  ) : null}
                  {!readOnly ? (
                    <Button type="button" variant="ghost" size="icon-xs" onClick={() => removeEmit(index)} aria-label="删除条件">
                      <Trash2 />
                    </Button>
                  ) : null}
                </div>
                {opIsObject ? (
                  <div className="mt-2 space-y-2 rounded-[10px] border border-border bg-[var(--ui-surface-subtle)] p-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-[11px] text-muted-foreground">默认操作符</span>
                      <Select
                        value={String((emit.op as Record<string, unknown>).default ?? "gt")}
                        disabled={readOnly}
                        size="sm"
                        width="auto"
                        className="w-36"
                        aria-label="默认操作符"
                        options={opOptions}
                        onChange={(v) =>
                          patchEmit(index, { ...emit, op: { ...(emit.op as Record<string, unknown>), default: v } })
                        }
                      />
                      {!readOnly ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          onClick={() => {
                            const obj = emit.op as Record<string, unknown>
                            const rules = Array.isArray(obj.text_contains) ? [...(obj.text_contains as Record<string, unknown>[])] : []
                            rules.push({ words: [], op: "gt" })
                            patchEmit(index, { ...emit, op: { ...obj, text_contains: rules } })
                          }}
                        >
                          <Plus /> 添加文本词规则
                        </Button>
                      ) : null}
                    </div>
                    {(Array.isArray((emit.op as Record<string, unknown>).text_contains)
                      ? ((emit.op as Record<string, unknown>).text_contains as Record<string, unknown>[])
                      : []
                    ).map((rule, rIndex) => (
                      <div key={rIndex} className="flex flex-wrap items-center gap-2">
                        <span className="text-[11px] text-muted-foreground">命中词</span>
                        <Input
                          className="h-7 min-w-48 flex-1"
                          disabled={readOnly}
                          value={Array.isArray(rule.words) ? (rule.words as unknown[]).map(String).join(" | ") : ""}
                          placeholder="多个词用 | 分隔"
                          onChange={(e) => {
                            const obj = { ...(emit.op as Record<string, unknown>) }
                            const rules = [...((obj.text_contains as Record<string, unknown>[]) ?? [])]
                            const words = e.target.value
                              .split("|")
                              .map((s) => s.trim())
                              .filter(Boolean)
                            rules[rIndex] = { ...rules[rIndex], words }
                            obj.text_contains = rules
                            patchEmit(index, { ...emit, op: obj })
                          }}
                        />
                        <span className="text-[11px] text-muted-foreground">→</span>
                        <Select
                          value={String(rule.op ?? "gt")}
                          disabled={readOnly}
                          size="sm"
                          width="auto"
                          className="w-36"
                          aria-label="规则操作符"
                          options={opOptions}
                          onChange={(v) => {
                            const obj = { ...(emit.op as Record<string, unknown>) }
                            const rules = [...((obj.text_contains as Record<string, unknown>[]) ?? [])]
                            rules[rIndex] = { ...rules[rIndex], op: v }
                            obj.text_contains = rules
                            patchEmit(index, { ...emit, op: obj })
                          }}
                        />
                        {!readOnly ? (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label="删除文本词规则"
                            onClick={() => {
                              const obj = { ...(emit.op as Record<string, unknown>) }
                              const rules = ((obj.text_contains as Record<string, unknown>[]) ?? []).filter(
                                (_, i) => i !== rIndex
                              )
                              obj.text_contains = rules
                              patchEmit(index, { ...emit, op: obj })
                            }}
                          >
                            <Trash2 />
                          </Button>
                        ) : null}
                      </div>
                    ))}
                  </div>
                ) : null}
                <div className="mt-2 grid gap-2 md:grid-cols-2 xl:grid-cols-4">
                  <div className="grid gap-1">
                    <label className="text-[11px] text-muted-foreground">值（捕获名/固定值；数组与布尔用 JSON）</label>
                    <Input
                      disabled={readOnly}
                      value={typeof emit.value === "string" ? emit.value : JSON.stringify(emit.value)}
                      placeholder='例如 value、["main"]、false'
                      onChange={(e) => {
                        const raw = e.target.value
                        let parsed: unknown = raw
                        try {
                          parsed = JSON.parse(raw)
                        } catch {
                          parsed = raw
                        }
                        patchEmit(index, { ...emit, value: parsed })
                      }}
                    />
                  </div>
                  <div className="grid gap-1">
                    <label className="text-[11px] text-muted-foreground">窗口（捕获名或固定天数）</label>
                    <Input
                      disabled={readOnly}
                      value={emit.window === undefined ? "" : String(emit.window)}
                      placeholder="例如 n、p 或 10"
                      onChange={(e) => {
                        const next = { ...emit }
                        const raw = e.target.value.trim()
                        if (raw === "") delete next.window
                        else if (/^\d+$/.test(raw)) next.window = Number(raw)
                        else next.window = raw
                        patchEmit(index, next)
                      }}
                    />
                  </div>
                  <div className="grid gap-1">
                    <label className="text-[11px] text-muted-foreground">第二窗口（捕获名或固定天数）</label>
                    <Input
                      disabled={readOnly}
                      value={emit.window2 === undefined ? "" : String(emit.window2)}
                      placeholder="均线对比/金叉用，例如 p2"
                      onChange={(e) => {
                        const next = { ...emit }
                        const raw = e.target.value.trim()
                        if (raw === "") delete next.window2
                        else if (/^\d+$/.test(raw)) next.window2 = Number(raw)
                        else next.window2 = raw
                        patchEmit(index, next)
                      }}
                    />
                  </div>
                  <div className="grid gap-1">
                    <label className="text-[11px] text-muted-foreground">值转换</label>
                    <Select
                      value={String(emit.value_transform ?? "")}
                      disabled={readOnly}
                      size="sm"
                      aria-label="值转换"
                      options={[
                        { value: "", label: "无" },
                        { value: "bool_absent", label: "bool_absent（捕获缺失即 true）" },
                      ]}
                      onChange={(v) => {
                        const next = { ...emit }
                        if (v === "") delete next.value_transform
                        else next.value_transform = v
                        patchEmit(index, next)
                      }}
                    />
                  </div>
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-3 text-[11px]">
                  <label className="inline-flex items-center gap-1">
                    <input
                      type="checkbox"
                      checked={Boolean(emit.sort)}
                      disabled={readOnly}
                      onChange={(e) => {
                        const next = { ...emit }
                        if (e.target.checked) next.sort = true
                        else delete next.sort
                        patchEmit(index, next)
                      }}
                    />
                    sort（数值对升序排列）
                  </label>
                </div>
              </div>
            )
          })}
          {(template.emit ?? []).length === 0 ? (
            <p className="text-xs text-muted-foreground">暂无输出条件。</p>
          ) : null}
        </div>
      </div>
    </div>
  )
}

export default function ParseAdminPage() {
  const { schema, error: schemaError } = useIRSchema()
  const [tab, setTab] = useState<TabKey>("unknowns")

  const [versions, setVersions] = useState<GrammarSummary[]>([])
  const [versionDetails, setVersionDetails] = useState<Record<number, GrammarVersion>>({})
  const [versionsLoading, setVersionsLoading] = useState(true)
  const [selectedVersionId, setSelectedVersionId] = useState<number | null>(null)
  const [draft, setDraft] = useState<GrammarDefinition | null>(null)
  const [draftNote, setDraftNote] = useState("")
  const [draftDirty, setDraftDirty] = useState(false)
  const [savingDraft, setSavingDraft] = useState(false)
  const [validations, setValidations] = useState<Record<number, GrammarValidation>>({})
  const [selectedTemplateId, setSelectedTemplateId] = useState<string | null>(null)
  const [jsonOpen, setJsonOpen] = useState(false)
  const [jsonText, setJsonText] = useState("")
  const [jsonError, setJsonError] = useState("")

  const [creatingDraft, setCreatingDraft] = useState(false)
  const [guideOpen, setGuideOpen] = useState(false)
  const [tourOpen, setTourOpen] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<GrammarSummary | null>(null)
  const [deletingDraft, setDeletingDraft] = useState(false)
  const [publishTarget, setPublishTarget] = useState<GrammarSummary | null>(null)
  const [publishReport, setPublishReport] = useState<RegressionReport | null>(null)
  const [publishSources, setPublishSources] = useState<RegressionSources | null>(null)
  const [publishLoading, setPublishLoading] = useState(false)
  const [publishError, setPublishError] = useState("")
  const [publishing, setPublishing] = useState(false)
  const [rollbackTarget, setRollbackTarget] = useState<GrammarSummary | null>(null)
  const [activating, setActivating] = useState(false)

  const [unknowns, setUnknowns] = useState<ParseUnknownItem[]>([])
  const [unknownTotal, setUnknownTotal] = useState(0)
  const [unknownsLoading, setUnknownsLoading] = useState(false)
  const [unknownQuery, setUnknownQuery] = useState("")
  const [unknownStatus, setUnknownStatus] = useState("")
  const [unknownVersionFilter, setUnknownVersionFilter] = useState("")
  const [unknownSort, setUnknownSort] = useState("count_desc")
  const [expandedUnknown, setExpandedUnknown] = useState<string | null>(null)
  const [samplesByUnknown, setSamplesByUnknown] = useState<Record<string, ParseUnknownSamples>>({})
  const [samplesLoading, setSamplesLoading] = useState<string | null>(null)
  const [rechecking, setRechecking] = useState(false)
  const [recheckResult, setRecheckResult] = useState<ParseRecheckResult | null>(null)
  const [mapTarget, setMapTarget] = useState<ParseUnknownItem | null>(null)
  const [mapTo, setMapTo] = useState("")
  const [mapping, setMapping] = useState(false)
  const [creatingDraftFor, setCreatingDraftFor] = useState<string | null>(null)

  const [testVersionId, setTestVersionId] = useState<number | null>(null)
  const [testText, setTestText] = useState("")
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<ParseTestResult | null>(null)
  const [testError, setTestError] = useState("")
  const initialDate = lastTradingDayOnOrBefore(todayISO())
  const [previewDate, setPreviewDate] = useState(initialDate)
  const [previewing, setPreviewing] = useState(false)
  const [previewResult, setPreviewResult] = useState<PreviewResult | null>(null)
  const [previewError, setPreviewError] = useState("")

  const [regressionVersionId, setRegressionVersionId] = useState<number | null>(null)
  const [regressionLoading, setRegressionLoading] = useState(false)
  const [regressionReport, setRegressionReport] = useState<RegressionReport | null>(null)
  const [regressionSources, setRegressionSources] = useState<RegressionSources | null>(null)
  const [regressionError, setRegressionError] = useState("")

  useEffect(() => {
    let seen = false
    try {
      seen = window.localStorage.getItem(PARSE_GUIDE_SEEN_KEY) === "1"
    } catch {
      seen = false
    }
    if (seen) return
    const timer = window.setTimeout(() => setTourOpen(true), 900)
    return () => window.clearTimeout(timer)
  }, [])

  function closeTour() {
    setTourOpen(false)
    try {
      window.localStorage.setItem(PARSE_GUIDE_SEEN_KEY, "1")
    } catch {
      // localStorage may be unavailable; the tour still works for this session.
    }
  }

  const guideSteps = useMemo<ParseGuideStep[]>(
    () => [
      {
        title: "先看参数对照：首板（今日首板） vs 昨日首板",
        body: (
          <>
            <p>
              这个教程不会替你保存、发布或改写任何数据。可随时跳过，之后从右上角「新手教程」重开。
              先切换下面两个标签，看「首板（今日首板）」和「昨日首板」各自要填的参数、优先级，以及配好前后的解析对比。
            </p>
            <p className="text-[11px]">
              <strong>首板 = 今日涨停且今日连板数为 1</strong>，不是「昨日涨停」或「连板」的同义词，不能只做文本替换。下面教程按「首板」这条路径逐个指出页面上的按钮和填写位置；「昨日首板」只是 emit 换成 <code>prev_consecutive_count = 1</code>，并把优先级设为 110。
            </p>
            <div className="mt-2">
              <ParseConfigExample />
            </div>
          </>
        ),
      },
      {
        title: "页面分四个工作区",
        target: '[data-guide="tabs"]',
        placement: "bottom",
        body: (
          <ul className="list-disc space-y-1 pl-4">
            <li><strong>未识别工作台</strong>：找用户原话和样本。</li>
            <li><strong>语法版本与编辑</strong>：建草稿、改模板、保存校验、发布/回滚。</li>
            <li><strong>测试与命中预览</strong>：验证新语法，预览实际选股结果。</li>
            <li><strong>批量回归</strong>：发布前对比现有策略有没有被意外改坏。</li>
          </ul>
        ),
      },
      {
        title: "第 1 步：在未识别工作台找到「首板」",
        target: '[data-guide="unknown-search"]',
        tab: "unknowns",
        placement: "bottom",
        body: (
          <>
            <p>
              普通用户保存策略时，系统认不出的片段会收集到「未识别工作台」。在搜索框输入 <code>首板</code> 并回车（或等自动刷新），点条目左侧箭头展开保留的样本原句。
            </p>
            <p className="text-[11px]">
              如果搜不到：说明还没有用户保存过包含它的策略，可直接在下一步去「语法版本与编辑」点「从 active 创建草稿」，后续模板步骤相同。
            </p>
          </>
        ),
        example: "搜索框输入：首板 → 点条目左侧箭头展开样本",
      },
      {
        title: "第 2 步：不要点「创建草稿并映射」，改用模板",
        target: '[data-unknown-fragment="首板"] [data-guide="unknown-draft"]',
        tab: "unknowns",
        placement: "bottom",
        body: (
          <>
            <p>
              每行有两个建草稿按钮：<strong>「创建草稿并映射」</strong>只适合同义词替换（如 封板 → 涨停）；<strong>「首板」是条件组合，不能用它</strong>。
            </p>
            <p>
              点「首板」条目右侧的<strong>「用样本建草稿」</strong>（展开样本后也可点「用此样本建草稿」）：它会从当前 active 版本复制一份草稿并切到语法编辑页，线上版本暂时不变。
            </p>
          </>
        ),
      },
      {
        title: "第 3 步：确认选中的是草稿",
        target: '[data-guide="versions"]',
        tab: "grammars",
        placement: "right",
        body: (
          <>
            <p>
              左侧「语法版本」列表里，刚创建的版本状态应为<strong>草稿</strong>。点它，右侧才会出现「保存并校验」「发布…」等编辑按钮。
            </p>
            <p className="text-[11px]">
              如果还没有草稿，点列表上方的<strong>「从 active 创建草稿」</strong>。生效中/已归档版本都是只读快照，不能直接改。
            </p>
          </>
        ),
      },
      {
        title: "第 4 步：在「句式模板」添加首板模板",
        target: '[data-guide="add-template"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>
              在右侧草稿里找到<strong>「句式模板（templates）」</strong>，点<strong>「添加模板」</strong>。新增的模板会出现在列表中并被选中，下面的编辑区会显示它的 ID、槽位 pattern 和条件映射 emit。
            </p>
            <p className="text-[11px]">
              首板没有数字参数，只需让整段固定词「首板」命中一个模板，所以 pattern 只有一个固定词槽位，emit 只输出一个固定条件。
            </p>
          </>
        ),
      },
      {
        title: "第 5 步：填写模板基本信息",
        target: '[data-guide="template-meta"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>选中新模板后，在编辑区先填：</p>
            <ul className="list-disc space-y-0.5 pl-4">
              <li>模板 ID：<code>shouban_first_board</code></li>
              <li>分类：<code>连板与振幅</code>；优先级：<code>100</code>；保持勾选「启用」。</li>
              <li>示例（每行一条）：<code>首板</code> 和 <code>首板，非ST，股价低于25</code>。</li>
            </ul>
            <p className="text-[11px]">
              也可展开上方的「查看 / 导入 JSON」，在当前草稿 JSON 的 <code>templates</code> 数组末尾追加下面这个对象，再点「应用到草稿」（要保留整份草稿 JSON，不能只贴模板对象）。
            </p>
            <p className="text-[11px]">
              <code>pattern</code> 和 <code>emit</code> 的具体参数与第 1 步对照一致；配「昨日首板」时把模板 ID 和固定词换成昨日首板、emit 字段换成 <code>prev_consecutive_count</code>、优先级设为 110 即可。
            </p>
          </>
        ),
        example: FIRST_BOARD_TEMPLATE_JSON,
        copyText: FIRST_BOARD_TEMPLATE_JSON,
      },
      {
        title: "第 6 步：设置句式槽位 pattern：固定词「首板」",
        target: '[data-guide="template-pattern"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>
              新模板默认带 1 个「固定词 literal」槽位。把它的文本填 <code>首板</code>；不需要捕获或操作符槽位，因为首板没有数字参数。
            </p>
            <p className="text-[11px]">
              这样用户正文里被逗号拆出的片段「首板」会命中该模板，再由 emit 输出条件。JSON 中对应 <code>pattern</code> 里的 <code>{'{ "kind": "literal", "text": "首板" }'}</code>。
            </p>
          </>
        ),
      },
      {
        title: "第 7 步：设置条件映射 emit：连板数 = 1",
        target: '[data-guide="template-emit"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>
              在「条件映射（emit）」保留 1 条条件：输出字段选<strong>连板数（consecutive_count）</strong>，操作符选<strong>等于（eq）</strong>，值填 <code>1</code>；窗口留空，值转换选「无」。
            </p>
            <p className="text-[11px]">
              不要把「首板」做成同义词映射：同义词只能整段替换成已有说法，无法表达「连板数为 1 的涨停」这个条件组合。选股时 <code>consecutive_count</code> 取自当日涨停池的连板数（炸板池留空、跌停池不参与），所以「连板数 = 1」就是今日首板。
            </p>
          </>
        ),
        example: '{ "field": "consecutive_count", "op": "eq", "value": 1 }',
      },
      {
        title: "第 8 步：保存并校验草稿",
        target: '[data-guide="save-validate"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>
              点草稿操作栏的<strong>「保存并校验」</strong>。校验会检查 JSON 结构、同优先级模板冲突，并用当前条件 schema 检查字段/操作符是否合法。
            </p>
            <p>
              预期看到绿色<strong>「校验通过」</strong>。如果报错，回到上一步核对字段、操作符、值；如果提示没有示例（warning）不影响发布，但补上示例更好。
            </p>
          </>
        ),
      },
      {
        title: "第 9 步：用原句测试草稿",
        target: '[data-guide="test-panel"]',
        tab: "test",
        placement: "bottom",
        body: (
          <>
            <p>
              点草稿操作栏的<strong>「用此版本测试」</strong>跳到此处，确认「测试版本」选中的是草稿（不是 v1 生效版）。在文本框输入原句，点<strong>「测试解析」</strong>：
            </p>
            <ul className="list-disc space-y-0.5 pl-4">
              <li>顶部显示<strong>全部识别</strong>，不再出现「未识别：首板」。</li>
              <li>逐句识别里「首板」命中模板 <code>shouban_first_board</code>，生成条件<strong>连板数 = 1</strong>。</li>
              <li>其余片段仍按原规则识别：ST = 否、股价(元) ≤ 25。</li>
            </ul>
          </>
        ),
        example: "测试文本：首板，非ST，股价低于25",
      },
      {
        title: "第 10 步：预览实际命中结果",
        target: '[data-guide="preview-panel"]',
        tab: "test",
        placement: "bottom",
        body: (
          <>
            <p>
              测试通过后，在右侧「命中预览」选择交易日，点<strong>「预览命中」</strong>。它会用测试生成的条件调用选股预览（不写任何表），确认命中的票都是当日涨停且连板数为 1 的首板。
            </p>
            <p className="text-[11px]">
              如果预览提示无数据，换一个有行情的交易日；若命中明显异常，回到模板检查字段、操作符或值。
            </p>
          </>
        ),
      },
      {
        title: "第 11 步：批量回归，确认没有改坏旧策略",
        target: '[data-guide="regression-panel"]',
        tab: "regression",
        placement: "bottom",
        body: (
          <>
            <p>
              点草稿操作栏的<strong>「批量回归」</strong>（或切到此页签），确认对比版本是草稿，点<strong>「运行批量回归」</strong>。它用现有策略正文、历史修订与未识别样本对比草稿和当前生效版，不写未识别统计。
            </p>
            <ul className="list-disc space-y-0.5 pl-4">
              <li><strong>新识别片段</strong>应包含「首板」。</li>
              <li><strong>仍未知片段</strong>不应再有「首板」。</li>
              <li><strong>行为变化文本</strong>里，包含首板的策略从「未识别」变为有「连板数 = 1」属于预期；其它意外变化要逐条核对。</li>
            </ul>
          </>
        ),
      },
      {
        title: "第 12 步：发布（不通过可回滚）",
        target: '[data-guide="publish-draft"]',
        tab: "grammars",
        placement: "bottom",
        body: (
          <>
            <p>
              确认回归无误后，回到草稿点<strong>「发布…」</strong>。弹窗会先自动保存并校验，再展示与 active 的回归报告；核对后点<strong>「确认发布 vX」</strong>。
            </p>
            <p>
              发布后 parser 立即热加载新版本，不用重启服务、不用重编主应用；原 active 自动归档为只读快照，历史策略 IR 与回测结果不会被自动改写。如果发现错误，在「语法版本与编辑」找到归档版本点<strong>「回滚到此版本」</strong>即可切回。
            </p>
          </>
        ),
      },
      {
        title: "第 13 步：重检未识别，确认状态变为已解决",
        target: '[data-guide="recheck"]',
        tab: "unknowns",
        placement: "bottom",
        body: (
          <>
            <p>
              发布后回到「未识别工作台」，搜索 <code>首板</code>，点右上角<strong>「重检未识别」</strong>。parser 会用新的生效版本回放样本，返回本次能识别的片段，并把对应条目从「待处理」标为<strong>「已解决」</strong>、记录解决版本号。
            </p>
            <p className="text-[11px]">
              重检只更新未识别状态，不改写历史策略修订/IR；已有旧策略如需使用新条件，要按策略编辑流程重新保存/解析才会生成新修订。
            </p>
          </>
        ),
      },
      {
        title: "走完了：教程不代替你的维护操作",
        body: (
          <>
            <p>
              回顾一下这条线的关键点：<strong>「首板」不是同义词</strong> → 用「用样本建草稿」创建草稿 → 在句式模板里用 literal<code>首板</code> 输出<code>连板数 = 1</code> → 保存校验 → 单句测试与命中预览 → 批量回归 → 发布热加载 → 重检未识别。
            </p>
            <p>
              以后想再看这个教程，点页面右上角<strong>「新手教程」</strong>即可；关闭、跳过或完成后，本页不会再自动弹出。
            </p>
          </>
        ),
      },
    ],
    []
  )

  const activeVersion = useMemo(() => versions.find((v) => v.status === "active"), [versions])
  const activeDetail = activeVersion ? versionDetails[activeVersion.id] : undefined
  const selectedVersion = selectedVersionId ? versionDetails[selectedVersionId] : undefined
  const canEditDraft = selectedVersion?.status === "draft"
  const selectedValidation = selectedVersionId ? validations[selectedVersionId] ?? null : null

  const fieldOptions = useMemo<SelectOption[]>(
    () =>
      (schema?.fields ?? []).map((f) => ({
        value: f.id,
        label: `${f.label}（${f.id}）`,
      })),
    [schema]
  )
  const operatorOptions = useMemo(
    () => Array.from(new Set((schema?.fields ?? []).flatMap((f) => f.ops))).sort(),
    [schema]
  )

  const loadVersions = useCallback(async (preferredId?: number) => {
    setVersionsLoading(true)
    try {
      const list = await listParseGrammars()
      const entries = await Promise.all(
        list.map(async (v) => {
          const detail = await getParseGrammar(v.id)
          return [v.id, detail] as const
        })
      )
      const map: Record<number, GrammarVersion> = {}
      for (const [id, detail] of entries) map[id] = detail
      setVersions(list)
      setVersionDetails(map)
      setSelectedVersionId((prev) => {
        if (preferredId && map[preferredId]) return preferredId
        if (prev && map[prev]) return prev
        return list.find((v) => v.status === "active")?.id ?? list[0]?.id ?? null
      })
    } catch (err) {
      toastApiError(err, "加载语法版本失败")
    } finally {
      setVersionsLoading(false)
    }
  }, [])

  const loadUnknowns = useCallback(async () => {
    setUnknownsLoading(true)
    try {
      const res = await listParseUnknowns({
        limit: 500,
        status: unknownStatus || undefined,
        grammar_version: unknownVersionFilter ? Number(unknownVersionFilter) : undefined,
        q: unknownQuery,
      })
      setUnknowns(res.items)
      setUnknownTotal(res.total)
    } catch (err) {
      toastApiError(err, "加载未识别片段失败")
    } finally {
      setUnknownsLoading(false)
    }
  }, [unknownStatus, unknownVersionFilter, unknownQuery])

  useEffect(() => {
    void loadVersions()
  }, [loadVersions])

  useEffect(() => {
    void loadUnknowns()
  }, [loadUnknowns])

  useEffect(() => {
    if (testVersionId == null && versions.length > 0) {
      setTestVersionId(activeVersion?.id ?? versions[0].id)
    }
  }, [testVersionId, versions, activeVersion])

  useEffect(() => {
    if (regressionVersionId == null && versions.length > 0) {
      setRegressionVersionId(activeVersion?.id ?? versions[0].id)
    }
  }, [regressionVersionId, versions, activeVersion])

  const selectedVersionDetail = selectedVersion
  useEffect(() => {
    if (!selectedVersionId) {
      setDraft(null)
      setDraftNote("")
      setDraftDirty(false)
      return
    }
    const v = selectedVersionDetail
    if (!v) return
    setDraft(cloneDefinition(v.definition))
    setDraftNote(v.note ?? "")
    setDraftDirty(false)
    setSelectedTemplateId(v.definition.templates?.[0]?.id ?? null)
    setJsonOpen(false)
    setJsonError("")
    // Reset editing state when a version is selected or reloaded.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedVersionId, selectedVersionDetail])

  useEffect(() => {
    let cancelled = false
    getMarketOverview()
      .then((overview) => {
        if (cancelled || !overview.date) return
        setPreviewDate((prev) => (prev === initialDate ? overview.date : prev))
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [initialDate])

  const sortedUnknowns = useMemo(() => {
    const list = [...unknowns]
    if (unknownSort === "recent") {
      list.sort((a, b) => b.last_seen.localeCompare(a.last_seen))
    } else if (unknownSort === "fragment") {
      list.sort((a, b) => a.normalized.localeCompare(b.normalized))
    } else {
      list.sort((a, b) => b.count - a.count || b.last_seen.localeCompare(a.last_seen))
    }
    return list
  }, [unknowns, unknownSort])

  const unknownVersionOptions = useMemo<SelectOption[]>(
    () => [
      { value: "", label: "全部语法版本" },
      ...versions.map((v) => ({ value: String(v.version), label: `v${v.version} · ${v.status}` })),
    ],
    [versions]
  )

  const selectedTemplate = useMemo(() => {
    if (!draft) return null
    return draft.templates.find((t) => t.id === selectedTemplateId) ?? draft.templates[0] ?? null
  }, [draft, selectedTemplateId])

  const selectedDiff = useMemo(
    () => (selectedVersion ? diffDefinitions(activeDetail?.definition, selectedVersion.definition) : null),
    [selectedVersion, activeDetail]
  )

  function clearValidation(versionId: number | null) {
    if (!versionId) return
    setValidations((prev) => {
      if (!(versionId in prev)) return prev
      const next = { ...prev }
      delete next[versionId]
      return next
    })
  }

  function updateDraft(mutator: (def: GrammarDefinition) => void) {
    if (!draft || !canEditDraft) return
    setDraft(() => {
      const next = cloneDefinition(draft)
      mutator(next)
      return next
    })
    setDraftDirty(true)
    clearValidation(selectedVersionId)
  }

  function patchSelectedTemplate(next: GrammarTemplate) {
    if (!selectedTemplate) return
    const previousId = selectedTemplate.id
    updateDraft((def) => {
      const idx = def.templates.findIndex((t) => t.id === previousId)
      if (idx >= 0) def.templates[idx] = next
    })
    if (next.id !== previousId) setSelectedTemplateId(next.id)
  }

  function addTemplate() {
    if (!draft || !canEditDraft) return
    let n = draft.templates.length + 1
    let id = `template_${n}`
    while (draft.templates.some((t) => t.id === id)) {
      n += 1
      id = `template_${n}`
    }
    const tpl: GrammarTemplate = {
      id,
      category: "自定义",
      priority: 100,
      enabled: true,
      pattern: [{ kind: "literal", text: "" }],
      emit: [{ field: schema?.fields[0]?.id ?? "", op: "gt", value: 0 }],
      examples: [],
    }
    updateDraft((def) => {
      def.templates = [...def.templates, tpl]
    })
    setSelectedTemplateId(id)
  }

  function removeSelectedTemplate() {
    if (!draft || !selectedTemplate || !canEditDraft) return
    const remaining = draft.templates.filter((t) => t.id !== selectedTemplate.id)
    updateDraft((def) => {
      def.templates = remaining
    })
    setSelectedTemplateId(remaining[0]?.id ?? null)
  }

  function moveTemplate(index: number, delta: number) {
    if (!draft || !canEditDraft) return
    const target = index + delta
    if (target < 0 || target >= draft.templates.length) return
    updateDraft((def) => {
      const next = [...def.templates]
      ;[next[index], next[target]] = [next[target], next[index]]
      def.templates = next
    })
  }

  async function saveDraft(): Promise<number | null> {
    if (!draft || !selectedVersion || selectedVersion.status !== "draft") return null
    setSavingDraft(true)
    try {
      const updated = await updateParseGrammar(selectedVersion.id, { definition: draft, note: draftNote })
      toast.success(`草稿 v${updated.version} 已保存`)
      await loadVersions(updated.id)
      return updated.id
    } catch (err) {
      toastApiError(err, "保存草稿失败")
      return null
    } finally {
      setSavingDraft(false)
    }
  }

  async function validateVersion(id: number): Promise<GrammarValidation | null> {
    try {
      const val = await validateParseGrammar(id)
      setValidations((prev) => ({ ...prev, [id]: val }))
      if (val.valid) {
        toast.success("校验通过")
      } else {
        toast.error(`校验未通过：${val.errors[0] ?? "请查看错误列表"}`)
      }
      return val
    } catch (err) {
      toastApiError(err, "校验语法失败")
      return null
    }
  }

  async function handleSaveDraft() {
    const id = await saveDraft()
    if (id) void validateVersion(id)
  }

  async function handleValidateDraft() {
    if (!selectedVersion) return
    let id = selectedVersion.id
    if (draftDirty) {
      const saved = await saveDraft()
      if (!saved) return
      id = saved
    }
    await validateVersion(id)
  }

  async function createDraftFromActive() {
    setCreatingDraft(true)
    try {
      const created = await createParseGrammar({ note: "" })
      toast.success(`已从 active 创建草稿 v${created.version}`)
      await loadVersions(created.id)
      setTab("grammars")
    } catch (err) {
      toastApiError(err, "创建草稿失败")
    } finally {
      setCreatingDraft(false)
    }
  }

  async function collectRegressionTexts(): Promise<{ texts: string[]; sources: RegressionSources }> {
    const [corpus, unknownList]: [ParseCorpus, { items: ParseUnknownItem[] }] = await Promise.all([
      getParseCorpus(),
      listParseUnknowns({ limit: 500 }),
    ])
    const texts: string[] = []
    const seen = new Set<string>()
    const add = (text: string) => {
      const s = text.trim()
      if (!s || seen.has(s)) return
      seen.add(s)
      texts.push(s)
    }
    for (const st of corpus.strategies) add(st.detail)
    for (const rev of corpus.revisions) add(rev.detail)
    let unknownSampleCount = 0
    const sampleResponses = await Promise.all(
      unknownList.items.map(async (u) => {
        try {
          return await getParseUnknownSamples(u.normalized, 20)
        } catch {
          return null
        }
      })
    )
    for (const res of sampleResponses) {
      if (!res) continue
      for (const s of res.samples) {
        if (!s.sample_text?.trim()) continue
        unknownSampleCount += 1
        add(s.sample_text)
      }
    }
    return {
      texts,
      sources: {
        strategies: corpus.strategies.length,
        revisions: corpus.revisions.length,
        unknownSamples: unknownSampleCount,
        totalTexts: texts.length,
      },
    }
  }

  async function runRegression(versionId: number) {
    const { texts, sources } = await collectRegressionTexts()
    if (texts.length === 0) throw new Error("没有可用于回归的策略正文或未识别样本")
    const res = await testParseGrammar(versionId, { texts, compare_active: true })
    return { report: buildRegressionReport(res), sources }
  }

  async function openPublish(version: GrammarSummary) {
    if (draftDirty) {
      const saved = await saveDraft()
      if (!saved) return
    }
    const val = await validateVersion(version.id)
    if (!val || !val.valid) return
    setPublishTarget(version)
    setPublishReport(null)
    setPublishSources(null)
    setPublishError("")
    setPublishLoading(true)
    try {
      const { report, sources } = await runRegression(version.id)
      setPublishReport(report)
      setPublishSources(sources)
    } catch (err) {
      setPublishError(errorMessage(err, "生成回归报告失败"))
    } finally {
      setPublishLoading(false)
    }
  }

  async function confirmPublish() {
    if (!publishTarget) return
    setPublishing(true)
    try {
      const published = await publishParseGrammar(publishTarget.id)
      toast.success(`已发布 v${published.version}，热加载已生效`)
      setPublishTarget(null)
      await loadVersions(published.id)
      await loadUnknowns()
    } catch (err) {
      toastApiError(err, "发布失败")
    } finally {
      setPublishing(false)
    }
  }

  async function confirmRollback() {
    if (!rollbackTarget) return
    setActivating(true)
    try {
      const activated = await activateParseGrammar(rollbackTarget.id)
      toast.success(`已回滚到 v${activated.version}，热加载已生效`)
      setRollbackTarget(null)
      await loadVersions(activated.id)
      await loadUnknowns()
    } catch (err) {
      toastApiError(err, "回滚失败")
    } finally {
      setActivating(false)
    }
  }

  async function confirmDeleteDraft() {
    if (!deleteTarget) return
    setDeletingDraft(true)
    try {
      await deleteParseGrammar(deleteTarget.id)
      toast.success(`已删除草稿 v${deleteTarget.version}`)
      setDeleteTarget(null)
      await loadVersions(activeVersion?.id)
    } catch (err) {
      toastApiError(err, "删除草稿失败")
    } finally {
      setDeletingDraft(false)
    }
  }

  async function toggleUnknownExpanded(item: ParseUnknownItem) {
    if (expandedUnknown === item.normalized) {
      setExpandedUnknown(null)
      return
    }
    setExpandedUnknown(item.normalized)
    if (!samplesByUnknown[item.normalized]) {
      setSamplesLoading(item.normalized)
      try {
        const res = await getParseUnknownSamples(item.normalized, 20)
        setSamplesByUnknown((prev) => ({ ...prev, [item.normalized]: res }))
      } catch (err) {
        toastApiError(err, "加载样本失败")
      } finally {
        setSamplesLoading(null)
      }
    }
  }

  async function updateUnknownStatus(item: ParseUnknownItem, status: "open" | "ignored") {
    try {
      await setParseUnknownStatus(item.normalized, status)
      toast.success(status === "ignored" ? "已忽略该未识别片段" : "已重新打开该未识别片段")
      await loadUnknowns()
    } catch (err) {
      toastApiError(err, "更新状态失败")
    }
  }

  async function handleRecheck() {
    setRechecking(true)
    try {
      const res = await recheckParseUnknowns({ apply: true })
      setRecheckResult(res)
      toast.success(`重检完成：检查 ${res.checked} 条，解决 ${res.resolved.length} 条`)
      await loadUnknowns()
    } catch (err) {
      toastApiError(err, "重检未识别片段失败")
    } finally {
      setRechecking(false)
    }
  }

  async function createDraftForUnknown(item: ParseUnknownItem, sampleText?: string) {
    setCreatingDraftFor(item.normalized)
    try {
      const created = await createParseGrammar({ note: `处理未识别片段：${item.fragment}` })
      toast.success(`已从 active 创建草稿 v${created.version}`)
      setTestText(sampleText || item.fragment)
      await loadVersions(created.id)
      setTab("grammars")
    } catch (err) {
      toastApiError(err, "创建草稿失败")
    } finally {
      setCreatingDraftFor(null)
    }
  }

  async function confirmQuickMap() {
    if (!mapTarget) return
    const to = mapTo.trim()
    if (!to) {
      toast.error("请填写映射目标文本")
      return
    }
    setMapping(true)
    try {
      const created = await createParseGrammar({ note: `处理未识别片段：${mapTarget.fragment}` })
      const def = cloneDefinition(created.definition)
      const existing = (def.synonyms ?? []).findIndex((s) => s.from === mapTarget.normalized)
      if (existing >= 0) {
        def.synonyms[existing] = { ...def.synonyms[existing], to }
      } else {
        def.synonyms = [...(def.synonyms ?? []), { from: mapTarget.normalized, to }]
      }
      const updated = await updateParseGrammar(created.id, {
        definition: def,
        note: created.note || `处理未识别片段：${mapTarget.fragment}`,
      })
      toast.success(`已创建草稿 v${updated.version} 并添加同义词映射`)
      setTestText(mapTarget.normalized)
      setMapTarget(null)
      setMapTo("")
      await loadVersions(updated.id)
      setTab("grammars")
    } catch (err) {
      toastApiError(err, "创建草稿映射失败")
    } finally {
      setMapping(false)
    }
  }

  function applySampleToTest(text: string) {
    setTestText(text)
    if (testVersionId == null) setTestVersionId(selectedVersionId ?? activeVersion?.id ?? null)
    setTab("test")
  }

  async function runSingleTest() {
    const text = testText.trim()
    if (!text) {
      toast.error("请输入要测试的策略文本")
      return
    }
    const targetId = testVersionId ?? selectedVersionId ?? activeVersion?.id
    if (!targetId) {
      toast.error("没有可用的语法版本")
      return
    }
    setTesting(true)
    setTestError("")
    try {
      const res = await testParseGrammar(targetId, { texts: [text], compare_active: false })
      setTestResult(res.results[0] ?? null)
      setPreviewResult(null)
      setPreviewError("")
    } catch (err) {
      setTestError(errorMessage(err, "测试解析失败"))
      toastApiError(err, "测试解析失败")
    } finally {
      setTesting(false)
    }
  }

  async function runPreview() {
    if (!testResult) return
    if (!testResult.ir.conditions?.length) {
      toast.error("未识别出可执行条件，无法预览命中")
      return
    }
    setPreviewing(true)
    setPreviewError("")
    try {
      const res = await previewSelection(previewDate, testResult.ir)
      setPreviewResult(res)
    } catch (err) {
      setPreviewError(errorMessage(err, "预览命中失败"))
      toastApiError(err, "预览命中失败")
    } finally {
      setPreviewing(false)
    }
  }

  async function runBatchRegression() {
    const targetId = regressionVersionId ?? selectedVersionId ?? activeVersion?.id
    if (!targetId) {
      toast.error("没有可用的语法版本")
      return
    }
    setRegressionLoading(true)
    setRegressionError("")
    try {
      const { report, sources } = await runRegression(targetId)
      setRegressionReport(report)
      setRegressionSources(sources)
    } catch (err) {
      setRegressionError(errorMessage(err, "批量回归失败"))
      toastApiError(err, "批量回归失败")
    } finally {
      setRegressionLoading(false)
    }
  }

  function applyJsonToDraft() {
    try {
      const parsed = JSON.parse(jsonText) as GrammarDefinition
      if (!parsed || typeof parsed !== "object" || parsed.schema_version !== 1 || !Array.isArray(parsed.templates)) {
        throw new Error("JSON 需要包含 schema_version=1 与 templates 数组")
      }
      setDraft(cloneDefinition(parsed))
      setDraftDirty(true)
      clearValidation(selectedVersionId)
      setSelectedTemplateId(parsed.templates[0]?.id ?? null)
      setJsonError("")
      toast.success("已应用到草稿，请保存并校验")
    } catch (err) {
      setJsonError(err instanceof Error ? err.message : "JSON 解析失败")
    }
  }

  function exportJson() {
    if (!draft) return
    const blob = new Blob([JSON.stringify(draft, null, 2)], { type: "application/json" })
    const url = URL.createObjectURL(blob)
    const a = document.createElement("a")
    a.href = url
    a.download = `grammar-v${selectedVersion?.version ?? "draft"}.json`
    a.click()
    URL.revokeObjectURL(url)
  }

  const testVersionOptions = useMemo<SelectOption[]>(
    () => versions.map((v) => ({ value: String(v.id), label: `v${v.version} · ${GRAMMAR_STATUS_META[v.status]?.label ?? v.status}` })),
    [versions]
  )
  const regressionVersionOptions = useMemo<SelectOption[]>(
    () => versions.map((v) => ({ value: String(v.id), label: `v${v.version} · ${GRAMMAR_STATUS_META[v.status]?.label ?? v.status}` })),
    [versions]
  )

  const effectiveTestId = testVersionId ?? selectedVersionId ?? activeVersion?.id ?? null
  const effectiveRegressionId = regressionVersionId ?? selectedVersionId ?? activeVersion?.id ?? null

  return (
    <div className="mobile-fluid flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pb-6 max-md:flex-none max-md:gap-3 max-md:pb-4">
      <PageHeader
        icon={BookMarked}
        title="解析维护"
        description={
          <>
            <p>
              维护者入口：查看未识别片段，编辑并发布平台级语法版本。发布后 parser 热加载生效，不重编主应用、不重启业务服务；普通用户策略页不提供词条维护入口。
            </p>
            {schemaError ? (
              <p className="text-warning">
                条件字段 schema 加载失败（{schemaError}），字段/操作符下拉可能不完整，可使用 JSON 编辑兜底。
              </p>
            ) : null}
          </>
        }
        actions={
          <>
            <Button type="button" variant="outline" onClick={() => setTourOpen(true)} data-guide="guide-open">
              <GraduationCap />
              新手教程
            </Button>
            <Button type="button" variant="outline" onClick={() => void loadVersions(selectedVersionId ?? undefined)} disabled={versionsLoading}>
              <RefreshCw className={cn(versionsLoading && "animate-spin")} />
              刷新
            </Button>
          </>
        }
      />

      <Card className="shrink-0 gap-0 border-info/20 bg-info/5 py-0" data-guide="guide-card">
        <button
          type="button"
          aria-expanded={guideOpen}
          onClick={() => setGuideOpen((prev) => !prev)}
          className="flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition-colors hover:bg-info/10 max-md:px-3"
        >
          <span className="flex min-w-0 items-center gap-2">
            <BookMarked className="size-4 shrink-0" />
            <span className="text-sm font-medium">维护指南：第一次维护从这里开始</span>
            <span className="hidden truncate text-[11px] text-muted-foreground lg:inline">
              5 步流程 · 同义词 / 字段别名 / 句式模板 · 草稿发布与回滚
            </span>
          </span>
          <span className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground">
            {guideOpen ? "收起教程" : "展开教程"}
            <ChevronRight className={cn("size-4 transition-transform", guideOpen && "rotate-90")} />
          </span>
        </button>
        {guideOpen ? (
          <CardContent className="space-y-3 border-t border-info/15 px-4 py-3 text-xs leading-5">
            <p>
              普通用户只输入策略正文；系统能识别的部分会变成条件，识别不了的片段会收集到「未识别工作台」。维护者的工作就是让平台认识这些说法：改语法版本并发布后，parser 会热加载新版本，<strong>不用重启服务、不用重编主应用</strong>，也不会自动改写历史策略 IR 与回测结果。
            </p>
            <div className="rounded-[14px] border border-info/20 bg-[var(--ui-surface-subtle)] p-3">
              <div className="mb-2 font-medium">参数对照：首板（今日首板） vs 昨日首板</div>
              <ParseConfigExample />
            </div>
            <div className="rounded-[14px] border border-info/20 bg-[var(--ui-surface-subtle)] p-3">
              <div className="mb-2 font-medium">第一次维护，按这 5 步走</div>
              <ol className="list-decimal space-y-1.5 pl-5">
                <li>
                  <strong>找问题：</strong>打开「未识别工作台」，默认按出现次数排序；点条目左侧箭头展开截断样本，看整句策略原文长什么样。
                </li>
                <li>
                  <strong>创建草稿改说法：</strong>整段话只是换个说法时，点「创建草稿并映射」，把未识别片段映射成系统已认识的说法（例如「封板」映射为「涨停」）。像「首板」这种表示条件组合、不能只靠文本替换的，改用「用样本建草稿」再添加句式模板。两种方式都会从当前生效版本复制新草稿，线上生效版本暂时不变。
                </li>
                <li>
                  <strong>保存并测试：</strong>进入「语法版本与编辑」，点「保存并校验」；再点「用此版本测试」，输入样本原句，确认逐句全部识别、命中模板正确；需要的话点「预览命中」看实际选股结果。
                </li>
                <li>
                  <strong>批量回归再发布：</strong>在草稿编辑区点「批量回归」，核对新识别、仍未知、行为变化；确认没有非预期变化后点「发布…」，查看回归报告并确认发布。原生效版本自动归档，可用于回滚。
                </li>
                <li>
                  <strong>收尾：</strong>发布后可回到「未识别工作台」点「重检未识别」更新解决状态；如需撤回，在「语法版本与编辑」对已归档版本点「回滚到此版本」。
                </li>
              </ol>
            </div>
            <div className="grid gap-2 md:grid-cols-2 lg:grid-cols-4">
              <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="font-medium">同义词（最常用）</div>
                <p className="mt-1 text-muted-foreground">
                  整段文字替换，适合“换个说法”。入口：「创建草稿并映射」，或在草稿的「同义词」区添加「原说法 → 替换文本」。
                </p>
              </div>
              <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="font-medium">字段别名</div>
                <p className="mt-1 text-muted-foreground">
                  给条件字段增加自然语言名称（如把「股价」指向 `close`），供模板的 `field` 槽位引用；在「字段别名」区维护。
                </p>
              </div>
              <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="font-medium">句式模板</div>
                <p className="mt-1 text-muted-foreground">
                  整句话结构不固定或要表达条件组合时使用（如「首板」）。`pattern` 是从左到右的槽位（固定词、别名、间隔、捕获、操作符、排除词），`emit` 把捕获值映射为条件；优先级大的先匹配。
                </p>
              </div>
              <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2.5">
                <div className="font-medium">草稿 / 发布 / 回滚</div>
                <p className="mt-1 text-muted-foreground">
                  只有「草稿」可编辑、可删除；「生效中」「已归档」是只读快照，修改需从 active 新建草稿。发布或回滚立即热加载。
                </p>
              </div>
            </div>
            <div className="rounded-md border border-warning/30 bg-warning/5 px-2.5 py-2 text-[11px]">
              <strong>注意：</strong>解析预览、单句测试、批量回归都不记录未识别统计，只有保存/更新策略时才记录；发布前先用测试与批量回归确认，行为变化不是越少越好，要确认是否符合预期；草稿可随时删除，不影响线上生效版本。
            </div>
          </CardContent>
        ) : null}
      </Card>

      <div className="flex w-fit max-w-full flex-wrap gap-1 rounded-full border border-border bg-[var(--ui-surface-subtle)] p-1" data-guide="tabs">
        {TABS.map((t) => {
          const Icon = t.icon
          return (
            <button
              key={t.key}
              type="button"
              onClick={() => setTab(t.key)}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-xs font-medium transition-colors",
                tab === t.key ? "bg-primary text-primary-foreground shadow-[var(--gx-cta-shadow)]" : "text-muted-foreground hover:bg-[var(--ui-surface-hover)] hover:text-foreground"
              )}
            >
              <Icon className="size-3.5" />
              {t.label}
            </button>
          )
        })}
      </div>


      {tab === "unknowns" ? (
        <div className="grid gap-4">
          <Card data-guide="unknowns">
            <CardHeader className="gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CardTitle className="flex items-center gap-2">
                  未识别工作台
                  <span className="text-xs font-normal text-muted-foreground">共 {unknownTotal} 条</span>
                </CardTitle>
                <div className="flex flex-wrap gap-2">
                  <Button type="button" variant="outline" size="sm" onClick={() => void handleRecheck()} disabled={rechecking} data-guide="recheck">
                    {rechecking ? <Loader2 className="animate-spin" /> : <RefreshCw />}
                    重检未识别
                  </Button>
                  <Button type="button" variant="outline" size="sm" onClick={() => void loadUnknowns()} disabled={unknownsLoading}>
                    {unknownsLoading ? <Loader2 className="animate-spin" /> : <RefreshCw />}
                    刷新列表
                  </Button>
                </div>
              </div>
              <p className="text-[11px] text-muted-foreground">
                推荐流程：展开样本 → 创建草稿并映射 → 语法版本中保存校验并测试 → 批量回归 → 发布；未发布的草稿可以删除，不影响线上。
              </p>
              <div className="grid gap-2 md:grid-cols-[minmax(14rem,1fr)_10rem_10rem_10rem]">
                <div className="relative" data-guide="unknown-search">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    value={unknownQuery}
                    onChange={(e) => setUnknownQuery(e.target.value)}
                    placeholder="搜索片段 / 归一化文本"
                    className="pl-8"
                  />
                </div>
                <Select
                  value={unknownStatus}
                  onChange={setUnknownStatus}
                  size="sm"
                  aria-label="状态筛选"
                  options={[
                    { value: "", label: "全部状态" },
                    { value: "open", label: "待处理 open" },
                    { value: "resolved", label: "已解决 resolved" },
                    { value: "ignored", label: "已忽略 ignored" },
                  ]}
                />
                <Select
                  value={unknownVersionFilter}
                  onChange={setUnknownVersionFilter}
                  size="sm"
                  aria-label="语法版本筛选"
                  options={unknownVersionOptions}
                />
                <Select
                  value={unknownSort}
                  onChange={setUnknownSort}
                  size="sm"
                  aria-label="排序"
                  options={[
                    { value: "count_desc", label: "按次数排序（多→少）" },
                    { value: "recent", label: "按最近出现排序" },
                    { value: "fragment", label: "按片段名称排序" },
                  ]}
                />
              </div>
              {recheckResult ? (
                <div className="rounded-md border border-success/30 bg-success/5 px-2.5 py-2 text-xs">
                  重检完成（v{recheckResult.grammar_version}）：检查 {recheckResult.checked} 条，已解决{" "}
                  {recheckResult.resolved.length} 条
                  {recheckResult.resolved.length > 0 ? `：${recheckResult.resolved.join("、")}` : ""}
                </div>
              ) : null}
            </CardHeader>
            <CardContent className="space-y-2">
              {unknownsLoading && unknowns.length === 0 ? (
                <p className="py-6 text-center text-xs text-muted-foreground">加载中…</p>
              ) : sortedUnknowns.length === 0 ? (
                <EmptyState
                  icon={CheckCircle2}
                  title="没有符合条件的未识别片段"
                  description="可以在策略保存后回来查看，或调整筛选条件。"
                />
              ) : (
                sortedUnknowns.map((item) => {
                  const expanded = expandedUnknown === item.normalized
                  const samplesRes = samplesByUnknown[item.normalized]
                  return (
                    <div key={item.normalized} data-unknown-fragment={item.normalized} className="rounded-[16px] border border-border bg-[var(--ui-surface-subtle)]">
                      <div className="flex flex-wrap items-start gap-2 p-3">
                        <button
                          type="button"
                          className="mt-0.5 text-muted-foreground"
                          onClick={() => void toggleUnknownExpanded(item)}
                          aria-label={expanded ? "收起样本" : "展开样本"}
                        >
                          <ChevronRight className={cn("size-4 transition-transform", expanded && "rotate-90")} />
                        </button>
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-medium wrap-anywhere">{item.fragment}</span>
                            <StatusBadge type="unknown" status={item.status} />
                            <span className="rounded-full bg-primary/10 px-2 py-0.5 text-[11px] font-medium text-primary">
                              {item.count} 次
                            </span>
                          </div>
                          {item.normalized !== item.fragment ? (
                            <div className="text-[11px] text-muted-foreground">归一化：{item.normalized}</div>
                          ) : null}
                          <div className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                            <span>首次 {formatTime(item.first_seen)}（v{item.first_grammar_version}）</span>
                            <span>最近 {formatTime(item.last_seen)}（v{item.last_grammar_version}）</span>
                            <span>样本 {item.sample_count} 条</span>
                            {item.resolved_version != null ? <span>解决版本 v{item.resolved_version}</span> : null}
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            data-guide="unknown-map"
                            onClick={() => {
                              setMapTarget(item)
                              setMapTo("")
                            }}
                          >
                            <Wrench /> 创建草稿并映射
                          </Button>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            data-guide="unknown-draft"
                            disabled={creatingDraftFor === item.normalized}
                            onClick={() => void createDraftForUnknown(item)}
                          >
                            {creatingDraftFor === item.normalized ? <Loader2 className="animate-spin" /> : <Plus />}
                            用样本建草稿
                          </Button>
                          {item.status === "ignored" ? (
                            <Button type="button" variant="ghost" size="xs" onClick={() => void updateUnknownStatus(item, "open")}>
                              重新打开
                            </Button>
                          ) : (
                            <Button type="button" variant="ghost" size="xs" onClick={() => void updateUnknownStatus(item, "ignored")}>
                              忽略
                            </Button>
                          )}
                        </div>
                      </div>
                      {expanded ? (
                        <div className="border-t bg-[var(--ui-surface-subtle)] px-3 py-2">
                          {samplesLoading === item.normalized ? (
                            <p className="text-xs text-muted-foreground">加载样本中…</p>
                          ) : samplesRes && samplesRes.samples.length > 0 ? (
                            <div className="space-y-1.5">
                              {samplesRes.samples.map((s, i) => (
                                <div key={`${s.seen_at}-${i}`} className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] px-2 py-1.5">
                                  <div className="wrap-anywhere text-xs">{s.sample_text}</div>
                                  <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
                                    <span>v{s.grammar_version}</span>
                                    <span>{formatTime(s.seen_at)}</span>
                                    <div className="flex-1" />
                                    <Button type="button" variant="ghost" size="xs" onClick={() => applySampleToTest(s.sample_text)}>
                                      作为测试文本
                                    </Button>
                                    <Button
                                      type="button"
                                      variant="ghost"
                                      size="xs"
                                      disabled={creatingDraftFor === item.normalized}
                                      onClick={() => void createDraftForUnknown(item, s.sample_text)}
                                    >
                                      用此样本建草稿
                                    </Button>
                                  </div>
                                </div>
                              ))}
                            </div>
                          ) : (
                            <p className="text-xs text-muted-foreground">暂无保留样本。</p>
                          )}
                        </div>
                      ) : null}
                    </div>
                  )
                })
              )}
            </CardContent>
          </Card>
        </div>
      ) : null}

      {tab === "grammars" ? (
        <div className="grid gap-4 lg:grid-cols-[minmax(17rem,22rem)_minmax(0,1fr)] max-md:gap-3">
          <Card className="h-fit" data-guide="versions">
            <CardHeader className="gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CardTitle className="flex items-center gap-2">
                  语法版本
                  <span className="text-xs font-normal text-muted-foreground">{versions.length} 个</span>
                </CardTitle>
                <Button type="button" size="sm" onClick={() => void createDraftFromActive()} disabled={creatingDraft || !activeVersion}>
                  {creatingDraft ? <Loader2 className="animate-spin" /> : <Plus />}
                  从 active 创建草稿
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-2">
              {versionsLoading && versions.length === 0 ? (
                <p className="py-4 text-center text-xs text-muted-foreground">加载中…</p>
              ) : (
                versions.map((v) => {
                  const detail = versionDetails[v.id]
                  const diff = v.id === activeVersion?.id ? null : diffDefinitions(activeDetail?.definition, detail?.definition)
                  const active = selectedVersionId === v.id
                  return (
                    <div
                      key={v.id}
                      className={cn(
                        "rounded-[16px] border p-2.5 transition-colors",
                        active
                          ? "border-primary/40 bg-[var(--ui-surface-hover)] shadow-[var(--gx-shadow-xs)]"
                          : "border-border bg-[var(--ui-surface-subtle)] hover:bg-[var(--ui-surface-hover)]"
                      )}
                    >
                      <button type="button" className="w-full text-left" onClick={() => setSelectedVersionId(v.id)}>
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium">v{v.version}</span>
                          <StatusBadge type="grammar" status={v.status} />
                          {v.note ? <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{v.note}</span> : null}
                        </div>
                        <div className="mt-1 text-[11px] text-muted-foreground">
                          创建 {formatTime(v.created_at)}
                          {v.published_at ? ` ｜ 发布 ${formatTime(v.published_at)}` : ""}
                        </div>
                        <div className="mt-1 text-[11px] text-muted-foreground">
                          {v.status === "active" ? "当前生效版本" : diffText(diff)}
                        </div>
                      </button>
                      <div className="mt-2 flex flex-wrap gap-1.5">
                        {v.status === "draft" ? (
                          <>
                            <Button type="button" variant="outline" size="xs" onClick={() => void openPublish(v)}>
                              发布…
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              onClick={() => {
                                setTestVersionId(v.id)
                                setTab("test")
                              }}
                            >
                              测试
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              className="text-destructive hover:text-destructive"
                              onClick={() => setDeleteTarget(v)}
                            >
                              <Trash2 /> 删除草稿
                            </Button>
                          </>
                        ) : null}
                        {v.status === "archived" ? (
                          <Button type="button" variant="outline" size="xs" onClick={() => setRollbackTarget(v)}>
                            回滚到此版本
                          </Button>
                        ) : null}
                        {v.status === "active" ? (
                          <Button
                            type="button"
                            variant="ghost"
                            size="xs"
                            onClick={() => {
                              setTestVersionId(v.id)
                              setTab("test")
                            }}
                          >
                            测试
                          </Button>
                        ) : null}
                      </div>
                    </div>
                  )
                })
              )}
            </CardContent>
          </Card>

          <div className="min-w-0 space-y-4">
            {!selectedVersion ? (
              <Card>
                <CardContent className="py-8 text-center text-xs text-muted-foreground">请选择左侧语法版本。</CardContent>
              </Card>
            ) : (
              <>
                <Card>
                  <CardHeader className="gap-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <CardTitle>v{selectedVersion.version}</CardTitle>
                        <StatusBadge type="grammar" status={selectedVersion.status} />
                        {selectedVersion.status === "draft" ? (
                          <span className="text-xs text-muted-foreground">{draftDirty ? "有未保存修改" : "已保存"}</span>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap gap-2" data-guide="grammar-actions">
                        {canEditDraft ? (
                          <>
                            <Button type="button" variant="outline" size="sm" onClick={() => void handleValidateDraft()} disabled={savingDraft} data-guide="save-validate">
                              {savingDraft ? <Loader2 className="animate-spin" /> : <ShieldCheck />}
                              保存并校验
                            </Button>
                            <Button type="button" variant="outline" size="sm" onClick={() => void handleSaveDraft()} disabled={savingDraft}>
                              {savingDraft ? <Loader2 className="animate-spin" /> : <Save />}
                              保存草稿
                            </Button>
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              onClick={() => {
                                setTestVersionId(selectedVersion.id)
                                setTab("test")
                              }}
                            >
                              <FlaskConical /> 用此版本测试
                            </Button>
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              onClick={() => {
                                setRegressionVersionId(selectedVersion.id)
                                setTab("regression")
                              }}
                            >
                              <ShieldCheck /> 批量回归
                            </Button>
                            <Button type="button" size="sm" onClick={() => void openPublish(selectedVersion)} disabled={savingDraft} data-guide="publish-draft">
                              <CheckCircle2 /> 发布…
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              className="text-destructive hover:text-destructive"
                              onClick={() => setDeleteTarget(selectedVersion)}
                            >
                              <Trash2 /> 删除草稿
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              onClick={() => {
                                setTestVersionId(selectedVersion.id)
                                setTab("test")
                              }}
                            >
                              <FlaskConical /> 用此版本测试
                            </Button>
                            {selectedVersion.status === "archived" ? (
                              <Button type="button" size="sm" onClick={() => setRollbackTarget(selectedVersion)}>
                                回滚到此版本
                              </Button>
                            ) : null}
                          </>
                        )}
                      </div>
                    </div>
                    <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] px-2.5 py-2 text-xs">
                      <span className="text-muted-foreground">与 active 差异：</span>
                      {selectedVersion.status === "active" ? "当前生效版本" : diffText(selectedDiff)}
                    </div>
                    <p className="text-[11px] text-muted-foreground">
                      {canEditDraft
                        ? "当前是草稿：可以修改、保存校验、测试、批量回归、发布或删除；发布前不影响线上解析。"
                        : "当前是只读快照（生效中/已归档），不可编辑、不可删除；如需修改请点「从 active 创建草稿」，已归档版本可用于回滚。"}
                    </p>
                    {canEditDraft ? (
                      <div className="grid gap-1">
                        <label className="text-xs text-muted-foreground">版本说明（note）</label>
                        <Input value={draftNote} onChange={(e) => setDraftNote(e.target.value)} placeholder="本次语法改动说明" />
                      </div>
                    ) : selectedVersion.note ? (
                      <div className="text-xs text-muted-foreground">说明：{selectedVersion.note}</div>
                    ) : null}
                    {selectedValidation ? (
                      <div
                        className={cn(
                          "rounded-md border px-2.5 py-2 text-xs",
                          selectedValidation.valid
                            ? "border-success/30 bg-success/5 text-success"
                            : "border-destructive/40 bg-destructive/5 text-destructive"
                        )}
                      >
                        <div className="font-medium">
                          {selectedValidation.valid ? "校验通过" : `校验未通过（${selectedValidation.errors.length} 项）`}
                        </div>
                        {selectedValidation.errors.map((e) => (
                          <div key={e} className="mt-1 wrap-anywhere">
                            · {e}
                          </div>
                        ))}
                        {selectedValidation.warnings.map((w) => (
                          <div key={w} className="mt-1 wrap-anywhere text-warning">
                            · 提示：{w}
                          </div>
                        ))}
                      </div>
                    ) : null}
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <div className="flex flex-wrap items-center gap-2" data-guide="template-json">
                      <span className="text-xs font-medium">草稿 JSON</span>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        onClick={() => {
                          setJsonOpen((prev) => !prev)
                          setJsonText(JSON.stringify(draft ?? {}, null, 2))
                          setJsonError("")
                        }}
                      >
                        {jsonOpen ? "收起 JSON" : "查看 / 导入 JSON"}
                      </Button>
                      <Button type="button" variant="outline" size="xs" onClick={exportJson} disabled={!draft}>
                        导出 JSON
                      </Button>
                    </div>
                    {jsonOpen && draft ? (
                      <div className="space-y-2 rounded-[14px] border border-border bg-[var(--ui-surface-subtle)] p-3">
                        <Textarea
                          className="min-h-64 font-mono text-xs"
                          value={jsonText}
                          onChange={(e) => setJsonText(e.target.value)}
                        />
                        {jsonError ? <p className="text-xs text-destructive">{jsonError}</p> : null}
                        <div className="flex gap-2">
                          <Button type="button" size="xs" variant="outline" disabled={!canEditDraft} onClick={applyJsonToDraft}>
                            应用到草稿
                          </Button>
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            onClick={() => {
                              setJsonText(JSON.stringify(draft, null, 2))
                              setJsonError("")
                            }}
                          >
                            从当前草稿刷新
                          </Button>
                        </div>
                      </div>
                    ) : null}

                    <div className="space-y-2 rounded-[14px] border border-border p-3">
                      <div className="flex items-center justify-between gap-2">
                        <div>
                          <h3 className="text-xs font-medium">字段别名（aliases）</h3>
                          <p className="text-[11px] text-muted-foreground">把自然语言名称指向主应用条件字段；模板中的 field 槽位按这里匹配。</p>
                        </div>
                        {canEditDraft ? (
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() =>
                              updateDraft((def) => {
                                def.aliases = [...(def.aliases ?? []), { phrase: "", target: schema?.fields[0]?.id ?? "" }]
                              })
                            }
                          >
                            <Plus /> 添加别名
                          </Button>
                        ) : null}
                      </div>
                      {(draft?.aliases ?? []).length === 0 ? <p className="text-xs text-muted-foreground">暂无别名。</p> : null}
                      {(draft?.aliases ?? []).map((alias, i) => (
                        <div key={i} className="flex flex-wrap items-center gap-2">
                          <Input
                            className="h-8 min-w-40 flex-1"
                            disabled={!canEditDraft}
                            value={alias.phrase}
                            placeholder="自然语言别名，例如 股价"
                            onChange={(e) =>
                              updateDraft((def) => {
                                def.aliases[i] = { ...def.aliases[i], phrase: e.target.value }
                              })
                            }
                          />
                          <span className="text-xs text-muted-foreground">→</span>
                          <div className="min-w-48">
                            <Select
                              value={alias.target}
                              disabled={!canEditDraft}
                              size="sm"
                              aria-label="别名字段"
                              options={optionsWith(fieldOptions, alias.target)}
                              onChange={(v) =>
                                updateDraft((def) => {
                                  def.aliases[i] = { ...def.aliases[i], target: v }
                                })
                              }
                            />
                          </div>
                          {canEditDraft ? (
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              aria-label="删除别名"
                              onClick={() =>
                                updateDraft((def) => {
                                  def.aliases = def.aliases.filter((_, idx) => idx !== i)
                                })
                              }
                            >
                              <Trash2 />
                            </Button>
                          ) : null}
                        </div>
                      ))}
                    </div>

                    <div className="space-y-2 rounded-[14px] border border-border p-3" data-guide="synonyms">
                      <div className="flex items-center justify-between gap-2">
                        <div>
                          <h3 className="text-xs font-medium">同义词（synonyms）</h3>
                          <p className="text-[11px] text-muted-foreground">先做整段文本替换：把未识别说法替换成系统认识的说法（最常用，简单可靠）。</p>
                        </div>
                        {canEditDraft ? (
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() =>
                              updateDraft((def) => {
                                def.synonyms = [...(def.synonyms ?? []), { from: "", to: "" }]
                              })
                            }
                          >
                            <Plus /> 添加同义词
                          </Button>
                        ) : null}
                      </div>
                      {(draft?.synonyms ?? []).length === 0 ? <p className="text-xs text-muted-foreground">暂无同义词。</p> : null}
                      {(draft?.synonyms ?? []).map((syn, i) => (
                        <div key={i} className="flex flex-wrap items-center gap-2">
                          <Input
                            className="h-8 min-w-40 flex-1"
                            disabled={!canEditDraft}
                            value={syn.from}
                            placeholder="原说法"
                            onChange={(e) =>
                              updateDraft((def) => {
                                def.synonyms[i] = { ...def.synonyms[i], from: e.target.value }
                              })
                            }
                          />
                          <span className="text-xs text-muted-foreground">→</span>
                          <Input
                            className="h-8 min-w-40 flex-1"
                            disabled={!canEditDraft}
                            value={syn.to}
                            placeholder="替换为（可为空表示移除）"
                            onChange={(e) =>
                              updateDraft((def) => {
                                def.synonyms[i] = { ...def.synonyms[i], to: e.target.value }
                              })
                            }
                          />
                          {canEditDraft ? (
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              aria-label="删除同义词"
                              onClick={() =>
                                updateDraft((def) => {
                                  def.synonyms = def.synonyms.filter((_, idx) => idx !== i)
                                })
                              }
                            >
                              <Trash2 />
                            </Button>
                          ) : null}
                        </div>
                      ))}
                    </div>

                    <div className="grid gap-3 rounded-[14px] border border-border p-3 md:grid-cols-2">
                      <div className="grid gap-1">
                        <label className="text-xs font-medium">排除词（exclude_words）</label>
                        <Input
                          disabled={!canEditDraft}
                          value={(draft?.exclude_words ?? []).join(" | ")}
                          placeholder="多个词用 | 分隔"
                          onChange={(e) =>
                            updateDraft((def) => {
                              def.exclude_words = e.target.value
                                .split("|")
                                .map((s) => s.trim())
                                .filter(Boolean)
                            })
                          }
                        />
                      </div>
                      <div className="grid gap-1">
                        <label className="text-xs font-medium">总览示例（每行一条）</label>
                        <Textarea
                          rows={2}
                          disabled={!canEditDraft}
                          value={(draft?.examples ?? []).join("\n")}
                          onChange={(e) =>
                            updateDraft((def) => {
                              def.examples = e.target.value
                                .split("\n")
                                .map((s) => s.trim())
                                .filter(Boolean)
                            })
                          }
                        />
                      </div>
                    </div>

                    <div className="space-y-2 rounded-[14px] border border-border p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2" data-guide="template-head">
                        <h3 className="text-xs font-medium">句式模板（templates）</h3>
                        <div className="flex items-center gap-2">
                          <span className="text-[11px] text-muted-foreground">{draft?.templates.length ?? 0} 个模板</span>
                          {canEditDraft ? (
                            <Button type="button" variant="outline" size="xs" onClick={addTemplate} data-guide="add-template">
                              <Plus /> 添加模板
                            </Button>
                          ) : null}
                        </div>
                      </div>
                      <div className="max-h-64 space-y-1.5 overflow-y-auto rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2">
                        {(draft?.templates ?? []).map((tpl, index) => {
                          const selected = tpl.id === selectedTemplate?.id
                          return (
                            <div
                              key={`${tpl.id}-${index}`}
                              className={cn(
                                "flex items-center gap-2 rounded-[12px] border px-2 py-1.5 text-xs",
                                selected ? "border-primary/40 bg-[var(--ui-surface-hover)]" : "border-border bg-[var(--ui-surface-subtle)]"
                              )}
                            >
                              <button type="button" className="min-w-0 flex-1 text-left" onClick={() => setSelectedTemplateId(tpl.id)}>
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="font-medium">{tpl.id}</span>
                                  <span className="text-[11px] text-muted-foreground">优先级 {tpl.priority ?? 100}</span>
                                  {tpl.enabled === false ? (
                                    <span className="rounded bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[10px] text-muted-foreground">停用</span>
                                  ) : null}
                                </div>
                                <div className="text-[11px] text-muted-foreground">
                                  {tpl.category || "未分类"} ｜ 槽位 {tpl.pattern?.length ?? 0} ｜ 输出 {tpl.emit?.length ?? 0}
                                </div>
                              </button>
                              {canEditDraft ? (
                                <>
                                  <Button type="button" variant="ghost" size="icon-xs" disabled={index === 0} onClick={() => moveTemplate(index, -1)} aria-label="上移模板">
                                    <ArrowUp />
                                  </Button>
                                  <Button type="button" variant="ghost" size="icon-xs" disabled={index === (draft?.templates.length ?? 1) - 1} onClick={() => moveTemplate(index, 1)} aria-label="下移模板">
                                    <ArrowDown />
                                  </Button>
                                </>
                              ) : null}
                            </div>
                          )
                        })}
                      </div>
                      {selectedTemplate ? (
                        <div className="space-y-2 border-t pt-3" data-guide="template-editor">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-xs text-muted-foreground">当前编辑：{selectedTemplate.id}</span>
                            {canEditDraft ? (
                              <Button type="button" variant="ghost" size="xs" onClick={removeSelectedTemplate} className="text-destructive">
                                <Trash2 /> 删除模板
                              </Button>
                            ) : null}
                          </div>
                          <TemplateEditor
                            template={selectedTemplate}
                            readOnly={!canEditDraft}
                            schema={schema}
                            operatorOptions={operatorOptions}
                            onChange={patchSelectedTemplate}
                          />
                        </div>
                      ) : (
                        <p className="text-xs text-muted-foreground">请选择一个模板或添加模板。</p>
                      )}
                    </div>
                  </CardContent>
                </Card>
              </>
            )}
          </div>
        </div>
      ) : null}

      {tab === "test" ? (
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)]">
          <Card data-guide="test-panel">
            <CardHeader>
              <CardTitle className="flex items-center gap-2">单句 / 样本测试</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs text-muted-foreground">测试版本</span>
                <div className="min-w-48">
                  <Select
                    value={effectiveTestId != null ? String(effectiveTestId) : ""}
                    disabled={testVersionOptions.length === 0}
                    size="sm"
                    aria-label="测试语法版本"
                    options={testVersionOptions}
                    onChange={(v) => {
                      setTestVersionId(Number(v))
                      setTestResult(null)
                      setPreviewResult(null)
                    }}
                  />
                </div>
                <span className="text-[11px] text-muted-foreground">测试不写入未识别统计</span>
              </div>
              <Textarea
                rows={4}
                value={testText}
                onChange={(e) => setTestText(e.target.value)}
                placeholder="输入策略正文，例如：昨日的涨停，主板，非ST，股价低于25，当日开盘价大于3个点"
              />
              <div className="flex flex-wrap gap-2">
                <Button type="button" onClick={() => void runSingleTest()} disabled={testing || !effectiveTestId}>
                  {testing ? <Loader2 className="animate-spin" /> : <FlaskConical />}
                  测试解析
                </Button>
                {testText ? (
                  <Button type="button" variant="ghost" onClick={() => setTestText("")}>
                    清空
                  </Button>
                ) : null}
              </div>
              {testError ? (
                <div className="rounded-md border border-destructive/40 bg-destructive/5 px-2.5 py-2 text-xs text-destructive">
                  {testError}
                </div>
              ) : null}
              {testResult ? (
                <div className="space-y-3 border-t pt-3">
                  <div className="flex flex-wrap items-center gap-2 text-xs">
                    <span className="font-medium">测试结果（语法 v{testResult.grammar_version}）</span>
                    {testResult.warnings.length === 0 ? (
                      <span className="inline-flex items-center gap-1 text-success">
                        <CheckCircle2 className="size-3.5" /> 全部识别
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1 text-warning">
                        <AlertTriangle className="size-3.5" /> 未识别 {testResult.warnings.length} 处
                      </span>
                    )}
                  </div>
                  {testResult.warnings.length > 0 ? (
                    <div className="rounded-md border border-warning/30 bg-warning/5 px-2.5 py-2 text-xs text-warning">
                      未识别：{testResult.warnings.map(stripWarning).join("；")}
                    </div>
                  ) : null}
                  <div className="space-y-1.5">
                    <div className="text-xs font-medium">逐句识别</div>
                    {testResult.clauses.map((clause, idx) => (
                      <ClauseView key={`${clause.normalized}-${idx}`} clause={clause} schema={schema} />
                    ))}
                  </div>
                  <div className="space-y-1.5">
                    <div className="text-xs font-medium">生成条件与说明</div>
                    {testResult.ir.conditions.length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {testResult.ir.conditions.map((c, i) => (
                          <span key={i} className="rounded-[10px] border border-border bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px]">
                            {conditionText(c, schema)}
                          </span>
                        ))}
                      </div>
                    ) : (
                      <p className="text-xs text-muted-foreground">未生成条件。</p>
                    )}
                    {testResult.explanation.length > 0 ? (
                      <p className="text-[11px] text-muted-foreground">{testResult.explanation.join(" ｜ ")}</p>
                    ) : null}
                  </div>
                </div>
              ) : null}
            </CardContent>
          </Card>

          <Card data-guide="preview-panel">
            <CardHeader>
              <CardTitle className="flex items-center gap-2">命中预览</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <p className="text-xs text-muted-foreground">
                使用上方测试生成的条件调用主应用现有筛选预览；不写任何表。
              </p>
              <div className="flex flex-wrap items-end gap-2">
                <div className="w-44">
                  <DatePicker value={previewDate} onChange={setPreviewDate} mode="entry" tradingOnly />
                </div>
                <Button
                  type="button"
                  onClick={() => void runPreview()}
                  disabled={previewing || !testResult || testResult.ir.conditions.length === 0}
                >
                  {previewing ? <Loader2 className="animate-spin" /> : <FlaskConical />}
                  预览命中
                </Button>
              </div>
              {previewError ? (
                <div className="rounded-md border border-destructive/40 bg-destructive/5 px-2.5 py-2 text-xs text-destructive">
                  {previewError}
                </div>
              ) : null}
              {previewResult ? (
                <div className="space-y-2 border-t pt-3 text-sm">
                  <div className="flex flex-wrap items-center gap-3 text-xs">
                    <span>
                      命中 <span className="font-semibold tabular-nums">{previewResult.total_picks}</span> 只
                    </span>
                    <span className="text-error">涨停 {previewResult.limit_up_count}</span>
                    <span className="text-warning">炸板 {previewResult.failed_limit_count}</span>
                    <span className="text-muted-foreground">{previewResult.date}</span>
                  </div>
                  {previewResult.picks.length > 0 ? (
                    <div className="rounded-[12px] border border-border bg-[var(--ui-surface-subtle)] p-2 text-xs">
                      {previewResult.picks.slice(0, 12).map((p) => `${p.name}(${p.code})`).join("、")}
                      {previewResult.picks.length > 12 ? " …" : ""}
                    </div>
                  ) : (
                    <p className="text-xs text-muted-foreground">当日无命中股票。</p>
                  )}
                </div>
              ) : (
                <p className="text-xs text-muted-foreground">先运行单句测试，再点击「预览命中」。</p>
              )}
            </CardContent>
          </Card>
        </div>
      ) : null}

      {tab === "regression" ? (
        <Card data-guide="regression-panel">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">批量回归</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-56">
                <label className="mb-1 block text-xs text-muted-foreground">对比版本（基准为当前 active）</label>
                <Select
                  value={effectiveRegressionId != null ? String(effectiveRegressionId) : ""}
                  disabled={regressionVersionOptions.length === 0}
                  aria-label="回归语法版本"
                  options={regressionVersionOptions}
                  onChange={(v) => {
                    setRegressionVersionId(Number(v))
                    setRegressionReport(null)
                    setRegressionSources(null)
                  }}
                />
              </div>
              <Button type="button" onClick={() => void runBatchRegression()} disabled={regressionLoading || !effectiveRegressionId}>
                {regressionLoading ? <Loader2 className="animate-spin" /> : <FlaskConical />}
                运行批量回归
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">
              语料来自主应用现有策略正文、历史修订正文与 parser 未识别样本；用所选版本与 active 版本对比，不写未识别统计。
            </p>
            {regressionError ? (
              <div className="rounded-md border border-destructive/40 bg-destructive/5 px-2.5 py-2 text-xs text-destructive">
                {regressionError}
              </div>
            ) : null}
            {regressionReport ? (
              <div className="border-t pt-3">
                <RegressionReportView report={regressionReport} sources={regressionSources} />
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">点击运行后显示新识别 / 仍未知 / 行为变化报告。</p>
            )}
          </CardContent>
        </Card>
      ) : null}

      <Dialog open={!!publishTarget} onOpenChange={(open) => !open && !publishing && setPublishTarget(null)}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>发布语法版本 v{publishTarget?.version}</DialogTitle>
            <DialogDescription>
              发布前回归报告（草稿对比当前 active）。确认后 parser 热加载新版本；历史策略 IR 与回测结果不会自动改写。
            </DialogDescription>
          </DialogHeader>
          <div className="max-h-[60vh] overflow-y-auto pr-1">
            {publishLoading ? (
              <div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
                <Loader2 className="animate-spin" /> 正在生成回归报告…
              </div>
            ) : publishError ? (
              <div className="rounded-md border border-destructive/40 bg-destructive/5 px-2.5 py-2 text-xs text-destructive">
                {publishError}
              </div>
            ) : publishReport ? (
              <RegressionReportView report={publishReport} sources={publishSources} />
            ) : null}
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setPublishTarget(null)} disabled={publishing}>
              取消
            </Button>
            <Button type="button" onClick={() => void confirmPublish()} disabled={publishing || publishLoading || !!publishError || !publishReport}>
              {publishing ? <Loader2 className="animate-spin" /> : <CheckCircle2 />}
              确认发布 v{publishTarget?.version}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!mapTarget} onOpenChange={(open) => !open && !mapping && setMapTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>用未识别样本创建草稿并映射</DialogTitle>
            <DialogDescription>
              从当前 active 版本复制草稿，并添加一条同义词映射；保存后可在语法版本中测试、批量回归并发布，发布前不影响线上解析。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <div>
              <div className="text-xs text-muted-foreground">未识别片段（归一化）</div>
              <code className="mt-1 block rounded bg-[var(--ui-surface-subtle)] px-2 py-1 text-xs">{mapTarget?.normalized}</code>
            </div>
            <div className="grid gap-1">
              <label className="text-xs text-muted-foreground">映射为可识别说法</label>
              <Input value={mapTo} onChange={(e) => setMapTo(e.target.value)} placeholder="例如：昨日未涨停 / 非ST / 股价低于25元" />
            </div>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setMapTarget(null)} disabled={mapping}>
              取消
            </Button>
            <Button type="button" onClick={() => void confirmQuickMap()} disabled={mapping || !mapTo.trim()}>
              {mapping ? <Loader2 className="animate-spin" /> : <Wrench />}
              创建草稿并添加映射
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!rollbackTarget} onOpenChange={(open) => !open && !activating && setRollbackTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>回滚到 v{rollbackTarget?.version}？</AlertDialogTitle>
            <AlertDialogDescription>
              将把当前 active 版本归档，并激活 v{rollbackTarget?.version}。parser 会立即热加载；不会改写已有策略 IR 与回测结果。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={activating}>取消</AlertDialogCancel>
            <AlertDialogAction onClick={() => void confirmRollback()} disabled={activating}>
              {activating ? <Loader2 className="animate-spin" /> : null}
              确认回滚
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={!!deleteTarget} onOpenChange={(open) => !open && !deletingDraft && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除草稿 v{deleteTarget?.version}？</AlertDialogTitle>
            <AlertDialogDescription>
              仅删除这份尚未发布的草稿，不影响当前生效版本；已发布/已归档版本不会也不能删除，它们作为不可变快照保留用于回滚。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingDraft}>取消</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmDeleteDraft()} disabled={deletingDraft}>
              {deletingDraft ? <Loader2 className="animate-spin" /> : <Trash2 />}
              确认删除草稿
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ParseGuideTour open={tourOpen} steps={guideSteps} onClose={closeTour} onTabChange={setTab} />
    </div>
  )
}

function ClauseView({
  clause,
  schema,
}: {
  clause: ParseClause
  schema: ReturnType<typeof useIRSchema>["schema"]
}) {
  const recognized = clause.status === "recognized"
  return (
    <div
      className={cn(
        "rounded-md border px-2.5 py-2 text-xs",
        recognized ? "border-success/30 bg-success/5" : "border-warning/30 bg-warning/5"
      )}
    >
      <div className="flex flex-wrap items-center gap-1.5">
        {recognized ? (
          <CheckCircle2 className="size-3.5 text-success" />
        ) : (
          <CircleAlert className="size-3.5 text-warning" />
        )}
        <span className="font-medium">{clause.raw}</span>
        <span className="ml-auto text-[11px] text-muted-foreground">
          {recognized ? `命中模板 ${clause.rule_id ?? "—"}` : `未识别（${clause.reason || "no_template"}）`}
        </span>
      </div>
      {recognized && clause.conditions.length > 0 ? (
        <div className="mt-1.5 flex flex-wrap gap-1.5">
          {clause.conditions.map((c: StrategyCondition, i: number) => (
            <span key={i} className="rounded-[10px] border border-border bg-[var(--ui-surface-subtle)] px-1.5 py-0.5 text-[11px]">
              {conditionText(c, schema)}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  )
}

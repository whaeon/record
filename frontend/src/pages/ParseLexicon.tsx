import { useCallback, useEffect, useMemo, useState } from "react"
import { BookMarked, Loader2, RefreshCw } from "lucide-react"
import {
  listParseLexicon,
  listParseUnknowns,
  saveParseLexicon,
  setParseUnknownStatus,
  type ParseLexiconEntry,
  type ParseUnknown,
} from "@/api/parse"
import { parseStrategy, type ParsedStrategy, type StrategyIR } from "@/api/strategies"
import { getMarketOverview } from "@/api/market"
import { DatePicker } from "@/components/date-picker"
import { StrategyIREditor } from "@/components/strategy-ir-editor"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
import { explainIR } from "@/lib/strategy-ir"
import { useIRSchema } from "@/hooks/use-ir-schema"
import type { IRSchema } from "@/api/ir"
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"

const EMPTY_IR: StrategyIR = { version: 1, logic: "and", conditions: [] }

const RECOGNITION_GROUPS: {
  title: string
  items: { examples: string[]; result: string }[]
}[] = [
  {
    title: "区间振幅",
    items: [
      {
        examples: ["最近10个交易日区间振幅大于15%", "近10日区间最高价超过区间最低价15%"],
        result: "10 日区间振幅 > 15%",
      },
    ],
  },
  {
    title: "开盘与涨停",
    items: [
      { examples: ["开盘涨幅大于3个点", "开盘高于3%"], result: "开盘涨幅 > 3%" },
      { examples: ["开盘不等于涨停价", "开盘非涨停"], result: "开盘未涨停" },
      { examples: ["昨日涨停", "昨日未涨停", "昨天没涨停"], result: "昨日涨停状态" },
    ],
  },
  {
    title: "排除与板块",
    items: [
      { examples: ["非ST", "排除ST", "ST不要"], result: "剔除 ST" },
      { examples: ["非次新", "不要新股", "排除次新"], result: "上市 ≥ 60 个交易日" },
      { examples: ["主板", "仅主板", "只看沪市主板"], result: "限定主板" },
      { examples: ["创业板", "科创板", "北交所"], result: "限定对应板块" },
    ],
  },
  {
    title: "市值、价格与涨幅",
    items: [
      {
        examples: ["自由流通市值大于20亿小于150亿", "流通市值 20-150 亿"],
        result: "流通市值区间",
      },
      { examples: ["股价低于25元", "价格不超过25元"], result: "股价 ≤ 25 元" },
      { examples: ["涨幅大于5%", "涨跌幅超过5个点"], result: "涨幅 > 5%" },
    ],
  },
  {
    title: "连板与振幅",
    items: [
      { examples: ["连板小于3", "连板数不超过2"], result: "连板数条件" },
      { examples: ["振幅5%-15%", "振幅在5到15个点"], result: "当日振幅区间" },
    ],
  },
]

const BUILTIN_SYNONYMS: { from: string; to: string }[] = [
  { from: "封板 / 涨停板 / 涨板", to: "涨停" },
  { from: "高开", to: "开盘涨幅" },
  { from: "开盘价", to: "开盘" },
  { from: "收盘价 / 价格", to: "股价" },
  { from: "自由流通市值 / 流通盘", to: "流通市值" },
  { from: "涨跌幅", to: "涨幅" },
  { from: "连板数 / 几连板", to: "连板" },
  { from: "特别处理 / st", to: "ST" },
  { from: "次新股 / 新股", to: "次新" },
  { from: "日线", to: "移除" },
]

function mappingSummary(entry: ParseLexiconEntry, schema?: IRSchema | null): string {
  try {
    const m = JSON.parse(entry.mapping) as {
      to?: string
      conditions?: StrategyIR["conditions"]
    }
    if (entry.kind === "synonym") return `替换为「${m.to ?? ""}」`
    return explainIR({ version: 1, logic: "and", conditions: m.conditions ?? [] }, schema).join("；")
  } catch {
    return entry.mapping
  }
}

export default function ParseLexiconPage() {
  const { schema: irSchema } = useIRSchema()
  const initialDate = lastTradingDayOnOrBefore(todayISO())
  const [unknowns, setUnknowns] = useState<ParseUnknown[]>([])
  const [lexicon, setLexicon] = useState<ParseLexiconEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [previewDate, setPreviewDate] = useState(initialDate)

  const [synonymFor, setSynonymFor] = useState<ParseUnknown | null>(null)
  const [synonymTo, setSynonymTo] = useState("")
  const [clauseFor, setClauseFor] = useState<ParseUnknown | null>(null)
  const [clausePhrase, setClausePhrase] = useState("")
  const [clauseIR, setClauseIR] = useState<StrategyIR>(EMPTY_IR)
  const [saving, setSaving] = useState(false)

  const [replayText, setReplayText] = useState("")
  const [replayDate, setReplayDate] = useState(initialDate)
  const [replay, setReplay] = useState<ParsedStrategy | null>(null)
  const [replaying, setReplaying] = useState(false)

  // The calendar's latest trading day can be today before today's bars are
  // collected; use the latest day that actually holds market data so preview
  // and replay work right away.
  useEffect(() => {
    let cancelled = false
    const fallback = lastTradingDayOnOrBefore(todayISO())
    getMarketOverview()
      .then((overview) => {
        if (cancelled || !overview.date) return
        setPreviewDate((prev) => (prev === fallback ? overview.date : prev))
        setReplayDate((prev) => (prev === fallback ? overview.date : prev))
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [u, l] = await Promise.all([listParseUnknowns(200), listParseLexicon()])
      setUnknowns(u)
      setLexicon(l)
    } catch (err) {
      toastApiError(err, "加载解析词条失败")
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const newUnknowns = useMemo(
    () => unknowns.filter((u) => u.status !== "mapped" && u.status !== "ignored"),
    [unknowns]
  )
  const enabledCustom = useMemo(() => lexicon.filter((e) => e.enabled), [lexicon])
  const disabledCustomCount = lexicon.length - enabledCustom.length

  async function ignore(u: ParseUnknown) {
    try {
      await setParseUnknownStatus(u.normalized, "ignored")
      toast.success("已忽略")
      await load()
    } catch (err) {
      toastApiError(err, "忽略失败")
    }
  }

  async function saveSynonym() {
    if (!synonymFor || !synonymTo.trim()) return
    setSaving(true)
    try {
      const saved = await saveParseLexicon({
        phrase: synonymFor.fragment,
        kind: "synonym",
        mapping: JSON.stringify({ to: synonymTo.trim() }),
        unknown: synonymFor.normalized,
      })
      setLexicon((prev) => [saved, ...prev.filter((e) => e.id !== saved.id)])
      toast.success("已保存同义词，并加入可识别词条")
      setSynonymFor(null)
      setSynonymTo("")
      await load()
    } catch (err) {
      toastApiError(err, "保存同义词失败")
    } finally {
      setSaving(false)
    }
  }

  async function saveClause() {
    if (!clauseFor) return
    if (clauseIR.conditions.length === 0) {
      toast.error("至少添加一个条件")
      return
    }
    setSaving(true)
    try {
      const saved = await saveParseLexicon({
        phrase: clausePhrase.trim() || clauseFor.fragment,
        kind: "clause",
        mapping: JSON.stringify({ conditions: clauseIR.conditions }),
        unknown: clauseFor.normalized,
      })
      setLexicon((prev) => [saved, ...prev.filter((e) => e.id !== saved.id)])
      toast.success("已保存整句映射，并加入可识别词条")
      setClauseFor(null)
      setClauseIR(EMPTY_IR)
      await load()
    } catch (err) {
      toastApiError(err, "保存映射失败")
    } finally {
      setSaving(false)
    }
  }

  async function runReplay() {
    if (!replayText.trim()) {
      toast.error("请输入策略内容")
      return
    }
    setReplaying(true)
    try {
      setReplay(await parseStrategy(replayText, replayDate))
    } catch (err) {
      toastApiError(err, "回放失败")
    } finally {
      setReplaying(false)
    }
  }

  return (
    <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <BookMarked className="size-5" />
          <h1 className="text-lg font-semibold">解析词条</h1>
        </div>
        <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
          <RefreshCw className={loading ? "animate-spin" : ""} />
          刷新
        </Button>
      </div>

      <p className="text-sm text-muted-foreground">
        策略内容解析不出来的说法会记录在这里；补成词条后，之后解析同一说法即可识别。保存策略不受未识别内容影响。
      </p>

      {loading ? (
        <ListSkeleton rows={5} />
      ) : (
        <>
          <div className="overflow-hidden rounded-xl bg-card ring-1 ring-foreground/10">
            <div className="flex items-center gap-2 border-b px-3 py-2">
              <span className="text-xs font-medium">未识别片段</span>
              <span className="text-[11px] text-muted-foreground">
                共 {newUnknowns.length} 条未处理 · 按出现次数排序
              </span>
            </div>
            {newUnknowns.length === 0 ? (
              <p className="px-3 py-4 text-xs text-muted-foreground">没有待处理的未识别片段。</p>
            ) : (
              <div className="divide-y">
                {newUnknowns.map((u) => (
                  <div key={u.normalized} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
                    <span className="font-medium">{u.fragment}</span>
                    <span className="tabular-nums text-muted-foreground">{u.count} 次</span>
                    <span className="text-muted-foreground">最近 {u.last_seen.replace("T", " ").slice(0, 16)}</span>
                    {u.sample_detail ? (
                      <span className="max-w-[320px] truncate text-muted-foreground" title={u.sample_detail}>
                        例：{u.sample_detail}
                      </span>
                    ) : null}
                    <div className="flex-1" />
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      onClick={() => {
                        setSynonymFor(u)
                        setSynonymTo("")
                      }}
                    >
                      映射为同义词
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      onClick={() => {
                        setClauseFor(u)
                        setClausePhrase(u.fragment)
                        setClauseIR(EMPTY_IR)
                      }}
                    >
                      映射为条件
                    </Button>
                    <Button type="button" variant="ghost" size="xs" onClick={() => void ignore(u)}>
                      忽略
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="overflow-hidden rounded-xl bg-card ring-1 ring-foreground/10">
            <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
              <span className="text-xs font-medium">现在可被识别的</span>
              <span className="text-[11px] text-muted-foreground">
                内置 {RECOGNITION_GROUPS.length} 类说法 · {BUILTIN_SYNONYMS.length} 组同义词
                {enabledCustom.length > 0 ? ` · 自定义 ${enabledCustom.length} 条` : ""}
              </span>
            </div>
            <div className="space-y-4 px-3 py-3">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2 text-[11px] font-medium text-muted-foreground">
                  <span>已维护词条（生效中）</span>
                  <span className="font-normal">新增映射保存后会自动出现在这里</span>
                  {disabledCustomCount > 0 ? (
                    <span className="font-normal">· 另有 {disabledCustomCount} 条已停用，不参与识别</span>
                  ) : null}
                </div>
                {enabledCustom.length === 0 ? (
                  <p className="rounded-md border border-dashed px-2.5 py-2 text-[11px] text-muted-foreground">
                    暂无自定义词条；从上方未识别片段保存映射后会出现在这里。
                  </p>
                ) : (
                  <div className="divide-y rounded-md border border-border/60">
                    {enabledCustom.map((e) => (
                      <div key={e.id} className="flex flex-wrap items-center gap-2 px-2.5 py-2 text-xs">
                        <span className="font-medium">{e.phrase}</span>
                        <span className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">
                          {e.kind === "synonym" ? "同义词" : "整句条件"}
                        </span>
                        <span className="min-w-0 max-w-[520px] truncate text-muted-foreground" title={mappingSummary(e, irSchema)}>
                          {mappingSummary(e, irSchema)}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              <div className="space-y-1.5 border-t border-border/50 pt-3">
                <div className="text-[11px] font-medium text-muted-foreground">内置识别说法</div>
                <div className="grid gap-3 lg:grid-cols-2">
                  {RECOGNITION_GROUPS.map((group) => (
                    <div key={group.title} className="space-y-1.5">
                      <div className="text-[11px] font-medium text-muted-foreground">{group.title}</div>
                      <div className="grid gap-1.5">
                        {group.items.map((item) => (
                          <div key={item.result} className="rounded-md border border-border/60 bg-muted/15 px-2.5 py-2 text-xs">
                            <div className="flex flex-wrap gap-1">
                              {item.examples.map((example) => (
                                <span key={example} className="rounded bg-card px-1.5 py-0.5 text-[11px]">
                                  {example}
                                </span>
                              ))}
                            </div>
                            <div className="mt-1 text-[11px] text-muted-foreground">→ {item.result}</div>
                          </div>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              <div className="space-y-1.5 border-t border-border/50 pt-3">
                <div className="text-[11px] font-medium text-muted-foreground">内置同义词</div>
                <div className="flex flex-wrap gap-1.5">
                  {BUILTIN_SYNONYMS.map((pair) => (
                    <span key={pair.from} className="rounded border border-border/60 bg-muted/15 px-1.5 py-1 text-[11px]">
                      {pair.from} <span className="text-muted-foreground">→</span> {pair.to}
                    </span>
                  ))}
                </div>
                <div className="text-[11px] text-muted-foreground">
                  数字支持中文写法（如「二十亿」「五连板」）自动转换，标点全角/半角与大小写自动归一。
                </div>
              </div>
            </div>
          </div>

          <div className="space-y-3 rounded-xl bg-card px-3 py-3 ring-1 ring-foreground/10">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-medium">回放验证</span>
              <span className="text-[11px] text-muted-foreground">
                用当前词条重新解析一段策略内容，确认能识别
              </span>
              <div className="flex-1" />
              <DatePicker value={replayDate} onChange={setReplayDate} mode="entry" tradingOnly={false} compact />
              <Button type="button" size="xs" onClick={() => void runReplay()} disabled={replaying}>
                {replaying ? <Loader2 className="animate-spin" /> : null}
                解析
              </Button>
            </div>
            <Textarea
              value={replayText}
              onChange={(e) => setReplayText(e.target.value)}
              rows={3}
              placeholder="例如：小盘股,非ST,股价低于30元"
              className="text-sm"
            />
            {replay ? (
              <div className="space-y-1.5 rounded-md border bg-muted/20 px-2.5 py-2 text-xs">
                <div className="flex flex-wrap gap-1.5">
                  {replay.explanation.length > 0 ? (
                    replay.explanation.map((c) => (
                      <span key={c} className="rounded border bg-card px-1.5 py-0.5">
                        {c}
                      </span>
                    ))
                  ) : (
                    <span className="text-amber-600 dark:text-amber-400">未识别任何条件</span>
                  )}
                </div>
                {replay.warnings.length > 0 ? (
                  <p className="text-amber-600 dark:text-amber-400">
                    未识别：{replay.warnings.map((w) => w.replace(/^未识别：/, "")).join("；")}
                  </p>
                ) : null}
                <p className="text-muted-foreground">
                  命中 {replay.preview.total_picks} 只 · 涨停 {replay.preview.limit_up_count} · 炸板{" "}
                  {replay.preview.failed_limit_count}
                </p>
              </div>
            ) : null}
          </div>
        </>
      )}

      <Dialog open={synonymFor !== null} onOpenChange={(open) => !open && setSynonymFor(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>映射为同义词</DialogTitle>
            <DialogDescription>
              把「{synonymFor?.fragment}」当作哪个已支持的词？例如「封板」映射为「涨停」。
            </DialogDescription>
          </DialogHeader>
          <Input
            value={synonymTo}
            onChange={(e) => setSynonymTo(e.target.value)}
            placeholder="替换为，例如：流通市值"
          />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setSynonymFor(null)}>
              取消
            </Button>
            <Button type="button" onClick={() => void saveSynonym()} disabled={saving || !synonymTo.trim()}>
              {saving ? <Loader2 className="animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={clauseFor !== null} onOpenChange={(open) => !open && setClauseFor(null)}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>映射为条件</DialogTitle>
            <DialogDescription>
              把整句「{clauseFor?.fragment}」映射为一组筛选条件；之后解析到这句就自动展开。右上方可切换预览日期并查看命中。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs text-muted-foreground">触发短语</span>
              <Input
                value={clausePhrase}
                onChange={(e) => setClausePhrase(e.target.value)}
                placeholder="触发短语"
                className="h-8 max-w-xs"
              />
            </div>
            <div className="flex flex-wrap items-center justify-end gap-2">
              <span className="text-[11px] text-muted-foreground">预览日期</span>
              <DatePicker
                value={previewDate}
                onChange={setPreviewDate}
                mode="entry"
                tradingOnly={false}
                compact
              />
            </div>
            <StrategyIREditor value={clauseIR} onChange={setClauseIR} previewDate={previewDate} />
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setClauseFor(null)}>
              取消
            </Button>
            <Button
              type="button"
              onClick={() => void saveClause()}
              disabled={saving || clauseIR.conditions.length === 0}
            >
              {saving ? <Loader2 className="animate-spin" /> : null}
              保存映射
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

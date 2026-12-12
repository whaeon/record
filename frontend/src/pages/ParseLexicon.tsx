import { useCallback, useEffect, useMemo, useState } from "react"
import { BookMarked, Loader2, RefreshCw, Trash2 } from "lucide-react"
import {
  deleteParseLexicon,
  listParseLexicon,
  listParseUnknowns,
  saveParseLexicon,
  setParseLexiconEnabled,
  setParseUnknownStatus,
  type ParseLexiconEntry,
  type ParseUnknown,
} from "@/api/parse"
import { parseStrategy, type ParsedStrategy, type StrategyIR } from "@/api/strategies"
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
import { toastApiError } from "@/lib/notify"
import { toast } from "sonner"

const EMPTY_IR: StrategyIR = { version: 1, logic: "and", conditions: [] }

function mappingSummary(entry: ParseLexiconEntry): string {
  try {
    const m = JSON.parse(entry.mapping) as {
      to?: string
      conditions?: StrategyIR["conditions"]
    }
    if (entry.kind === "synonym") return `替换为「${m.to ?? ""}」`
    return explainIR({ version: 1, logic: "and", conditions: m.conditions ?? [] }).join("；")
  } catch {
    return entry.mapping
  }
}

export default function ParseLexiconPage() {
  const previewDate = lastTradingDayOnOrBefore(todayISO())
  const [unknowns, setUnknowns] = useState<ParseUnknown[]>([])
  const [lexicon, setLexicon] = useState<ParseLexiconEntry[]>([])
  const [loading, setLoading] = useState(true)

  const [synonymFor, setSynonymFor] = useState<ParseUnknown | null>(null)
  const [synonymTo, setSynonymTo] = useState("")
  const [clauseFor, setClauseFor] = useState<ParseUnknown | null>(null)
  const [clausePhrase, setClausePhrase] = useState("")
  const [clauseIR, setClauseIR] = useState<StrategyIR>(EMPTY_IR)
  const [saving, setSaving] = useState(false)

  const [replayText, setReplayText] = useState("")
  const [replayDate, setReplayDate] = useState(previewDate)
  const [replay, setReplay] = useState<ParsedStrategy | null>(null)
  const [replaying, setReplaying] = useState(false)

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
      await saveParseLexicon({
        phrase: synonymFor.fragment,
        kind: "synonym",
        mapping: JSON.stringify({ to: synonymTo.trim() }),
        unknown: synonymFor.normalized,
      })
      toast.success("已保存同义词")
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
      await saveParseLexicon({
        phrase: clausePhrase.trim() || clauseFor.fragment,
        kind: "clause",
        mapping: JSON.stringify({ conditions: clauseIR.conditions }),
        unknown: clauseFor.normalized,
      })
      toast.success("已保存整句映射")
      setClauseFor(null)
      setClauseIR(EMPTY_IR)
      await load()
    } catch (err) {
      toastApiError(err, "保存映射失败")
    } finally {
      setSaving(false)
    }
  }

  async function toggle(entry: ParseLexiconEntry) {
    try {
      await setParseLexiconEnabled(entry.id, !entry.enabled)
      await load()
    } catch (err) {
      toastApiError(err, "切换失败")
    }
  }

  async function remove(entry: ParseLexiconEntry) {
    try {
      await deleteParseLexicon(entry.id)
      toast.success("已删除")
      await load()
    } catch (err) {
      toastApiError(err, "删除失败")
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
            <div className="flex items-center gap-2 border-b px-3 py-2">
              <span className="text-xs font-medium">已维护词条</span>
              <span className="text-[11px] text-muted-foreground">{lexicon.length} 条</span>
            </div>
            {lexicon.length === 0 ? (
              <p className="px-3 py-4 text-xs text-muted-foreground">还没有自定义词条。</p>
            ) : (
              <div className="divide-y">
                {lexicon.map((e) => (
                  <div key={e.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
                    <span className="font-medium">{e.phrase}</span>
                    <span className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">
                      {e.kind === "synonym" ? "同义词" : "整句条件"}
                    </span>
                    <span className="min-w-0 max-w-[420px] truncate text-muted-foreground" title={mappingSummary(e)}>
                      {mappingSummary(e)}
                    </span>
                    <div className="flex-1" />
                    <Button type="button" variant="ghost" size="xs" onClick={() => void toggle(e)}>
                      {e.enabled ? "停用" : "启用"}
                    </Button>
                    <Button type="button" variant="ghost" size="xs" onClick={() => void remove(e)}>
                      <Trash2 />
                      删除
                    </Button>
                  </div>
                ))}
              </div>
            )}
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
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>映射为条件</DialogTitle>
            <DialogDescription>
              把整句「{clauseFor?.fragment}」映射为一组筛选条件；之后解析到这句就自动展开。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Input
              value={clausePhrase}
              onChange={(e) => setClausePhrase(e.target.value)}
              placeholder="触发短语"
            />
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

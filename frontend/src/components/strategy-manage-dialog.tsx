import { useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from "react"
import { ClipboardList, Ellipsis, GripVertical, History, Loader2, Plus, Search, Trash2 } from "lucide-react"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { toast } from "sonner"
import {
  createStrategy,
  deleteStrategy,
  listRevisions,
  listStrategies,
  reorderStrategies,
  setStrategyActive,
  updateStrategy,
  DEFAULT_STRATEGY_PARAMS,
  compileParamsToIR,
  parseStrategy,
  type ParsedStrategy,
  type Strategy,
  type StrategyIR,
  type StrategyParams,
  type StrategyRevision,
} from "@/api/strategies"
import { ApiError } from "@/lib/http"
import { toastApiError } from "@/lib/notify"
import { EmptyState } from "@/components/empty-state"
import { ListSkeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { StrategyIREditor } from "@/components/strategy-ir-editor"
import { conditionText, explainIR } from "@/lib/strategy-ir"
import { useIRSchema } from "@/hooks/use-ir-schema"
import { lastTradingDayOnOrBefore, todayISO } from "@/lib/date"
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
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"

function formatDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString("zh-CN", { hour12: false })
}

function summarize(text: string, max = 60): string {
  const t = text.replace(/\s+/g, " ").trim()
  if (t.length <= max) return t
  return `${t.slice(0, max)}...`
}

function moveItem(list: Strategy[], from: number, to: number): Strategy[] {
  if (from === to || from < 0 || to < 0 || from >= list.length || to >= list.length) return list
  const next = [...list]
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  return next
}

export function StrategyManageDialog({
  open,
  onOpenChange,
  onChanged,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onChanged?: () => void
}) {
  const { schema: irSchema } = useIRSchema()
  const [strategies, setStrategies] = useState<Strategy[]>([])
  const [loading, setLoading] = useState(false)
  const [reordering, setReordering] = useState(false)
  const [toggling, setToggling] = useState(false)
  const dragFrom = useRef<number | null>(null)

  const [strategySearch, setStrategySearch] = useState("")
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const [isCreating, setIsCreating] = useState(false)
  const [editorOpen, setEditorOpen] = useState(false)

  const [name, setName] = useState("")
  const [detail, setDetail] = useState("")
  const [params, setParams] = useState<StrategyParams>(DEFAULT_STRATEGY_PARAMS)
  const [ir, setIr] = useState<StrategyIR>(() => compileParamsToIR(DEFAULT_STRATEGY_PARAMS))
  // true only when the user manually changes the advanced IR editor; parser
  // preview results are re-parsed by the backend on save with record=true so
  // unknown fragments are recorded at save time (not on preview).
  const [irEdited, setIrEdited] = useState(false)
  const [parsed, setParsed] = useState<ParsedStrategy | null>(null)
  const [savedWarnings, setSavedWarnings] = useState<{ id: number; warnings: string[] } | null>(null)
  const [parsing, setParsing] = useState(false)
  const previewDate = lastTradingDayOnOrBefore(todayISO())
  const [note, setNote] = useState("")
  const [saving, setSaving] = useState(false)

  const [pendingDelete, setPendingDelete] = useState<Strategy | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [pendingDeactivate, setPendingDeactivate] = useState<Strategy | null>(null)

  const [historyFor, setHistoryFor] = useState<Strategy | null>(null)
  const [revisions, setRevisions] = useState<StrategyRevision[]>([])
  const [loadingRevisions, setLoadingRevisions] = useState(false)

  const empty = strategies.length === 0
  const searching = strategySearch.trim() !== ""
  const canDrag = !searching && strategies.length > 1 && !reordering
  const filteredStrategies = useMemo(() => {
    const q = strategySearch.trim().toLowerCase()
    if (!q) return strategies
    return strategies.filter((s) => s.name.toLowerCase().includes(q))
  }, [strategies, strategySearch])

  const selected = useMemo(
    () => strategies.find((s) => s.id === selectedId) ?? null,
    [strategies, selectedId]
  )

  // 切换选中的策略时载入其当前内容，避免输入过程中被无关刷新覆盖。
  const selectedKey = isCreating ? null : (selected?.id ?? null)
  useEffect(() => {
    if (isCreating || !selected) return
    setName(selected.name)
    setDetail(selected.current_detail)
    setParams(selected.params ?? DEFAULT_STRATEGY_PARAMS)
    setIr(
      selected.ir?.conditions?.length
        ? selected.ir
        : compileParamsToIR(selected.params ?? DEFAULT_STRATEGY_PARAMS)
    )
    setParsed(null)
    setIrEdited(false)
    setNote("")
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedKey, isCreating])

  function resetCreateForm() {
    setName("")
    setDetail("")
    setParams(DEFAULT_STRATEGY_PARAMS)
    setIr(compileParamsToIR(DEFAULT_STRATEGY_PARAMS))
    setIrEdited(false)
    setParsed(null)
    setSavedWarnings(null)
    setNote("")
  }

  function refreshStrategies(notify = false) {
    return listStrategies().then((list) => {
      setStrategies(list)
      if (notify) onChanged?.()
      return list
    })
  }

  useEffect(() => {
    if (!open) return
    let cancelled = false
    setLoading(true)
    setEditorOpen(false)
    listStrategies()
      .then((list) => {
        if (cancelled) return
        setStrategies(list)
        setStrategySearch("")
        setIsCreating(list.length === 0)
        setSelectedId(list[0]?.id ?? null)
      })
      .catch((err: unknown) => {
        if (!cancelled) toastApiError(err, "加载交易策略失败")
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open])

  function startCreate() {
    setEditorOpen(true)
    setIsCreating(true)
    setSelectedId(null)
    resetCreateForm()
  }

  function selectStrategy(s: Strategy) {
    setEditorOpen(true)
    setIsCreating(false)
    setSelectedId(s.id)
    setSavedWarnings(null)
  }

  async function onParse() {
    if (!detail.trim()) {
      toast.error("请先填写策略内容")
      return
    }
    setParsing(true)
    try {
      const res = await parseStrategy(detail.trim(), previewDate)
      setParsed(res)
      setIr(res.ir)
      setIrEdited(false)
      if (res.warnings.length > 0) {
        toast.warning("部分内容未识别，请查看解析结果")
      }
    } catch (err) {
      toastApiError(err, "解析策略内容失败")
    } finally {
      setParsing(false)
    }
  }

  async function onSave(e: FormEvent) {
    e.preventDefault()
    const trimmedName = name.trim()
    const trimmedDetail = detail.trim()
    if (!trimmedName) {
      toast.error("请填写交易策略名称")
      return
    }
    if (!trimmedDetail) {
      toast.error("策略内容不能为空")
      return
    }
    if (strategies.some((s) => s.id !== selectedId && s.name === trimmedName)) {
      toast.error("交易策略名称已存在")
      return
    }
    setSaving(true)
    try {
      if (isCreating || !selected) {
        const created = await createStrategy({
          name: trimmedName,
          current_detail: trimmedDetail,
          params,
          ir: irEdited && ir.conditions.length > 0 ? ir : undefined,
        })
        const warnings = created.warnings ?? []
        setSavedWarnings({ id: created.id, warnings })
        await refreshStrategies(true)
        setIsCreating(false)
        setSelectedId(created.id)
        if (warnings.length > 0) {
          toast.warning("部分内容未识别，已记录，不影响保存")
        } else {
          toast.success("已创建交易策略")
        }
      } else {
        const updated = await updateStrategy(selected.id, {
          name: trimmedName,
          current_detail: trimmedDetail,
          params,
          ir: irEdited && ir.conditions.length > 0 ? ir : undefined,
          note: note.trim(),
        })
        // Show what the server actually stored: when the prose was re-parsed
        // on save, the panel must reflect the new conditions and any
        // unrecognized fragments returned by the parser service.
        const warnings = updated.warnings ?? []
        setSavedWarnings({ id: updated.id, warnings })
        setName(updated.name)
        setDetail(updated.current_detail)
        setParams(updated.params ?? DEFAULT_STRATEGY_PARAMS)
        setIr(updated.ir?.conditions?.length ? updated.ir : { version: 1, logic: "and", conditions: [] })
        setIrEdited(false)
        setParsed(null)
        await refreshStrategies(true)
        setNote("")
        if (warnings.length > 0) {
          toast.warning("部分内容未识别，已记录，不影响保存")
        } else {
          toast.success("已保存")
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        toast.error("交易策略名称已存在")
      } else {
        toastApiError(err, "保存失败", () => void onSave(e))
      }
    } finally {
      setSaving(false)
    }
  }

  async function openHistory(s: Strategy) {
    setHistoryFor(s)
    setLoadingRevisions(true)
    setRevisions([])
    try {
      const list = await listRevisions(s.id)
      setRevisions(list)
    } catch (err) {
      toastApiError(err, "加载改动记录失败", () => void openHistory(s))
    } finally {
      setLoadingRevisions(false)
    }
  }

  async function onConfirmDeactivate() {
    if (!pendingDeactivate) return
    setToggling(true)
    try {
      await setStrategyActive(pendingDeactivate.id, false)
      toast.success("已停用交易策略")
      setPendingDeactivate(null)
      await refreshStrategies(true)
    } catch (err) {
      toastApiError(err, "停用失败")
    } finally {
      setToggling(false)
    }
  }

  async function onActivate(s: Strategy) {
    setToggling(true)
    try {
      await setStrategyActive(s.id, true)
      toast.success("已启用交易策略")
      await refreshStrategies(true)
    } catch (err) {
      toastApiError(err, "启用失败")
    } finally {
      setToggling(false)
    }
  }

  async function persistOrder(list: Strategy[]) {
    setReordering(true)
    try {
      await reorderStrategies(list.map((s) => s.id))
      onChanged?.()
    } catch (err) {
      toastApiError(err, "调整顺序失败", () => void persistOrder(list))
      await refreshStrategies()
    } finally {
      setReordering(false)
    }
  }

  function onDragStart(e: DragEvent<HTMLButtonElement>, index: number) {
    if (!canDrag) {
      e.preventDefault()
      return
    }
    dragFrom.current = index
    e.dataTransfer.effectAllowed = "move"
    e.dataTransfer.setData("text/plain", String(strategies[index]?.id ?? ""))
  }

  function onDragOver(e: DragEvent<HTMLLIElement>) {
    if (!canDrag) return
    e.preventDefault()
    e.dataTransfer.dropEffect = "move"
  }

  function onDrop(e: DragEvent<HTMLLIElement>, toIndex: number) {
    e.preventDefault()
    const from = dragFrom.current
    dragFrom.current = null
    if (!canDrag || from == null) return
    const next = moveItem(strategies, from, toIndex)
    if (next === strategies) return
    setStrategies(next)
    void persistOrder(next)
  }

  async function onConfirmDelete() {
    if (!pendingDelete) return
    setDeleting(true)
    try {
      await deleteStrategy(pendingDelete.id)
      toast.success("已删除交易策略")
      if (selectedId === pendingDelete.id) {
        setSelectedId(null)
        setIsCreating(true)
        resetCreateForm()
      }
      setPendingDelete(null)
      const list = await refreshStrategies(true)
      if (list.length > 0 && selectedId === pendingDelete.id) {
        setSelectedId(list[0].id)
        setIsCreating(false)
      }
    } catch (err) {
      toastApiError(err, "删除失败")
    } finally {
      setDeleting(false)
    }
  }

  const formMode = isCreating || !selected ? "create" : "edit"
  const activeSavedWarnings =
    savedWarnings && savedWarnings.id === selected?.id ? savedWarnings.warnings : []

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="flex! h-[min(92vh,46rem)] max-h-[92vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-5xl max-md:h-[calc(100dvh-1rem)] max-md:max-h-[calc(100dvh-1rem)]">
          <DialogHeader className="shrink-0 gap-1 border-b px-5 pt-5 pb-4 max-md:px-3 max-md:pt-4 max-md:pb-3">
            <DialogTitle className="text-lg">策略管理</DialogTitle>
            <p className="text-xs text-muted-foreground">
              选择策略即可编辑，拖动手柄可调整展示顺序。
            </p>
          </DialogHeader>

          <div className="grid min-h-0 flex-1 grid-cols-1 md:grid-cols-[minmax(16rem,1fr)_minmax(0,2fr)]">
            <div className={`${editorOpen ? "hidden md:flex" : "flex"} min-h-0 min-w-0 flex-col gap-3 bg-muted/20 p-4 max-md:p-3 md:border-r`}>

              <div className="flex shrink-0 items-center gap-2">
                <div className="relative min-w-0 flex-1">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    value={strategySearch}
                    onChange={(e) => setStrategySearch(e.target.value)}
                    placeholder="按名称搜索"
                    className="h-9 pl-8"
                    aria-label="搜索交易策略"
                  />
                </div>
                <Button type="button" size="sm" disabled={loading || saving} onClick={startCreate} className="h-9 shrink-0">
                  <Plus className="size-4" />
                  新建
                </Button>
              </div>

              <div className="flex shrink-0 items-center justify-between text-xs text-muted-foreground">
                <span>共 {filteredStrategies.length} 个策略</span>
                {searching ? <span>搜索时不可拖拽排序</span> : null}
              </div>

              <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain pr-1">
                {loading ? (
                  <ListSkeleton rows={5} />
                ) : empty ? (
                  <EmptyState
                    icon={ClipboardList}
                    title="暂无交易策略"
                    description="点击上方「新建」创建第一个策略。"
                  />
                ) : filteredStrategies.length === 0 ? (
                  <EmptyState
                    icon={Search}
                    title="未找到匹配的策略"
                    description="换个关键词，或清空搜索查看全部。"
                  />
                ) : (
                  <ul className="grid gap-2">
                    {filteredStrategies.map((s, index) => {
                      const active = !isCreating && s.id === selectedId
                      return (
                        <li
                          key={s.id}
                          onDragOver={onDragOver}
                          onDrop={(e) => onDrop(e, index)}
                          className={`flex items-start gap-2 rounded-lg border p-2.5 transition-colors ${
                            active ? "border-primary/60 bg-primary/5" : "hover:bg-muted/50"
                          }`}
                        >
                          {canDrag ? (
                            <button
                              type="button"
                              className="mt-1 shrink-0 cursor-grab text-muted-foreground/70 active:cursor-grabbing"
                              draggable
                              aria-label={`拖拽调整 ${s.name} 的顺序`}
                              onDragStart={(e) => onDragStart(e, index)}
                              onDragEnd={() => {
                                dragFrom.current = null
                              }}
                            >
                              <GripVertical className="size-4" />
                            </button>
                          ) : null}
                          <button
                            type="button"
                            disabled={saving}
                            aria-current={active ? "true" : undefined}
                            onClick={() => selectStrategy(s)}
                            className="min-w-0 flex-1 text-left"
                          >
                            <span className="flex items-center gap-1.5">
                              <span className="min-w-0 wrap-anywhere font-medium">{s.name}</span>
                              <span className={`shrink-0 rounded px-1 py-0.5 text-[10px] ${s.is_active ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400" : "bg-muted text-muted-foreground"}`}>
                                {s.is_active ? "已启用" : "已停用"}
                              </span>
                            </span>
                            <span className="mt-0.5 block wrap-anywhere text-xs text-muted-foreground">
                              {summarize(s.current_detail)}
                            </span>
                            <span className="mt-1 block text-[11px] text-muted-foreground/80">
                              最后修改 {formatDateTime(s.updated_at)}
                            </span>
                          </button>
                          <DropdownMenu modal={false}>
                            <DropdownMenuTrigger asChild>
                              <Button type="button" variant="ghost" size="icon-sm" disabled={saving} aria-label={`${s.name}的更多操作`}>
                                <Ellipsis className="size-4" />
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuItem disabled={toggling} onSelect={() => (s.is_active ? setPendingDeactivate(s) : void onActivate(s))}>
                                <span className={`size-2 rounded-full ${s.is_active ? "bg-emerald-500" : "bg-muted-foreground/40"}`} />
                                {s.is_active ? "停用策略" : "启用策略"}
                              </DropdownMenuItem>
                              <DropdownMenuItem onSelect={() => void openHistory(s)}><History />改动记录</DropdownMenuItem>
                              <DropdownMenuItem variant="destructive" onSelect={() => setPendingDelete(s)}><Trash2 />删除策略</DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </li>
                      )
                    })}
                  </ul>
                )}
              </div>
            </div>

            <div className={`${editorOpen ? "flex" : "hidden md:flex"} min-h-0 min-w-0 flex-col`}>
              <div className="shrink-0 px-5 pt-3 max-md:px-3 md:hidden">
                <Button type="button" variant="ghost" size="sm" disabled={saving} onClick={() => setEditorOpen(false)}>
                  ← 返回策略列表
                </Button>
              </div>
              <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 px-5 pt-4 max-md:px-3 max-md:pt-3">
                <div className="min-w-0">
                  <h3 className="truncate text-sm font-medium">
                    {formMode === "create" ? "新建交易策略" : `编辑 · ${selected?.name ?? ""}`}
                  </h3>
                  <p className="text-xs text-muted-foreground">
                    {formMode === "create"
                      ? "填写名称与策略说明，并按需设置下方选股条件。"
                      : `创建于 ${selected ? formatDateTime(selected.created_at) : "-"}`}
                  </p>
                </div>
                {formMode === "edit" && selected ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={toggling}
                    onClick={() =>
                      selected.is_active ? setPendingDeactivate(selected) : void onActivate(selected)
                    }
                  >
                    {selected.is_active ? "停用该策略" : "启用该策略"}
                  </Button>
                ) : null}
              </div>

              <form className="flex min-h-0 flex-1 flex-col" onSubmit={onSave}>
                <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-4 max-md:px-3 max-md:py-3">
                  <div className="grid gap-4">
                    <div className="grid gap-1.5">
                      <Label htmlFor="strategy-name">策略名称</Label>
                      <Input
                        id="strategy-name"
                        value={name}
                        onChange={(e) => setName(e.target.value)}
                        placeholder="例如：强势首板回封"
                      />
                    </div>
                    <div className="grid gap-1.5">
                      <Label htmlFor="strategy-detail">策略内容</Label>
                      <Textarea
                        id="strategy-detail"
                        value={detail}
                        onChange={(e) => {
                          setDetail(e.target.value)
                          // 文本变了，旧的 IR 不再代表这段内容：清空，保存时由
                          // 后端按新文本重新解析，避免把旧条件写回去。
                          setParsed(null)
                          setSavedWarnings(null)
                          setIrEdited(false)
                          setIr({ version: 1, logic: "and", conditions: [] })
                        }}
                        placeholder="用文字描述策略逻辑、适用场景与观察要点，内容不可为空。"
                        rows={5}
                      />
                    </div>
                    <div className="space-y-2 rounded-lg border p-3">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-xs font-medium">解析与试算</span>
                        <span className="text-[11px] text-muted-foreground">
                          按策略内容解析成系统条件；当日有数据时同时试算命中
                        </span>
                        <div className="flex-1" />
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          onClick={() => void onParse()}
                          disabled={parsing}
                        >
                          {parsing ? <Loader2 className="animate-spin" /> : null}
                          解析内容
                        </Button>
                      </div>

                      {parsed ? (
                        <div className="space-y-2">
                          <div className="flex flex-wrap gap-1.5">
                            {parsed.preview.status === "computed" && parsed.preview.funnel && parsed.preview.funnel.length > 0
                              ? parsed.preview.funnel.map((step, i) => (
                                  <span
                                    key={`${step.field}-${i}`}
                                    className="inline-flex items-center gap-1 rounded border bg-muted/40 px-1.5 py-0.5 text-[11px]"
                                  >
                                    {step.explain || parsed.explanation[i] || conditionText(step, irSchema)}
                                    <span className="font-semibold tabular-nums">{step.count}</span>
                                    <span className="text-muted-foreground">只</span>
                                  </span>
                                ))
                              : parsed.explanation.map((c) => (
                                  <span key={c} className="rounded border bg-muted/40 px-1.5 py-0.5 text-[11px]">
                                    {c}
                                  </span>
                                ))}
                          </div>
                          {parsed.warnings.length > 0 ? (
                            <p className="text-[11px] text-amber-600 dark:text-amber-400">
                              未识别：{parsed.warnings.map((w) => w.replace(/^未识别：/, "")).join("；")}
                              （仅提示，保存时记录，不影响保存）
                            </p>
                          ) : null}
                          {parsed.explanation.length === 0 ? (
                            <p className="text-[11px] text-amber-600 dark:text-amber-400">
                              未识别出任何条件，保存后该策略不会选出股票；可改写内容或展开高级条件编辑。
                            </p>
                          ) : null}
                          {parsed.preview.status === "computed" ? (
                            <>
                              <div className="flex flex-wrap items-center gap-3 text-xs">
                                <span>
                                  命中 <span className="font-semibold tabular-nums">{parsed.preview.total_picks}</span> 只
                                </span>
                                <span className="text-red-600 dark:text-red-400">
                                  涨停 {parsed.preview.limit_up_count}
                                </span>
                                <span className="text-amber-600 dark:text-amber-400">
                                  炸板 {parsed.preview.failed_limit_count}
                                </span>
                              </div>
                              {parsed.preview.picks.length > 0 ? (
                                <p className="text-[11px] text-muted-foreground">
                                  {parsed.preview.picks
                                    .slice(0, 10)
                                    .map((p) => `${p.name}(${p.code})`)
                                    .join("、")}
                                  {parsed.preview.picks.length > 10 ? "…" : ""}
                                </p>
                              ) : null}
                            </>
                          ) : (
                            <p className="text-[11px] text-muted-foreground">
                              {parsed.preview.message || "暂未试算，仅展示解析出的条件。"}
                            </p>
                          )}
                        </div>
                      ) : ir.conditions.length > 0 ? (
                        <div className="space-y-2">
                          <div className="space-y-1">
                            <p className="text-[11px] text-muted-foreground">已保存的条件</p>
                            <div className="flex flex-wrap gap-1.5">
                              {explainIR(ir, irSchema).map((c) => (
                                <span key={c} className="rounded border bg-muted/40 px-1.5 py-0.5 text-[11px]">
                                  {c}
                                </span>
                              ))}
                            </div>
                          </div>
                          {activeSavedWarnings.length > 0 ? (
                            <p className="text-[11px] text-amber-600 dark:text-amber-400">
                              保存时未识别：{activeSavedWarnings.map((w) => w.replace(/^未识别：/, "")).join("；")}
                              （已记录，不影响保存）
                            </p>
                          ) : null}
                        </div>
                      ) : activeSavedWarnings.length > 0 ? (
                        <p className="text-[11px] text-amber-600 dark:text-amber-400">
                          保存时未识别：{activeSavedWarnings.map((w) => w.replace(/^未识别：/, "")).join("；")}
                          （已记录；未识别出任何条件，保存后该策略不会选出股票）
                        </p>
                      ) : (
                        <p className="text-[11px] text-muted-foreground">
                          还没有解析结果；点「解析并试算」或直接保存（保存时会自动解析）。
                        </p>
                      )}

                      <details className="rounded-md border bg-muted/10 px-2 py-1.5">
                        <summary className="cursor-pointer text-[11px] text-muted-foreground">
                          高级：手动调整条件
                        </summary>
                        <div className="mt-2">
                          <StrategyIREditor
                            value={ir}
                            onChange={(next) => {
                              setIr(next)
                              setIrEdited(true)
                              setParsed(null)
                            }}
                            previewDate={previewDate}
                          />
                        </div>
                      </details>
                    </div>
                    {formMode === "edit" ? (
                      <div className="grid gap-1.5">
                        <Label htmlFor="strategy-note">本次改动说明（可选）</Label>
                        <Input
                          id="strategy-note"
                          value={note}
                          onChange={(e) => setNote(e.target.value)}
                          placeholder="仅内容变化时写入改动记录"
                        />
                      </div>
                    ) : null}
                  </div>
                </div>
                <div className="flex shrink-0 items-center justify-between gap-2 border-t bg-muted/30 px-5 py-3 max-md:flex-col max-md:items-stretch max-md:px-3">
                  <span className="text-xs text-muted-foreground">
                    {formMode === "create" ? "创建后自动出现在录入选项" : "修改内容会在改动记录中留痕"}
                  </span>
                  <div className="flex gap-2">
                    {formMode === "edit" ? (
                      <Button
                        type="button"
                        variant="outline"
                        onClick={() => {
                          if (!selected) return
                          setName(selected.name)
                          setDetail(selected.current_detail)
                          setParams(selected.params ?? DEFAULT_STRATEGY_PARAMS)
                          setIr(
                            selected.ir?.conditions?.length
                              ? selected.ir
                              : compileParamsToIR(selected.params ?? DEFAULT_STRATEGY_PARAMS)
                          )
                          setIrEdited(false)
                          setNote("")
                        }}
                      >
                        还原
                      </Button>
                    ) : (
                      <Button type="button" variant="outline" onClick={resetCreateForm}>
                        清空
                      </Button>
                    )}
                    <Button type="submit" disabled={saving}>
                      {saving ? "保存中..." : formMode === "create" ? "创建策略" : "保存修改"}
                    </Button>
                  </div>
                </div>
              </form>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={pendingDeactivate !== null}
        onOpenChange={(open) => !open && setPendingDeactivate(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>确认停用交易策略</AlertDialogTitle>
            <AlertDialogDescription>
              历史指标保留，但不再出现在录入选项
              {pendingDeactivate ? `（${pendingDeactivate.name}）` : ""}。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={toggling}>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={toggling}
              onClick={(e) => {
                e.preventDefault()
                void onConfirmDeactivate()
              }}
            >
              {toggling ? "停用中..." : "确认停用"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={pendingDelete !== null} onOpenChange={(open) => !open && setPendingDelete(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>确认删除交易策略</AlertDialogTitle>
            <AlertDialogDescription>
              将永久删除该策略的所有指标和改动记录
              {pendingDelete ? `（${pendingDelete.name}）` : ""}。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault()
                void onConfirmDelete()
              }}
            >
              {deleting ? "删除中..." : "确认删除"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <Dialog open={historyFor !== null} onOpenChange={(open) => !open && setHistoryFor(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>改动记录{historyFor ? ` · ${historyFor.name}` : ""}</DialogTitle>
          </DialogHeader>
          {loadingRevisions ? (
            <ListSkeleton rows={3} />
          ) : revisions.length === 0 ? (
            <EmptyState icon={History} title="暂无改动记录" description="修改策略内容后会在此留下版本。" />
          ) : (
            <ol className="relative grid max-h-[60vh] gap-4 overflow-auto border-l pl-4">
              {revisions.map((rev) => (
                <li key={rev.id} className="grid gap-1">
                  <div className="text-sm font-medium">{formatDateTime(rev.changed_at)}</div>
                  {rev.note ? <p className="text-sm text-muted-foreground">{rev.note}</p> : null}
                  <details className="rounded-lg border bg-muted/30 p-2">
                    <summary className="cursor-pointer text-sm text-muted-foreground">
                      查看内容快照
                    </summary>
                    <pre className="mt-2 whitespace-pre-wrap break-words font-mono text-xs text-foreground">
                      {rev.detail}
                    </pre>
                  </details>
                </li>
              ))}
            </ol>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}

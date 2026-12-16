import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react"
import { ArrowLeft, ArrowRight, Check, Copy, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { cn } from "cn"

export type ParseGuideTab = "unknowns" | "grammars" | "test" | "regression"

export type ParseGuideStep = {
  title: string
  body: ReactNode
  /** Optional concrete example rendered in a code-like block. */
  example?: ReactNode
  /** When set, the example block gets a copy button for this text. */
  copyText?: string
  /** CSS selector of the element to highlight. Omit for a centered step. */
  target?: string
  /** Switch the page tab before locating the target. */
  tab?: ParseGuideTab
  placement?: "top" | "bottom" | "left" | "right"
}

type Rect = { top: number; left: number; width: number; height: number }
type Size = { width: number; height: number }

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), Math.max(min, max))
}

function rectOf(el: Element): Rect {
  const r = el.getBoundingClientRect()
  return { top: r.top, left: r.left, width: r.width, height: r.height }
}

function viewportSize(): Size {
  if (typeof window === "undefined") return { width: 1280, height: 800 }
  return { width: window.innerWidth, height: window.innerHeight }
}

function ParamRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[5.75rem_minmax(0,1fr)] gap-2">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words text-foreground">{children}</dd>
    </div>
  )
}

export function ParseConfigExample() {
  const [mode, setMode] = useState<"first" | "prev">("first")
  const isFirst = mode === "first"

  return (
    <div className="space-y-2" data-guide="config-example">
      <div className="flex gap-1 rounded-md border bg-muted/40 p-1">
        <button
          type="button"
          aria-pressed={isFirst}
          onClick={() => setMode("first")}
          className={cn(
            "flex-1 rounded px-2 py-1 text-[11px] font-medium transition-colors",
            isFirst ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"
          )}
        >
          首板（今日首板）
        </button>
        <button
          type="button"
          aria-pressed={!isFirst}
          onClick={() => setMode("prev")}
          className={cn(
            "flex-1 rounded px-2 py-1 text-[11px] font-medium transition-colors",
            !isFirst ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"
          )}
        >
          昨日首板
        </button>
      </div>

      <div className="rounded-md border border-sky-500/20 bg-background/70 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <span className="text-[11px] font-medium text-foreground">{isFirst ? "首板（今日首板）" : "昨日首板"}</span>
          <span className="rounded-full bg-emerald-500/10 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
            现在就能配：只加模板
          </span>
        </div>
        <p className="mt-1 text-[11px] text-muted-foreground">
          {isFirst ? "语义：今日涨停 且 今日连板数 = 1" : "语义：昨日涨停 且 昨日连板数 = 1"}
        </p>

        {isFirst ? (
          <dl className="mt-2 space-y-1.5 rounded border bg-muted/20 p-2 text-[11px] leading-5">
            <ParamRow label="模板 ID">
              <code>shouban_first_board</code>
            </ParamRow>
            <ParamRow label="分类 / 优先级">
              <code>连板与振幅</code> / <code>100</code>；勾选<strong>启用</strong>
            </ParamRow>
            <ParamRow label="句式槽位">
              <code>pattern[0]</code>：固定词 <code>literal</code> → <code>首板</code>
            </ParamRow>
            <ParamRow label="emit 字段">
              <code>emit[0]</code>：<strong>连板数</strong>（<code>consecutive_count</code>）
            </ParamRow>
            <ParamRow label="操作符 / 值">
              <strong>等于</strong>（<code>eq</code>） / <code>1</code>
            </ParamRow>
            <ParamRow label="窗口 / 转换">
              窗口留空 / 值转换选「无」
            </ParamRow>
            <ParamRow label="emit JSON">
              <code className="block rounded bg-background/70 px-1.5 py-1 break-all">{'{"field":"consecutive_count","op":"eq","value":1}'}</code>
            </ParamRow>
            <ParamRow label="示例">
              <code>首板</code>；<code>首板，非ST，股价低于25</code>
            </ParamRow>
          </dl>
        ) : (
          <>
            <dl className="mt-2 space-y-1.5 rounded border bg-muted/20 p-2 text-[11px] leading-5">
              <ParamRow label="模板 ID">
                <code>zuori_shouban</code>
              </ParamRow>
              <ParamRow label="分类 / 优先级">
                <code>连板与振幅</code> / <code>110</code>（高于「首板」的 100，否则会被子串「首板」先匹配）；勾选<strong>启用</strong>
              </ParamRow>
              <ParamRow label="句式槽位">
                <code>pattern[0]</code>：固定词 <code>literal</code> → <code>昨日首板</code>
              </ParamRow>
              <ParamRow label="emit 字段">
                <code>emit[0]</code>：<strong>昨日连板数</strong>（<code>prev_consecutive_count</code>）
              </ParamRow>
              <ParamRow label="操作符 / 值">
                <strong>等于</strong>（<code>eq</code>） / <code>1</code>
              </ParamRow>
              <ParamRow label="窗口 / 转换">
                窗口留空 / 值转换选「无」
              </ParamRow>
              <ParamRow label="emit JSON">
                <code className="block rounded bg-background/70 px-1.5 py-1 break-all">{'{"field":"prev_consecutive_count","op":"eq","value":1}'}</code>
              </ParamRow>
              <ParamRow label="示例">
                <code>昨日首板</code>；<code>昨日首板，非ST</code>
              </ParamRow>
            </dl>
            <p className="mt-2 text-[11px] leading-5 text-muted-foreground">
              字段说明：<code>prev_consecutive_count</code> 取自上一交易日 <code>limit_pool</code> 涨停行的 <code>consecutive_count</code>；昨日未涨停或上游未提供该值按缺失处理（条件不满足）。
            </p>
          </>
        )}
      </div>

      {isFirst ? (
        <div className="rounded-md border border-emerald-500/25 bg-emerald-500/[0.04] p-2 text-[11px] leading-5">
          <div className="font-medium text-foreground">配好后对比（用测试框验证）</div>
          <div className="mt-1 text-muted-foreground">
            输入：<span className="font-mono text-foreground">首板，非ST，股价低于25</span>
          </div>
          <div className="mt-1">
            配之前：<span className="text-amber-600 dark:text-amber-400">未识别 1 处（首板）</span>；ST = 否、股价(元) ≤ 25 仍能识别
          </div>
          <div>
            配之后：<span className="text-emerald-600 dark:text-emerald-400">全部识别</span> →{" "}
            <span className="font-mono text-foreground">连板数 = 1</span>、
            <span className="font-mono text-foreground">ST = 否</span>、
            <span className="font-mono text-foreground">股价(元) ≤ 25</span>
          </div>
        </div>
      ) : (
        <div className="rounded-md border border-emerald-500/25 bg-emerald-500/[0.04] p-2 text-[11px] leading-5">
          <div className="font-medium text-foreground">配好后对比（用测试框验证）</div>
          <div className="mt-1 text-muted-foreground">
            输入：<span className="font-mono text-foreground">昨日首板，非ST</span>
          </div>
          <div className="mt-1">
            配之前：<span className="text-amber-600 dark:text-amber-400">未识别 1 处（昨日首板）</span>；ST = 否仍能识别
          </div>
          <div>
            配之后：<span className="text-emerald-600 dark:text-emerald-400">全部识别</span> →{" "}
            <span className="font-mono text-foreground">昨日连板数 = 1</span>、
            <span className="font-mono text-foreground">ST = 否</span>
          </div>
          <p className="mt-1 text-muted-foreground">
            注意：若同时建了「首板」模板，请把「昨日首板」模板优先级设为 110；否则「首板」按子串会先命中「昨日首板」。
          </p>
        </div>
      )}
    </div>
  )
}

export function ParseGuideTour({
  open,
  steps,
  onClose,
  onTabChange,
}: {
  open: boolean
  steps: ParseGuideStep[]
  onClose: () => void
  onTabChange?: (tab: ParseGuideTab) => void
}) {
  const [index, setIndex] = useState(0)
  const [rect, setRect] = useState<Rect | null>(null)
  const [missing, setMissing] = useState(false)
  const [viewport, setViewport] = useState<Size>(viewportSize)
  const [tipSize, setTipSize] = useState<Size>({ width: 392, height: 400 })
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">("idle")
  const tipRef = useRef<HTMLDivElement>(null)
  const step = steps[index]

  useEffect(() => {
    if (!open) return
    setIndex(0)
    setRect(null)
    setMissing(false)
  }, [open])

  useEffect(() => {
    setCopyState("idle")
  }, [open, index])

  useEffect(() => {
    if (!open || !step?.tab) return
    onTabChange?.(step.tab)
  }, [open, step?.tab, onTabChange])

  // The target may live in a tab that is still rendering, so retry for a few
  // frames before falling back to the centered explanation.
  useEffect(() => {
    if (!open || !step) return
    let cancelled = false
    let raf = 0
    let attempts = 0
    setRect(null)
    setMissing(false)

    const locate = () => {
      if (cancelled) return
      if (!step.target) {
        setMissing(false)
        return
      }
      const el = document.querySelector(step.target)
      if (el) {
        el.scrollIntoView({ block: "center", inline: "nearest" })
        raf = window.requestAnimationFrame(() => {
          if (cancelled) return
          setRect(rectOf(el))
          setMissing(false)
        })
        return
      }
      if (attempts++ < 120) {
        raf = window.requestAnimationFrame(locate)
        return
      }
      setMissing(true)
    }

    raf = window.requestAnimationFrame(locate)
    return () => {
      cancelled = true
      window.cancelAnimationFrame(raf)
    }
  }, [open, index, step])

  // Keep the highlight attached while the user scrolls or resizes.
  useEffect(() => {
    if (!open) return
    const sync = () => {
      setViewport(viewportSize())
      const el = step?.target ? document.querySelector(step.target) : null
      setRect(el ? rectOf(el) : null)
    }
    window.addEventListener("resize", sync)
    window.addEventListener("scroll", sync, true)
    return () => {
      window.removeEventListener("resize", sync)
      window.removeEventListener("scroll", sync, true)
    }
  }, [open, step])

  useLayoutEffect(() => {
    if (!open) return
    const el = tipRef.current
    if (!el) return
    const sync = () => {
      const r = el.getBoundingClientRect()
      setTipSize((prev) =>
        Math.abs(prev.width - r.width) < 1 && Math.abs(prev.height - r.height) < 1
          ? prev
          : { width: r.width, height: r.height }
      )
    }
    sync()
    const observer = new ResizeObserver(sync)
    observer.observe(el)
    return () => observer.disconnect()
  }, [open])

  const next = useCallback(() => {
    setIndex((i) => Math.min(i + 1, steps.length - 1))
  }, [steps.length])
  const prev = useCallback(() => setIndex((i) => Math.max(i - 1, 0)), [])

  useEffect(() => {
    if (!open) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        onClose()
      } else if (event.key === "ArrowRight") {
        event.preventDefault()
        next()
      } else if (event.key === "ArrowLeft") {
        event.preventDefault()
        prev()
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [open, next, prev, onClose])

  async function copyExample() {
    if (!step?.copyText) return
    try {
      await navigator.clipboard.writeText(step.copyText)
      setCopyState("copied")
    } catch {
      setCopyState("failed")
    }
  }

  if (!open || !step) return null

  const isLast = index === steps.length - 1
  const margin = 12
  const gap = 14
  const tipWidth = Math.min(tipSize.width || 392, viewport.width - margin * 2)
  const tipHeight = tipSize.height || 400
  let tipLeft = (viewport.width - tipWidth) / 2
  let tipTop = (viewport.height - tipHeight) / 2

  if (rect) {
    const placement = step.placement ?? "bottom"
    if (placement === "top") {
      tipTop = rect.top - tipHeight - gap
    } else if (placement === "bottom") {
      tipTop = rect.top + rect.height + gap
    } else if (placement === "left") {
      tipLeft = rect.left - tipWidth - gap
      tipTop = rect.top + rect.height / 2 - tipHeight / 2
    } else {
      tipLeft = rect.left + rect.width + gap
      tipTop = rect.top + rect.height / 2 - tipHeight / 2
    }

    if (placement === "top" && tipTop < margin) tipTop = rect.top + rect.height + gap
    if (placement === "bottom" && tipTop + tipHeight > viewport.height - margin) {
      tipTop = rect.top - tipHeight - gap
    }
    if (placement === "left" && tipLeft < margin) tipLeft = rect.left + rect.width + gap
    if (placement === "right" && tipLeft + tipWidth > viewport.width - margin) {
      tipLeft = rect.left - tipWidth - gap
    }

    tipLeft = clamp(tipLeft, margin, viewport.width - tipWidth - margin)
    tipTop = clamp(tipTop, margin, viewport.height - tipHeight - margin)
  }

  const shadeClass = "pointer-events-auto fixed z-[70] bg-slate-950/65 transition-all duration-150"
  const right = Math.max(0, viewport.width - (rect ? rect.left + rect.width : 0))
  const bottom = Math.max(0, viewport.height - (rect ? rect.top + rect.height : 0))

  return (
    <div
      className="pointer-events-none fixed inset-0 z-[70]"
      role="dialog"
      aria-modal="true"
      aria-label="解析维护新手教程"
    >
      {rect ? (
        <>
          <div
            className={shadeClass}
            style={{ left: 0, top: 0, width: "100%", height: Math.max(0, rect.top) }}
          />
          <div
            className={shadeClass}
            style={{ left: 0, top: rect.top + rect.height, width: "100%", height: bottom }}
          />
          <div
            className={shadeClass}
            style={{
              left: 0,
              top: rect.top,
              width: Math.max(0, rect.left),
              height: rect.height,
            }}
          />
          <div
            className={shadeClass}
            style={{
              left: rect.left + rect.width,
              top: rect.top,
              width: right,
              height: rect.height,
            }}
          />
          {/* Transparent blocker over the highlighted element: the tour is
              explanatory, so a stray click must not trigger a real action. */}
          <div
            className="pointer-events-auto fixed z-[70]"
            style={{
              left: rect.left,
              top: rect.top,
              width: rect.width,
              height: rect.height,
            }}
          />
          <div
            className="pointer-events-none fixed z-[70] rounded-lg ring-2 ring-sky-400 ring-offset-2 ring-offset-slate-950/20 transition-all duration-150"
            style={{
              left: rect.left - 4,
              top: rect.top - 4,
              width: rect.width + 8,
              height: rect.height + 8,
            }}
          />
        </>
      ) : (
        <div className="pointer-events-auto fixed inset-0 z-[70] bg-slate-950/65" />
      )}

      <div
        ref={tipRef}
        className="pointer-events-auto fixed z-[71] flex max-h-[calc(100dvh-1.5rem)] w-[min(25rem,calc(100vw-1.5rem))] flex-col overflow-hidden rounded-xl border border-sky-400/40 bg-popover text-popover-foreground shadow-2xl"
        style={{ left: tipLeft, top: tipTop }}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 px-4 pt-4 pb-2">
          <div className="min-w-0">
            <div className="text-[11px] font-medium tracking-wide text-sky-600 dark:text-sky-400">
              新手教程 · 第 {index + 1} / {steps.length} 步
            </div>
            <h2 className="mt-0.5 text-sm font-semibold leading-5">{step.title}</h2>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="关闭教程"
            onClick={onClose}
            className="-mt-1 -mr-1 shrink-0"
          >
            <X />
          </Button>
        </div>

        <div className="min-h-0 flex-1 space-y-1.5 overflow-y-auto px-4 pb-3 text-xs leading-5 text-muted-foreground break-words">
          <div className="space-y-1.5">{step.body}</div>

          {step.example ? (
            <div className="mt-3 rounded-md border border-sky-500/20 bg-sky-500/[0.04] px-2.5 py-2 text-foreground">
              <div className="font-mono text-[11px] leading-5 break-words whitespace-pre-wrap">
                {step.example}
              </div>
              {step.copyText ? (
                <div className="mt-1.5 flex justify-end">
                  <Button type="button" variant="outline" size="xs" onClick={() => void copyExample()}>
                    {copyState === "copied" ? <Check /> : <Copy />}
                    {copyState === "copied" ? "已复制" : copyState === "failed" ? "请手动复制" : "复制"}
                  </Button>
                </div>
              ) : null}
            </div>
          ) : null}

          {missing && step.target ? (
            <div className="mt-3 rounded-md border border-amber-500/30 bg-amber-500/5 px-2.5 py-2 text-[11px] leading-5 text-amber-700 dark:text-amber-400">
              当前页面没有找到这个区域（可能还没创建草稿或列表为空），按上面的文字说明操作即可。
            </div>
          ) : null}
        </div>

        <div className="shrink-0 border-t bg-popover px-4 py-3">
          <div className="flex flex-wrap items-center gap-1.5">
            {steps.map((_, i) => (
              <span
                key={i}
                className={cn(
                  "h-1.5 rounded-full transition-all",
                  i === index ? "w-5 bg-sky-500" : "w-1.5 bg-muted-foreground/30"
                )}
              />
            ))}
          </div>

          <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2">
            <Button type="button" variant="ghost" size="sm" className="shrink-0" onClick={onClose}>
              跳过教程
            </Button>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="shrink-0 whitespace-nowrap"
                onClick={prev}
                disabled={index === 0}
              >
                <ArrowLeft />
                上一步
              </Button>
              <Button
                type="button"
                size="sm"
                className="shrink-0 whitespace-nowrap"
                onClick={isLast ? onClose : next}
              >
                {isLast ? (
                  <>
                    <Check />
                    完成
                  </>
                ) : (
                  <>
                    下一步
                    <ArrowRight />
                  </>
                )}
              </Button>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

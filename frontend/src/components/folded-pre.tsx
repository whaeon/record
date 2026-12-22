import { ChevronRight, Copy } from "lucide-react"
import { Button } from "@/components/ui/button"
import { toast } from "sonner"
import { cn } from "cn"

// 折叠的大段原文（错误、回退链、原始响应）。默认收起，展开后可一键复制。
export function FoldedPre({
  title,
  text,
  tone = "",
}: {
  title: string
  text: string
  tone?: string
}) {
  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      toast.success("已复制")
    } catch {
      toast.error("复制失败，请手动选择文本")
    }
  }

  return (
    <details className="group">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[11px] font-medium text-muted-foreground hover:text-foreground">
        <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
        {title}
      </summary>
      <div className="mt-1 flex items-start gap-2">
        <pre
          className={cn(
            "max-h-64 flex-1 overflow-auto whitespace-pre-wrap break-all rounded-[10px] bg-[var(--ui-surface-subtle)] p-2 text-[11px] leading-relaxed",
            tone
          )}
        >
          {text}
        </pre>
        <Button type="button" variant="ghost" size="xs" onClick={() => void copy()}>
          <Copy />
          复制
        </Button>
      </div>
    </details>
  )
}

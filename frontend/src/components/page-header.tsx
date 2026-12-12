import type { LucideIcon } from "lucide-react"
import type { ReactNode } from "react"
import { cn } from "cn"

// PageHeader keeps the five main pages on one rhythm: icon tile, title,
// optional one-line description and an actions slot that wraps on mobile.
export function PageHeader({
  icon: Icon,
  title,
  description,
  actions,
  className,
}: {
  icon: LucideIcon
  title: string
  description?: ReactNode
  actions?: ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        "flex flex-col gap-3 pb-1 sm:flex-row sm:items-start sm:justify-between",
        className
      )}
    >
      <div className="flex min-w-0 items-start gap-3">
        <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border/70 bg-card text-muted-foreground shadow-[0_1px_2px_rgb(0_0_0/0.04)]">
          <Icon className="size-4.5" />
        </span>
        <div className="min-w-0 space-y-1">
          <h1 className="font-heading text-xl leading-tight font-semibold tracking-tight">{title}</h1>
          {description ? (
            <div className="max-w-3xl space-y-1 text-[13px] leading-5 text-muted-foreground">{description}</div>
          ) : null}
        </div>
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2 sm:justify-end">{actions}</div> : null}
    </div>
  )
}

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
  hideOnMobile = false,
}: {
  icon: LucideIcon
  title: string
  description?: ReactNode
  actions?: ReactNode
  className?: string
  hideOnMobile?: boolean
}) {
  return (
    <div
      className={cn(
        "flex flex-col gap-2 md:flex-row md:items-start md:justify-between md:gap-3 md:pb-1",
        (!actions || hideOnMobile) && "max-md:hidden",
        className
      )}
    >
      <div className="hidden min-w-0 items-start gap-3 md:flex">
        <span className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-xl border border-border/70 bg-card text-muted-foreground shadow-[0_1px_2px_rgb(0_0_0/0.04)] md:size-9">
          <Icon className="size-4 md:size-4.5" />
        </span>
        <div className="min-w-0 space-y-0.5 md:space-y-1">
          <h1 className="font-heading text-lg leading-tight font-semibold tracking-tight md:text-xl">{title}</h1>
          {description ? (
            <div className="max-w-3xl space-y-1 text-xs leading-5 text-muted-foreground md:text-[13px]">{description}</div>
          ) : null}
        </div>
      </div>
      {actions ? <div className="flex flex-wrap items-center justify-end gap-2 max-md:w-full">{actions}</div> : null}
    </div>
  )
}

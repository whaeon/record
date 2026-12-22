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
        "flex flex-col gap-3 md:flex-row md:items-center md:justify-between md:gap-4 md:pb-0.5",
        (!actions || hideOnMobile) && "max-md:hidden",
        className
      )}
    >
      <div className="hidden min-w-0 flex-1 items-center gap-3 md:flex">
        <span className="site-glass-soft grid size-9 shrink-0 place-items-center rounded-[12px] text-foreground">
          <Icon className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-1">
          <h1 className="shrink-0 font-heading text-[20px] leading-tight font-semibold tracking-[-0.03em] text-foreground md:text-[22px]">
            {title}
          </h1>
          {description ? (
            <div className="min-w-0 flex-1 space-y-1 text-xs leading-5 text-muted-foreground md:text-[12.5px]">
              {description}
            </div>
          ) : null}
        </div>
      </div>
      {actions ? <div className="flex flex-wrap items-center justify-end gap-2 max-md:w-full">{actions}</div> : null}
    </div>
  )
}

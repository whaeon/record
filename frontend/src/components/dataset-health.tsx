import { AlertTriangle, CheckCircle2, Loader2, ShieldAlert } from "lucide-react"
import type { DatasetCoverage } from "@/api/datasource"
import { cn } from "cn"

// 数据集健康状态与覆盖形态的共用展示件：健康总览与数据集详情必须一致，
// 所以状态判定与色块只在这里定义一次。

export type HealthState = "attention" | "missing" | "collecting" | "ok"

const META: Record<HealthState, { label: string; className: string }> = {
  ok: {
    label: "正常",
    className: "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  },
  missing: {
    label: "缺失",
    className: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
  },
  collecting: {
    label: "采集中",
    className: "bg-sky-500/10 text-sky-600 dark:text-sky-400",
  },
  attention: {
    label: "需关注",
    className: "bg-destructive/10 text-destructive",
  },
}

export function HealthBadge({ state, snapshot }: { state: HealthState; snapshot?: boolean }) {
  const meta = META[state]
  // Snapshots are refreshed, not "missing days": use snapshot wording.
  const label = snapshot && state === "missing" ? "需更新" : meta.label
  const { className } = meta
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium",
        className
      )}
    >
      {state === "ok" ? <CheckCircle2 className="size-3" /> : null}
      {state === "missing" ? <AlertTriangle className="size-3" /> : null}
      {state === "collecting" ? <Loader2 className="size-3 animate-spin" /> : null}
      {state === "attention" ? <ShieldAlert className="size-3" /> : null}
      {label}
    </span>
  )
}

// 覆盖色块：只按后端给出的 recent_missing 上色，不在前端推断缺口。
export function CoverageStrip({
  coverage,
  days,
}: {
  coverage: DatasetCoverage
  days: string[]
}) {
  if (coverage.snapshot) {
    return <span className="text-xs text-muted-foreground">快照，不按日</span>
  }
  const missing = new Set(coverage.recent_missing)
  const covered = days.filter((d) => !missing.has(d)).length
  return (
    <div className="flex items-center gap-2">
      <div className="flex flex-wrap gap-0.5">
        {days.map((d) => {
          const isMissing = missing.has(d)
          return (
            <span
              key={d}
              title={`${d} ${isMissing ? "缺失" : "已覆盖"}`}
              className={cn(
                "h-3 w-4 rounded-[3px]",
                isMissing ? "bg-amber-500/70" : "bg-emerald-500/70"
              )}
            />
          )
        })}
      </div>
      <span className="text-xs tabular-nums text-muted-foreground">
        {covered}/{days.length}
      </span>
    </div>
  )
}

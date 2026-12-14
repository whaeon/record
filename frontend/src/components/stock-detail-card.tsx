import { useEffect, useState, type ReactNode } from "react"
import { PauseCircle } from "lucide-react"
import { getStock, type StockDetail } from "@/api/stocks"
import { StockKline, type KlineMarker } from "@/components/stock-kline"
import { ListSkeleton } from "@/components/skeletons"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { toastApiError } from "@/lib/notify"
import {
  formatAmount,
  formatMktcap,
  formatPct,
  formatPrice,
  formatTurnover,
  formatVolumeLots,
  pctToneClass,
} from "@/lib/stock-format"

type TagTone = "red" | "green" | "muted"

function Tag({ children, tone = "muted" }: { children: ReactNode; tone?: TagTone }) {
  const cls =
    tone === "red"
      ? "border-red-600/30 bg-red-600/10 text-red-600 dark:text-red-400"
      : tone === "green"
        ? "border-green-600/30 bg-green-600/10 text-green-600 dark:text-green-400"
        : "border-border bg-muted text-muted-foreground"
  return (
    <span className={`inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 text-xs ${cls}`}>
      {children}
    </span>
  )
}

function Field({ label, value, className }: { label: string; value: string; className?: string }) {
  return (
    <div className="grid gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className={`text-sm font-medium tabular-nums ${className ?? ""}`}>{value}</dd>
    </div>
  )
}

function DetailBody({ detail }: { detail: StockDetail }) {
  const suspended = detail.suspension?.is_suspended ?? false
  return (
    <>
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <span className="text-lg font-semibold">{detail.name}</span>
        <span className="text-sm text-muted-foreground tabular-nums">{detail.code}</span>
        {detail.is_st ? <Tag tone="red">ST</Tag> : null}
        {suspended ? (
          <Tag>
            <PauseCircle className="size-3" />
            停牌
          </Tag>
        ) : null}
        {detail.limit_status === "limit_up" ? <Tag tone="red">涨停</Tag> : null}
        {detail.limit_status === "failed" ? <Tag>炸板</Tag> : null}
      </div>

      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className={`text-2xl font-semibold tabular-nums ${pctToneClass(detail.pct_chg)}`}>
          {formatPrice(detail.close)}
        </span>
        <span className={`text-sm font-medium tabular-nums ${pctToneClass(detail.pct_chg)}`}>
          {formatPct(detail.pct_chg)}
        </span>
        <span className="text-xs text-muted-foreground">{detail.date}</span>
      </div>

      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 sm:grid-cols-3 md:grid-cols-4">
        <Field label="开盘" value={formatPrice(detail.open)} />
        <Field label="最高" value={formatPrice(detail.high)} />
        <Field label="最低" value={formatPrice(detail.low)} />
        <Field label="昨收" value={formatPrice(detail.pre_close)} />
        <Field label="行业" value={detail.industry || "—"} />
        <Field label="换手率" value={formatTurnover(detail.turnover)} />
        <Field label="自由流通换手" value={formatTurnover(detail.free_float_turnover)} />
        <Field label="成交量" value={formatVolumeLots(detail.volume)} />
        <Field label="成交额" value={formatAmount(detail.amount)} />
        <Field label="自由流通市值" value={formatMktcap(detail.free_float_mktcap)} />
      </dl>

      {suspended && detail.suspension ? (
        <div className="rounded-lg border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
          停牌中：{detail.suspension.suspend_duration || "停牌"}
          {detail.suspension.reason ? ` ｜ 原因：${detail.suspension.reason}` : ""}
          {detail.suspension.suspend_start ? ` ｜ 自 ${detail.suspension.suspend_start}` : ""}
          {detail.suspension.resume_date ? ` ｜ 预计复牌 ${detail.suspension.resume_date}` : ""}
        </div>
      ) : null}
    </>
  )
}

export function StockDetailCard({
  code,
  date,
  showHeader = true,
  bare = false,
  markers,
}: {
  code: string
  date?: string
  showHeader?: boolean
  bare?: boolean
  markers?: KlineMarker[]
}) {
  const [detail, setDetail] = useState<StockDetail | null>(null)
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setDetail(null)
    getStock(code, date)
      .then((res) => {
        if (!cancelled) setDetail(res)
      })
      .catch((err) => {
        if (!cancelled) toastApiError(err, "加载个股详情失败")
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [code, date])

  const body = (
    <>
      {loading ? (
        <ListSkeleton rows={3} />
      ) : detail ? (
        <DetailBody detail={detail} />
      ) : (
        <div className="py-6 text-sm text-muted-foreground">暂无数据</div>
      )}

      <div className="border-t pt-3">
        {detail ? (
          <StockKline
            key={`${detail.code}:${detail.date}`}
            code={detail.code}
            to={detail.date}
            markers={markers}
            board={detail.board}
            isSt={detail.is_st}
          />
        ) : (
          <div className="flex h-40 items-center justify-center text-xs text-muted-foreground">
            暂无数据
          </div>
        )}
      </div>
    </>
  )

  if (bare) {
    return <div className="space-y-4">{body}</div>
  }

  return (
    <Card>
      {showHeader ? (
        <CardHeader>
          <CardTitle className="text-base">个股详情</CardTitle>
        </CardHeader>
      ) : null}
      <CardContent className="space-y-4">{body}</CardContent>
    </Card>
  )
}

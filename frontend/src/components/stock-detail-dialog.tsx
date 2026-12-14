import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { StockDetailCard } from "@/components/stock-detail-card"

// StockDetailDialog is the centered replacement for the old side sheet: the
// detail card and K-line open over the current screen without losing its
// filters or selected snapshot date.
export function StockDetailDialog({
  code,
  date,
  onClose,
  markers,
}: {
  code: string | null
  date?: string
  onClose: () => void
  markers?: import("@/components/stock-kline").KlineMarker[]
}) {
  return (
    <Dialog open={code != null} onOpenChange={(open) => (!open ? onClose() : null)}>
      <DialogContent className="max-h-[90vh] overflow-hidden sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>
            个股详情
            {code ? <span className="ml-2 font-normal text-muted-foreground tabular-nums">{code}</span> : null}
          </DialogTitle>
        </DialogHeader>
        <div className="max-h-[76vh] overflow-y-auto pr-1">
          {code ? <StockDetailCard code={code} date={date} bare markers={markers} /> : null}
        </div>
      </DialogContent>
    </Dialog>
  )
}

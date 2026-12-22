import { useCallback, useEffect, useState } from "react"
import { CheckCircle2, Loader2, MessageSquareText, RefreshCw, Search, Trash2 } from "lucide-react"
import { toast } from "sonner"
import {
  deleteContactMessage,
  listContactMessages,
  updateContactMessage,
  type ContactCategory,
  type ContactMessage,
  type ContactStatus,
} from "@/api/contact"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { ListSkeleton } from "@/components/skeletons"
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
import { Label } from "@/components/ui/label"
import { Select } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { errorMessage, toastApiError } from "@/lib/notify"

const CATEGORY_LABELS: Record<ContactCategory, string> = {
  suggestion: "功能建议",
  bug: "问题反馈",
  data: "数据疑问",
  other: "其他",
}

const STATUS_OPTIONS: Array<{ value: ContactStatus; label: string }> = [
  { value: "new", label: "待处理" },
  { value: "read", label: "已读" },
  { value: "resolved", label: "已解决" },
]

const STATUS_FILTERS = [{ value: "", label: "全部状态" }, ...STATUS_OPTIONS]

const STATUS_META: Record<ContactStatus, { label: string; className: string }> = {
  new: { label: "待处理", className: "bg-info/10 text-info" },
  read: { label: "已读", className: "bg-[var(--ui-surface-subtle)] text-muted-foreground" },
  resolved: { label: "已解决", className: "bg-success/10 text-success" },
}

function fmtTime(iso: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.replace("T", " ").slice(0, 16)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function StatusBadge({ status }: { status: ContactStatus }) {
  const meta = STATUS_META[status] || STATUS_META.new
  return (
    <span className={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${meta.className}`}>
      {meta.label}
    </span>
  )
}

function CategoryBadge({ category }: { category: ContactCategory }) {
  return (
    <span className="inline-flex shrink-0 items-center rounded-full bg-[var(--ui-surface-subtle)] px-2 py-0.5 text-[11px] font-medium text-muted-foreground">
      {CATEGORY_LABELS[category] || "其他"}
    </span>
  )
}

export default function ContactMessagesPage() {
  const [messages, setMessages] = useState<ContactMessage[]>([])
  const [loading, setLoading] = useState(true)
  const [statusFilter, setStatusFilter] = useState("")
  const [query, setQuery] = useState("")
  const [selected, setSelected] = useState<ContactMessage | null>(null)
  const [editStatus, setEditStatus] = useState<ContactStatus>("new")
  const [adminNote, setAdminNote] = useState("")
  const [saveError, setSaveError] = useState("")
  const [saving, setSaving] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<ContactMessage | null>(null)
  const [deleteError, setDeleteError] = useState("")
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const list = await listContactMessages({ status: statusFilter, q: query, limit: 200 })
      setMessages(list)
    } catch (err) {
      toastApiError(err, "加载用户反馈失败")
    } finally {
      setLoading(false)
    }
  }, [statusFilter, query])

  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 250)
    return () => window.clearTimeout(timer)
  }, [load])

  function openDetail(message: ContactMessage) {
    setSelected(message)
    setEditStatus(message.status)
    setAdminNote(message.admin_note)
    setSaveError("")
  }

  async function onSave() {
    if (!selected) return
    setSaving(true)
    setSaveError("")
    try {
      const updated = await updateContactMessage(selected.id, {
        status: editStatus,
        admin_note: adminNote,
      })
      setMessages((list) => list.map((m) => (m.id === updated.id ? updated : m)))
      setSelected(updated)
      toast.success("反馈处理状态已更新")
    } catch (err) {
      setSaveError(errorMessage(err, "保存反馈处理状态失败"))
    } finally {
      setSaving(false)
    }
  }

  async function onDelete() {
    if (!deleteTarget) return
    setDeleting(true)
    setDeleteError("")
    try {
      await deleteContactMessage(deleteTarget.id)
      const removedId = deleteTarget.id
      setDeleteTarget(null)
      if (selected?.id === removedId) setSelected(null)
      setMessages((list) => list.filter((m) => m.id !== removedId))
      toast.success("反馈已删除")
    } catch (err) {
      setDeleteError(errorMessage(err, "删除反馈失败"))
    } finally {
      setDeleting(false)
    }
  }

  const pendingCount = messages.filter((m) => m.status === "new").length

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden max-md:gap-3">
      <PageHeader
        icon={MessageSquareText}
        title="联系我们"
        description="查看用户与游客提交的反馈、数据疑问和产品建议，记录处理状态与备注。"
        actions={
          <Button type="button" variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={loading ? "animate-spin" : ""} />
            刷新
          </Button>
        }
        className="shrink-0"
      />

      <div className="flex shrink-0 flex-wrap items-center gap-2 rounded-[18px] border border-border bg-card px-3 py-2.5 backdrop-blur-xl shadow-[var(--gx-shadow-xs)]">
        <div className="relative min-w-56 flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索用户名、联系方式或反馈内容"
            className="h-9 rounded-full bg-[var(--ui-surface-subtle)] pl-9"
            aria-label="搜索反馈"
          />
        </div>
        <Select
          size="sm"
          width="auto"
          value={statusFilter}
          onChange={setStatusFilter}
          options={STATUS_FILTERS}
          aria-label="状态筛选"
        />
        <span className="ml-auto text-[11px] text-muted-foreground">
          共 {messages.length} 条 · 待处理 {pendingCount} 条
        </span>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto pb-4 max-md:flex-none max-md:overflow-visible">
        {loading && messages.length === 0 ? (
          <div className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl">
            <ListSkeleton rows={5} />
          </div>
        ) : messages.length === 0 ? (
          <EmptyState
            icon={MessageSquareText}
            title="还没有用户反馈"
            description="小程序用户可通过“我的 → 联系我们”提交反馈，提交后会出现在这里。"
          />
        ) : (
          <div className="grid gap-3">
            {messages.map((m) => (
              <article
                key={m.id}
                className="rounded-[20px] border border-border bg-card p-4 backdrop-blur-xl shadow-[var(--gx-shadow-xs)] transition-colors hover:bg-[var(--ui-surface-subtle)]"
              >
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <CategoryBadge category={m.category} />
                    <StatusBadge status={m.status} />
                    <span className="truncate text-sm font-medium text-foreground">
                      {m.name || m.username || "游客"}
                    </span>
                    {m.username ? (
                      <span className="font-mono text-[11px] text-muted-foreground">@{m.username}</span>
                    ) : (
                      <span className="text-[11px] text-muted-foreground">游客反馈</span>
                    )}
                  </div>
                  <span className="shrink-0 font-mono text-[11px] text-muted-foreground">
                    #{m.id} · {fmtTime(m.created_at)}
                  </span>
                </div>
                <p className="mt-3 text-sm leading-6 whitespace-pre-wrap text-foreground">{m.content}</p>
                {(m.contact || m.admin_note) ? (
                  <div className="mt-3 grid gap-1.5 border-t border-border pt-3 text-xs leading-5 text-muted-foreground">
                    {m.contact ? <div>联系方式：{m.contact}</div> : null}
                    {m.admin_note ? <div>处理备注：{m.admin_note}</div> : null}
                  </div>
                ) : null}
                <div className="mt-3 flex flex-wrap items-center justify-end gap-2">
                  <Button type="button" variant="outline" size="xs" onClick={() => openDetail(m)}>
                    查看 / 处理
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    className="text-error hover:text-error"
                    onClick={() => {
                      setDeleteTarget(m)
                      setDeleteError("")
                    }}
                  >
                    <Trash2 />
                    删除
                  </Button>
                </div>
              </article>
            ))}
          </div>
        )}
      </div>

      <Dialog open={!!selected} onOpenChange={(open) => !saving && !open && setSelected(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>反馈详情</DialogTitle>
            <DialogDescription>
              #{selected?.id} · {selected ? fmtTime(selected.created_at) : ""}
            </DialogDescription>
          </DialogHeader>
          {selected ? (
            <div className="grid gap-4">
              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                <CategoryBadge category={selected.category} />
                <StatusBadge status={selected.status} />
                <span>{selected.name || selected.username || "游客"}</span>
                {selected.username ? <span className="font-mono">@{selected.username}</span> : <span>游客反馈</span>}
              </div>
              {selected.contact ? (
                <div className="rounded-2xl border border-border bg-[var(--ui-surface-subtle)] px-3.5 py-2.5 text-xs">
                  联系方式：{selected.contact}
                </div>
              ) : null}
              <div className="max-h-64 overflow-y-auto rounded-2xl border border-border bg-[var(--ui-surface-subtle)] p-3.5 text-sm leading-6 whitespace-pre-wrap">
                {selected.content}
              </div>
              <div className="grid gap-2">
                <Label className="text-xs text-muted-foreground">处理状态</Label>
                <Select
                  value={editStatus}
                  onChange={(v) => setEditStatus(v as ContactStatus)}
                  options={STATUS_OPTIONS}
                  aria-label="处理状态"
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="contact-admin-note" className="text-xs text-muted-foreground">
                  处理备注
                </Label>
                <Textarea
                  id="contact-admin-note"
                  value={adminNote}
                  onChange={(e) => setAdminNote(e.target.value)}
                  placeholder="记录处理结果或后续计划，仅管理员可见"
                  rows={4}
                />
              </div>
              {saveError ? (
                <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
                  {saveError}
                </p>
              ) : null}
            </div>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setSelected(null)} disabled={saving}>
              关闭
            </Button>
            <Button type="button" onClick={() => void onSave()} disabled={saving || !selected}>
              {saving ? <Loader2 className="animate-spin" /> : <CheckCircle2 />}
              保存处理结果
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!deleteTarget} onOpenChange={(open) => !deleting && !open && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除这条反馈？</AlertDialogTitle>
            <AlertDialogDescription>
              删除后不可恢复。{deleteTarget ? `反馈 #${deleteTarget.id}：${deleteTarget.content.slice(0, 60)}` : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError ? (
            <p className="rounded-2xl border border-error/25 bg-error/10 px-3.5 py-2.5 text-xs leading-5 text-error" role="alert">
              {deleteError}
            </p>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault()
                void onDelete()
              }}
            >
              {deleting ? <Loader2 className="animate-spin" /> : <Trash2 />}
              确认删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

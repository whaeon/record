import { Button, Text, View } from "@tarojs/components"
import Taro, { useDidShow, usePullDownRefresh } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { EmptyPanel, ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { listNotes } from "../../services/notes"
import type { ReviewNote } from "../../types/api"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatShortDateTime } from "../../utils/format"
import { ApiError, getErrorMessage } from "../../utils/request"

function todayISO(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`
}

export default function NotesPage() {
  const [notes, setNotes] = useState<ReviewNote[]>([])
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")

  const load = useCallback(async () => {
    setLoading(true)
    setError("")
    try {
      const list = await listNotes()
      setNotes(list)
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载复盘列表失败"))
      }
    } finally {
      setLoading(false)
      Taro.stopPullDownRefresh()
    }
  }, [])

  useDidShow(() => {
    if (!requireLoginOrRedirect("/pages/notes/index")) return
    void load()
  })

  usePullDownRefresh(() => {
    void load()
  })

  const openNote = (date: string) => {
    Taro.navigateTo({ url: `/pages/note-detail/index?date=${encodeURIComponent(date)}` })
  }

  const openToday = () => {
    openNote(todayISO())
  }

  return (
    <PageShell fab={false}>
      <View className="gl-page-tools">
        <Button className="gl-btn secondary small" onClick={openToday}>＋ 写今日复盘</Button>
      </View>
      {loading && !loaded ? <LoadingPanel title="正在加载复盘记录" desc="读取历史复盘" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="复盘列表加载失败" desc={error} onRetry={() => void load()} /> : null}
      {loaded && notes.length === 0 ? (
        <EmptyPanel title="还没有复盘记录" desc="点击「写今日复盘」记录今天的交易复盘。" actionLabel="写今日复盘" onAction={openToday} />
      ) : null}
      {loaded && notes.length > 0 ? (
        <View className="gl-card">
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-rows">
            {notes.map((note) => (
              <View className="gl-note-item" key={note.date} onClick={() => openNote(note.date)}>
                <View className="gl-note-date-col">
                  <Text className="gl-note-date">{note.date}</Text>
                  <Text className="gl-note-updated">更新 {formatShortDateTime(note.updated_at) || "—"}</Text>
                </View>
                <Text className="gl-note-summary">{note.content && note.content.trim() ? note.content : "（暂无内容）"}</Text>
                <Text className="gl-note-arrow">→</Text>
              </View>
            ))}
          </View>
        </View>
      ) : null}
    </PageShell>
  )
}

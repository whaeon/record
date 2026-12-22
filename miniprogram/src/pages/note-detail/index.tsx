import { Button, RichText, Text, Textarea, View } from "@tarojs/components"
import Taro, { useLoad } from "@tarojs/taro"
import { useCallback, useState } from "react"
import { PageShell } from "../../components/PageShell"
import { ErrorPanel, LoadingPanel } from "../../components/StatePanel"
import { getNote, saveNote } from "../../services/notes"
import { requireLoginOrRedirect } from "../../utils/authGuard"
import { formatDateTime } from "../../utils/format"
import { renderMarkdown } from "../../utils/markdown"
import { ApiError, getErrorMessage } from "../../utils/request"

export default function NoteDetailPage() {
  const [date, setDate] = useState("")
  const [authorized, setAuthorized] = useState(true)
  const [content, setContent] = useState("")
  const [draft, setDraft] = useState("")
  const [updatedText, setUpdatedText] = useState("")
  const [editing, setEditing] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState("")
  const [mode, setMode] = useState<"preview" | "raw">("preview")
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState("")

  const load = useCallback(async (targetDate: string) => {
    setLoading(true)
    setError("")
    try {
      const note = await getNote(targetDate)
      const value = note.content || ""
      setContent(value)
      setDraft(value)
      setUpdatedText(formatDateTime(note.updated_at))
      setLoaded(true)
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError(getErrorMessage(err, "加载复盘失败"))
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useLoad((options: Record<string, string | undefined>) => {
    const targetDate = options.date ? decodeURIComponent(options.date) : ""
    if (!targetDate) {
      setError("缺少复盘日期")
      return
    }
    if (!requireLoginOrRedirect(`/pages/note-detail/index?date=${encodeURIComponent(targetDate)}`)) {
      setAuthorized(false)
      return
    }
    setDate(targetDate)
    Taro.setNavigationBarTitle({ title: targetDate })
    void load(targetDate)
  })

  if (!authorized) return null

  const onStartEdit = () => {
    setDraft(content)
    setSaveError("")
    setEditing(true)
  }

  const onCancelEdit = () => {
    if (draft !== content) {
      Taro.showModal({
        title: "放弃修改",
        content: "当前复盘内容尚未保存，确认放弃修改？",
        confirmText: "放弃",
        success: (res) => {
          if (res.confirm) {
            setEditing(false)
            setDraft(content)
            setSaveError("")
          }
        },
      })
      return
    }
    setEditing(false)
    setSaveError("")
  }

  const onSave = async () => {
    setSaving(true)
    setSaveError("")
    try {
      const note = await saveNote(date, draft)
      setContent(draft)
      setUpdatedText(formatDateTime(note.updated_at))
      setMode("preview")
      setEditing(false)
      Taro.showToast({ title: "复盘已保存", icon: "none" })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setSaveError(getErrorMessage(err, "保存复盘失败，内容已保留"))
      }
    } finally {
      setSaving(false)
    }
  }

  const hasContent = content.trim().length > 0

  return (
    <PageShell fab={false}>
      {loading && !loaded ? <LoadingPanel title="正在读取复盘内容" /> : null}
      {!loading && error && !loaded ? <ErrorPanel title="复盘加载失败" desc={error} onRetry={() => void load(date)} /> : null}
      {loaded ? (
        <>
          {error ? <View className="gl-field-error">{error}</View> : null}
          <View className="gl-card">
            <View className="gl-section-head">
              <Text className="gl-section-title">{editing ? "编辑复盘" : "复盘正文"}</Text>
              <View className="gl-row">
                <Text className="gl-section-note">{editing ? draft.length : content.length} 字</Text>
                {loaded ? (
                  <Button className="gl-btn secondary small" onClick={editing ? onCancelEdit : onStartEdit}>
                    {editing ? "取消" : "编辑"}
                  </Button>
                ) : null}
              </View>
            </View>
            <View className="gl-caption">{updatedText ? `最近更新 ${updatedText}` : "按日期归档的复盘笔记"}</View>
            {editing ? (
              <>
                <Textarea
                  className="gl-textarea"
                  style={{ minHeight: "520px" }}
                  value={draft}
                  placeholder="记录今天的交易复盘、策略表现与明日计划…"
                  placeholderClass="gl-placeholder"
                  maxlength={-1}
                  onInput={(e) => setDraft(e.detail.value)}
                />
                {saveError ? <View className="gl-field-error">{saveError}</View> : null}
                <View className="gl-form-actions">
                  <Button className="gl-btn secondary" onClick={onCancelEdit} disabled={saving}>取消</Button>
                  <Button className="gl-btn" loading={saving} disabled={saving} onClick={onSave}>保存复盘</Button>
                </View>
              </>
            ) : (
              <>
                {hasContent ? (
                  <View className="gl-row gl-between gl-mt-8">
                    <View className="gl-segment">
                      <View className={`gl-segment-item ${mode === "preview" ? "active" : ""}`} onClick={() => setMode("preview")}>预览</View>
                      <View className={`gl-segment-item ${mode === "raw" ? "active" : ""}`} onClick={() => setMode("raw")}>原文</View>
                    </View>
                  </View>
                ) : null}
                {!hasContent ? (
                  <View className="gl-state compact">
                    <View className="gl-state-title">暂无复盘内容</View>
                    <View className="gl-state-desc">点击右上角「编辑」或下方按钮开始记录这一天的复盘。</View>
                    <View className="gl-state-action" onClick={onStartEdit}>开始编辑</View>
                  </View>
                ) : mode === "preview" ? (
                  <View className="gl-md gl-mt-20">
                    <RichText nodes={renderMarkdown(content)} />
                  </View>
                ) : (
                  <Text className="gl-md-text gl-mt-20" userSelect>{content}</Text>
                )}
              </>
            )}
          </View>
        </>
      ) : null}
    </PageShell>
  )
}

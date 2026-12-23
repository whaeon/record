import { Button, Picker, RichText, Text, Textarea, View } from "@tarojs/components"
import Taro from "@tarojs/taro"
import { useEffect, useRef, useState } from "react"
import { getWindowMetrics } from "../platform/device"
import { getStorage, setStorage } from "../platform/storage"
import { hasSession } from "../services/auth"
import { getNote, saveNote } from "../services/notes"
import { currentRoute, goLogin } from "../utils/authGuard"
import { renderMarkdown } from "../utils/markdown"
import { getErrorMessage } from "../utils/request"

const POS_KEY = "gl_review_fab_pos"

interface Props {
  hasDock: boolean
}

interface SavedPos {
  x: number
  y: number
}

function todayISO(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), Math.max(min, max))
}

export function ReviewFab({ hasDock }: Props) {
  const metrics = getWindowMetrics()
  const fabW = Math.max(68, Math.round((metrics.width * 128) / 750))
  const fabH = Math.max(40, Math.round((metrics.width * 72) / 750))
  const margin = 8
  const maxX = metrics.width - fabW - margin
  const maxY = metrics.height - fabH - margin - metrics.safeBottom - (hasDock ? 74 : 6)
  const [pos, setPos] = useState<SavedPos>(() => {
    const saved = getStorage<SavedPos>(POS_KEY)
    const fallback = {
      x: maxX,
      y: metrics.height - fabH - metrics.safeBottom - (hasDock ? 88 : 38),
    }
    if (!saved || typeof saved.x !== "number" || typeof saved.y !== "number") return fallback
    return {
      x: clamp(saved.x, margin, maxX),
      y: clamp(saved.y, margin, maxY),
    }
  })
  const dragRef = useRef<{ startX: number; startY: number; originX: number; originY: number; moved: boolean } | null>(null)
  const movedRef = useRef(false)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [date, setDate] = useState(todayISO())
  const [content, setContent] = useState("")
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const [preview, setPreview] = useState(false)

  useEffect(() => {
    setPos((current) => ({
      x: clamp(current.x, margin, maxX),
      y: clamp(current.y, margin, maxY),
    }))
  }, [hasDock, metrics.width, metrics.height, fabW, fabH, metrics.safeBottom, maxX, maxY])

  const loadNote = async (targetDate: string) => {
    setLoading(true)
    setError("")
    try {
      const note = await getNote(targetDate)
      setContent(note.content || "")
    } catch (err) {
      setError(getErrorMessage(err, "加载复盘失败"))
    } finally {
      setLoading(false)
    }
  }

  const openSheet = () => {
    if (!hasSession()) {
      goLogin(currentRoute())
      return
    }
    const nextDate = todayISO()
    setDate(nextDate)
    setPreview(false)
    setSheetOpen(true)
    void loadNote(nextDate)
  }

  const handleClick = () => {
    if (movedRef.current) {
      movedRef.current = false
      return
    }
    openSheet()
  }

  const onDateChange = (value: string) => {
    setDate(value)
    void loadNote(value)
  }

  const onSave = async () => {
    setSaving(true)
    setError("")
    try {
      await saveNote(date, content)
      Taro.showToast({ title: "复盘已保存", icon: "none" })
    } catch (err) {
      setError(getErrorMessage(err, "保存复盘失败，草稿已保留"))
    } finally {
      setSaving(false)
    }
  }

  const openArchive = () => {
    setSheetOpen(false)
    Taro.navigateTo({ url: "/pages/notes/index" })
  }

  return (
    <>
      <View
        className="gl-fab"
        style={{ left: `${pos.x}px`, top: `${pos.y}px`, width: `${fabW}px`, height: `${fabH}px` }}
        onTouchStart={(e) => {
          const touches = (e as unknown as { touches?: Array<{ clientX: number; clientY: number }> }).touches
          const touch = touches && touches[0]
          if (!touch) return
          movedRef.current = false
          dragRef.current = {
            startX: touch.clientX,
            startY: touch.clientY,
            originX: pos.x,
            originY: pos.y,
            moved: false,
          }
        }}
        onTouchMove={(e) => {
          const drag = dragRef.current
          const touches = (e as unknown as { touches?: Array<{ clientX: number; clientY: number }> }).touches
          const touch = touches && touches[0]
          if (!drag || !touch) return
          const dx = touch.clientX - drag.startX
          const dy = touch.clientY - drag.startY
          if (!drag.moved && Math.hypot(dx, dy) > 6) {
            drag.moved = true
            movedRef.current = true
          }
          if (!drag.moved) return
          setPos({
            x: clamp(drag.originX + dx, margin, maxX),
            y: clamp(drag.originY + dy, margin, maxY),
          })
        }}
        onTouchEnd={() => {
          const drag = dragRef.current
          dragRef.current = null
          if (!drag || !drag.moved) return
          setPos((current) => {
            const snappedX = current.x + fabW / 2 < metrics.width / 2 ? margin : maxX
            const next = { x: snappedX, y: clamp(current.y, margin, maxY) }
            setStorage(POS_KEY, next)
            return next
          })
        }}
        onClick={handleClick}
      >
        <View className="gl-fab-pen" />
        <Text className="gl-fab-label">复盘</Text>
      </View>

      {sheetOpen ? (
        <View className="gl-mask" onClick={() => setSheetOpen(false)}>
          <View className="gl-sheet" onClick={(e) => e.stopPropagation()}>
            <View className="gl-sheet-handle" />
            <View className="gl-sheet-head">
              <View className="gl-sheet-head-main">
                <View className="gl-sheet-title">记一笔复盘</View>
                <View className="gl-sheet-sub">随用随记 · 保存到当前账号</View>
              </View>
              <View className="gl-sheet-close" onClick={() => setSheetOpen(false)}>关闭</View>
            </View>

            <View className="gl-row gl-between gl-mt-24">
              <Text className="gl-label">复盘日期</Text>
              <Picker mode="date" value={date} onChange={(e) => onDateChange(e.detail.value)}>
                <View className="gl-date-pill gl-mono">{date}</View>
              </Picker>
            </View>

            <View className="gl-sheet-tools">
              <View className="gl-segment">
                <View className={`gl-segment-item ${!preview ? "active" : ""}`} onClick={() => setPreview(false)}>编辑</View>
                <View className={`gl-segment-item ${preview ? "active" : ""}`} onClick={() => setPreview(true)}>预览</View>
              </View>
              <Button className="gl-btn ghost" onClick={openArchive}>全部复盘 →</Button>
            </View>

            {error ? <View className="gl-field-error">{error}</View> : null}
            {loading ? (
              <View className="gl-state compact">正在读取复盘…</View>
            ) : preview ? (
              <View className="gl-md gl-review-preview">
                {content.trim() ? (
                  <RichText nodes={renderMarkdown(content)} />
                ) : (
                  <View className="gl-empty-line">暂无复盘内容</View>
                )}
              </View>
            ) : (
              <Textarea
                className="gl-textarea gl-review-editor"
                value={content}
                placeholder="记录今天的交易复盘、策略表现与明日计划…"
                placeholderClass="gl-placeholder"
                maxlength={-1}
                onInput={(e) => setContent(e.detail.value)}
              />
            )}

            {!preview ? (
              <View className="gl-sheet-actions">
                <Button className="gl-btn secondary" disabled={saving || loading} onClick={() => setSheetOpen(false)}>取消</Button>
                <Button className="gl-btn" loading={saving} disabled={saving || loading} onClick={onSave}>保存复盘</Button>
              </View>
            ) : null}
          </View>
        </View>
      ) : null}
    </>
  )
}

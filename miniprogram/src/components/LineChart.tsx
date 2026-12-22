import { Canvas, View } from "@tarojs/components"
import Taro from "@tarojs/taro"
import { useEffect, useRef } from "react"
import { isDarkTheme } from "../platform/device"

interface Props {
  values: number[]
  labels: string[]
  emptyText?: string
}

interface Point {
  x: number
  y: number
}

let chartSeq = 0

function shortLabel(raw: string): string {
  if (!raw) return ""
  return raw.length > 10 ? raw.slice(5) : raw
}

export function LineChart({ values, labels, emptyText = "暂无趋势数据" }: Props) {
  const idRef = useRef(`gl-chart-${++chartSeq}`)

  useEffect(() => {
    if (values.length === 0) return
    const timer = setTimeout(() => {
      const id = idRef.current
      Taro.createSelectorQuery()
        .select(`#${id}`)
        .fields({ node: true, size: true })
        .exec((res: unknown[]) => {
          const info = res && res[0] ? (res[0] as { node?: { getContext(t: string): CanvasRenderingContext2D; width: number; height: number }; width?: number; height?: number }) : null
          if (!info || !info.node || !info.width || !info.height) return
          const canvas = info.node
          let dpr = 1
          try {
            dpr = Taro.getSystemInfoSync().pixelRatio || 1
          } catch {
            dpr = 1
          }
          const width = info.width
          const height = info.height
          canvas.width = width * dpr
          canvas.height = height * dpr
          const ctx = canvas.getContext("2d")
          if (!ctx) return
          ctx.scale(dpr, dpr)
          draw(ctx, width, height, values, labels)
        })
    }, 60)
    return () => clearTimeout(timer)
  }, [values, labels])

  if (values.length === 0) {
    return (
      <View className="gl-chart-box">
        <View className="gl-chart-empty">{emptyText}</View>
      </View>
    )
  }

  return (
    <View className="gl-chart-box">
      <Canvas type="2d" id={idRef.current} className="gl-chart-canvas" />
    </View>
  )
}

function draw(ctx: CanvasRenderingContext2D, width: number, height: number, values: number[], labels: string[]) {
  const dark = isDarkTheme()
  const colors = dark
    ? { line: "#f5f5f7", fill: "rgba(245,245,247,0.12)", grid: "rgba(255,255,255,0.13)", label: "#b4b4b9", dot: "#f5f5f7" }
    : { line: "#18181b", fill: "rgba(24,24,27,0.10)", grid: "rgba(15,23,42,0.12)", label: "#52525b", dot: "#18181b" }
  const padLeft = 12
  const padRight = 12
  const padTop = 18
  const padBottom = 28
  const plotW = Math.max(1, width - padLeft - padRight)
  const plotH = Math.max(1, height - padTop - padBottom)
  const maxVal = Math.max(...values)
  const minVal = Math.min(...values)
  const span = maxVal - minVal || Math.max(1, Math.abs(maxVal) || 1)
  const padSpan = span * 0.1
  const lo = minVal - padSpan
  const hi = maxVal + padSpan

  ctx.clearRect(0, 0, width, height)
  ctx.lineWidth = 1
  ctx.strokeStyle = colors.grid
  for (let i = 0; i <= 3; i++) {
    const y = padTop + (plotH * i) / 3
    ctx.beginPath()
    ctx.moveTo(padLeft, y)
    ctx.lineTo(width - padRight, y)
    ctx.stroke()
  }

  const points: Point[] = values.map((value, idx) => {
    const x = values.length === 1 ? padLeft + plotW / 2 : padLeft + (plotW * idx) / (values.length - 1)
    const ratio = (value - lo) / (hi - lo)
    const y = padTop + plotH * (1 - Math.min(1, Math.max(0, ratio)))
    return { x, y }
  })

  if (points.length > 1) {
    ctx.beginPath()
    points.forEach((p, i) => {
      if (i === 0) ctx.moveTo(p.x, p.y)
      else ctx.lineTo(p.x, p.y)
    })
    ctx.strokeStyle = colors.line
    ctx.lineWidth = 1.8
    ctx.lineJoin = "round"
    ctx.lineCap = "round"
    ctx.stroke()
    ctx.lineTo(points[points.length - 1].x, padTop + plotH)
    ctx.lineTo(points[0].x, padTop + plotH)
    ctx.closePath()
    ctx.fillStyle = colors.fill
    ctx.fill()
  }

  points.forEach((p, i) => {
    ctx.beginPath()
    ctx.arc(p.x, p.y, i === points.length - 1 ? 4 : 2.2, 0, Math.PI * 2)
    ctx.fillStyle = i === points.length - 1 ? colors.dot : colors.line
    ctx.fill()
  })

  ctx.fillStyle = colors.label
  ctx.font = "10px sans-serif"
  ctx.textBaseline = "top"
  ctx.textAlign = "left"
  const firstLabel = shortLabel(labels[0] || "")
  if (firstLabel) ctx.fillText(firstLabel, padLeft, height - 20)
  if (values.length > 1) {
    ctx.textAlign = "right"
    const lastLabel = shortLabel(labels[labels.length - 1] || "")
    if (lastLabel) ctx.fillText(lastLabel, width - padRight, height - 20)
  }
  ctx.textAlign = "left"
  ctx.fillText(maxVal.toFixed(maxVal >= 100 ? 0 : 2), padLeft, 0)
}

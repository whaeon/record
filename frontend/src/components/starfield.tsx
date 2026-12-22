import { useEffect, useRef } from "react"

type Star = {
  x: number
  y: number
  r: number
  alpha: number
  phase: number
  speed: number
  drift: number
}

// Lightweight canvas starfield: dense tiny dust + a few larger bokeh stars,
// with a slow twinkle. Colors come from --gx-star-rgb / --gx-star-strength so
// light and dark themes share the same component. Static when reduced motion.
export function Starfield({ className }: { className?: string }) {
  const ref = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const canvas = ref.current
    if (!canvas) return
    const ctx = canvas.getContext("2d")
    if (!ctx) return

    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches
    let width = 0
    let height = 0
    let stars: Star[] = []
    let raf = 0
    let rgb = "255,255,255"
    let strength = 1

    function readPalette() {
      const style = getComputedStyle(canvas!)
      const raw = style.getPropertyValue("--gx-star-rgb").trim()
      if (raw) rgb = raw
      const parsed = Number.parseFloat(style.getPropertyValue("--gx-star-strength"))
      strength = Number.isFinite(parsed) ? parsed : 1
    }

    function seed() {
      const count = Math.max(90, Math.min(240, Math.round((width * height) / 9000)))
      stars = Array.from({ length: count }, () => {
        const bokeh = Math.random() > 0.94
        return {
          x: Math.random() * width,
          y: Math.random() * height,
          r: bokeh ? Math.random() * 2.2 + 1.4 : Math.random() * 1.1 + 0.25,
          alpha: bokeh ? Math.random() * 0.22 + 0.12 : Math.random() * 0.55 + 0.12,
          phase: Math.random() * Math.PI * 2,
          speed: Math.random() * 0.0009 + 0.00035,
          drift: (Math.random() - 0.5) * 0.018,
        }
      })
    }

    function paint(t: number) {
      ctx!.clearRect(0, 0, width, height)
      for (const star of stars) {
        const twinkle = reduce ? 1 : 0.62 + 0.38 * Math.sin(t * star.speed + star.phase)
        const alpha = Math.max(0, star.alpha * twinkle * strength)
        ctx!.beginPath()
        ctx!.fillStyle = `rgba(${rgb},${alpha})`
        ctx!.arc(star.x, star.y, star.r, 0, Math.PI * 2)
        ctx!.fill()
      }
    }

    function draw(t: number) {
      paint(t)
      if (!reduce) {
        for (const star of stars) {
          star.x += star.drift
          if (star.x < -4) star.x = width + 4
          else if (star.x > width + 4) star.x = -4
        }
        raf = requestAnimationFrame(draw)
      }
    }

    function resize() {
      const dpr = Math.min(window.devicePixelRatio || 1, 2)
      width = canvas!.clientWidth
      height = canvas!.clientHeight
      canvas!.width = Math.max(1, Math.round(width * dpr))
      canvas!.height = Math.max(1, Math.round(height * dpr))
      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0)
      readPalette()
      seed()
      if (reduce) paint(0)
    }

    resize()
    window.addEventListener("resize", resize)
    if (!reduce) raf = requestAnimationFrame(draw)

    const observer = new MutationObserver(() => {
      readPalette()
      if (reduce) paint(0)
    })
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "style"],
    })

    return () => {
      cancelAnimationFrame(raf)
      window.removeEventListener("resize", resize)
      observer.disconnect()
    }
  }, [])

  return <canvas ref={ref} className={className} aria-hidden="true" />
}

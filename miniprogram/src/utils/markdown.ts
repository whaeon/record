// Lightweight Markdown -> HTML renderer for the mini-program note preview.
// It intentionally handles the common subset used by review notes and keeps
// all colors inherited from the page tokens (no hard-coded theme colors).

function escapeHTML(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
}

function inline(text: string): string {
  let out = escapeHTML(text)
  out = out.replace(/`([^`]+)`/g, '<code style="font-family:monospace;font-size:0.92em">$1</code>')
  out = out.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
  out = out.replace(/\*([^*]+)\*/g, "<em>$1</em>")
  out = out.replace(/\[([^\]]+)\]\(([^)]+)\)/g, "$1")
  return out
}

export function renderMarkdown(markdown: string): string {
  const lines = (markdown || "").replace(/\r\n/g, "\n").split("\n")
  const html: string[] = []
  let inCode = false
  let codeLines: string[] = []
  let listType: "ul" | "ol" | "" = ""
  let paragraph: string[] = []

  const flushParagraph = () => {
    if (paragraph.length > 0) {
      html.push(`<p style="margin:0 0 12px;line-height:1.75">${inline(paragraph.join(" "))}</p>`)
      paragraph = []
    }
  }
  const closeList = () => {
    if (listType) {
      html.push(`</${listType}>`)
      listType = ""
    }
  }

  lines.forEach((rawLine) => {
    const line = rawLine.trimEnd()
    if (line.trim().startsWith("```")) {
      flushParagraph()
      closeList()
      if (!inCode) {
        inCode = true
        codeLines = []
      } else {
        html.push(
          `<pre style="margin:0 0 12px;padding:10px;border:1px solid currentColor;border-radius:8px;white-space:pre-wrap;word-break:break-word;font-family:monospace;font-size:12px;line-height:1.55">${escapeHTML(codeLines.join("\n"))}</pre>`,
        )
        inCode = false
        codeLines = []
      }
      return
    }
    if (inCode) {
      codeLines.push(rawLine)
      return
    }
    const trimmed = line.trim()
    if (!trimmed) {
      flushParagraph()
      closeList()
      return
    }
    const heading = /^(#{1,6})\s+(.*)$/.exec(trimmed)
    if (heading) {
      flushParagraph()
      closeList()
      const level = heading[1].length
      const size = level === 1 ? 22 : level === 2 ? 19 : 16
      html.push(
        `<p style="margin:18px 0 10px;font-size:${size}px;font-weight:650;line-height:1.35">${inline(heading[2])}</p>`,
      )
      return
    }
    if (/^(-{3,}|\*{3,})$/.test(trimmed)) {
      flushParagraph()
      closeList()
      html.push('<hr style="border:none;border-top:1px solid currentColor;opacity:0.25;margin:16px 0" />')
      return
    }
    if (trimmed.startsWith(">")) {
      flushParagraph()
      closeList()
      html.push(
        `<blockquote style="margin:0 0 12px;padding:2px 0 2px 12px;border-left:3px solid currentColor;opacity:0.78;line-height:1.7">${inline(trimmed.replace(/^>\s?/, ""))}</blockquote>`,
      )
      return
    }
    const ul = /^[-*]\s+(.*)$/.exec(trimmed)
    const ol = /^\d+\.\s+(.*)$/.exec(trimmed)
    if (ul || ol) {
      flushParagraph()
      const nextType = ul ? "ul" : "ol"
      if (listType !== nextType) {
        closeList()
        listType = nextType
        html.push(`<${nextType} style="margin:0 0 12px;padding-left:20px;line-height:1.7">`)
      }
      html.push(`<li>${inline((ul ? ul[1] : ol ? ol[1] : "").trim())}</li>`)
      return
    }
    closeList()
    paragraph.push(trimmed)
  })

  if (inCode) {
    html.push(
      `<pre style="margin:0 0 12px;padding:10px;border:1px solid currentColor;border-radius:8px;white-space:pre-wrap;word-break:break-word;font-family:monospace;font-size:12px;line-height:1.55">${escapeHTML(codeLines.join("\n"))}</pre>`,
    )
  }
  flushParagraph()
  closeList()
  return `<div style="font-size:14px;line-height:1.75;word-break:break-word;overflow-wrap:anywhere">${html.join("")}</div>`
}

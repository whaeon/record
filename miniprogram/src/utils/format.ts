function pad2(value: number): string {
  return String(value).padStart(2, "0")
}

function parseDate(iso: string): Date | null {
  if (!iso) return null
  let normalized = iso.trim()
  // Backend timestamps are UTC RFC3339 ("...Z"). Keep legacy values without a
  // timezone as local time so manually stored fixtures still display.
  if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?$/.test(normalized)) {
    normalized += "Z"
  }
  const date = new Date(normalized)
  return Number.isNaN(date.getTime()) ? null : date
}

// formatDateTime renders a timestamp in the device's local timezone as
// YYYY-MM-DD HH:mm.
export function formatDateTime(iso: string): string {
  const date = parseDate(iso)
  if (!date) return iso ? iso.replace("T", " ").slice(0, 16) : ""
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

// formatShortDateTime omits the year for compact list rows.
export function formatShortDateTime(iso: string): string {
  const full = formatDateTime(iso)
  return /^\d{4}-\d{2}-\d{2} /.test(full) ? full.slice(5) : full
}

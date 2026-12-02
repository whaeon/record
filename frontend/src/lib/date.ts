import { listCalendar } from "@/api/calendar"

function pad(n: number): string {
  return String(n).padStart(2, "0")
}

function toISO(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

function parseISO(iso: string): Date {
  return new Date(Number(iso.slice(0, 4)), Number(iso.slice(5, 7)) - 1, Number(iso.slice(8, 10)))
}

const WEEKDAYS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"]

const tradingDays = new Set<string>()
let ready = false
let version = 0
let inflight: Promise<void> | null = null
const listeners = new Set<() => void>()

export const CALENDAR_FROM = "2020-01-01"
export const CALENDAR_TO = "2028-12-31"

function emit() {
  version += 1
  listeners.forEach((fn) => fn())
}

export function subscribeCalendar(fn: () => void): () => void {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

export function getCalendarVersion(): number {
  return version
}

export function calendarReady(): boolean {
  return ready
}

export async function loadCalendar(): Promise<void> {
  if (ready && tradingDays.size > 0) return
  if (inflight) return inflight
  inflight = listCalendar(CALENDAR_FROM, CALENDAR_TO)
    .then((days) => {
      tradingDays.clear()
      for (const d of days) {
        if (d.is_trading_day) tradingDays.add(d.date)
      }
      ready = true
      emit()
    })
    .finally(() => {
      inflight = null
    })
  return inflight
}

export function todayISO(): string {
  return toISO(new Date())
}

export function weekdayLabel(iso: string): string {
  return WEEKDAYS[parseISO(iso).getDay()] ?? ""
}

export function monthTitle(iso: string): string {
  return `${iso.slice(0, 4)}年${Number(iso.slice(5, 7))}月`
}

export function noteDateLabel(iso: string): string {
  return `${Number(iso.slice(5, 7))}月${Number(iso.slice(8, 10))}日`
}

export function daysAgoISO(days: number): string {
  const d = new Date()
  d.setDate(d.getDate() - days)
  return toISO(d)
}

export function formatPercent(rate: number): string {
  return `${(rate * 100).toFixed(1)}%`
}

export function isTradingDay(iso: string): boolean {
  return tradingDays.has(iso)
}

function shiftISO(iso: string, days: number): string {
  const d = parseISO(iso)
  d.setDate(d.getDate() + days)
  return toISO(d)
}

export function lastTradingDayOnOrBefore(iso: string): string {
  let cur = iso
  for (let i = 0; i < 4000; i++) {
    if (isTradingDay(cur)) return cur
    cur = shiftISO(cur, -1)
  }
  return iso
}

export function previousTradingDay(iso: string): string {
  return lastTradingDayOnOrBefore(shiftISO(iso, -1))
}

export function thisMonthTradingRange(today = todayISO()): { from: string; to: string } {
  const to = lastTradingDayOnOrBefore(today)
  const month = today.slice(0, 7)
  let from = `${month}-01`
  for (let i = 0; i < 32 && from.slice(0, 7) === month; i++) {
    if (isTradingDay(from)) break
    from = shiftISO(from, 1)
  }
  return { from, to }
}

export function lastTwoMonthsTradingRange(today = todayISO()): { from: string; to: string } {
  const to = lastTradingDayOnOrBefore(today)
  const start = parseISO(today)
  start.setDate(1)
  start.setMonth(start.getMonth() - 1)
  const month = `${start.getFullYear()}-${pad(start.getMonth() + 1)}`
  let from = `${month}-01`
  for (let i = 0; i < 32 && from.slice(0, 7) === month; i++) {
    if (isTradingDay(from)) break
    from = shiftISO(from, 1)
  }
  return { from, to }
}

export type RangePreset = "month" | "2months" | "all"

export function matchRangePreset(
  from: string,
  to: string,
  existingDates: string[]
): RangePreset | null {
  const twoMonths = lastTwoMonthsTradingRange()
  if (from === twoMonths.from && to === twoMonths.to) return "2months"
  const month = thisMonthTradingRange()
  if (from === month.from && to === month.to) return "month"
  if (existingDates.length > 0) {
    const allFrom = existingDates[0]
    const allTo = existingDates[existingDates.length - 1]
    if (from === allFrom && to === allTo) return "all"
  }
  return null
}

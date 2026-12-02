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
  if (tradingDays.size === 0) return iso
  let cur = iso
  for (let i = 0; i < 4000; i++) {
    if (isTradingDay(cur)) return cur
    cur = shiftISO(cur, -1)
  }
  return iso
}

export function firstTradingDayOnOrAfter(iso: string): string {
  if (tradingDays.size === 0) return iso
  let cur = iso
  for (let i = 0; i < 4000; i++) {
    if (isTradingDay(cur)) return cur
    cur = shiftISO(cur, 1)
  }
  return iso
}

function addCalendarMonths(iso: string, months: number): string {
  const y = Number(iso.slice(0, 4))
  const m = Number(iso.slice(5, 7)) - 1
  const d = Number(iso.slice(8, 10))
  const dt = new Date(y, m + months, 1)
  const last = new Date(dt.getFullYear(), dt.getMonth() + 1, 0).getDate()
  dt.setDate(Math.min(d, last))
  return toISO(dt)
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
  let from = firstTradingDayOnOrAfter(addCalendarMonths(today, -2))
  if (from > to) from = to
  return { from, to }
}

export function clipRangeToExistingDates(
  range: { from: string; to: string },
  existingDates: string[]
): { from: string; to: string } {
  if (existingDates.length === 0) return range
  let lo: string | null = null
  let hi: string | null = null
  for (const d of existingDates) {
    if (d < range.from || d > range.to) continue
    if (lo === null || d < lo) lo = d
    if (hi === null || d > hi) hi = d
  }
  if (lo === null || hi === null) return range
  return { from: lo, to: hi }
}

export type RangePreset = "month" | "2months" | "all"

function rangeEquals(
  a: { from: string; to: string },
  from: string,
  to: string
): boolean {
  return a.from === from && a.to === to
}

export function allTradingRange(existingDates: string[], today = todayISO()): { from: string; to: string } {
  if (existingDates.length > 0) {
    return { from: existingDates[0], to: existingDates[existingDates.length - 1] }
  }
  return { from: CALENDAR_FROM, to: lastTradingDayOnOrBefore(today) }
}

export function matchRangePreset(
  from: string,
  to: string,
  existingDates: string[]
): RangePreset | null {
  const rawMonth = thisMonthTradingRange()
  const month = clipRangeToExistingDates(rawMonth, existingDates)
  if (rangeEquals(month, from, to) || rangeEquals(rawMonth, from, to)) return "month"
  const rawTwo = lastTwoMonthsTradingRange()
  const twoMonths = clipRangeToExistingDates(rawTwo, existingDates)
  if (rangeEquals(twoMonths, from, to) || rangeEquals(rawTwo, from, to)) return "2months"
  const all = allTradingRange(existingDates)
  if (rangeEquals(all, from, to)) return "all"
  return null
}

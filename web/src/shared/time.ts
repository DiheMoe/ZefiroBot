// 和 QQ 里一样按北京时间显示，不看浏览器的时区。
export const beijingTimeZone = 'Asia/Shanghai'

// 中国不用夏令时，所以北京时间的偏移固定是 8 小时。
const beijingOffsetMs = 8 * 60 * 60_000
const minuteMs = 60_000
const dayMs = 24 * 60 * minuteMs

const timeFormat = new Intl.DateTimeFormat('zh-CN', { timeZone: beijingTimeZone, hour: '2-digit', minute: '2-digit', hour12: false })
const clockFormat = new Intl.DateTimeFormat('zh-CN', { timeZone: beijingTimeZone, hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const dayFormat = new Intl.DateTimeFormat('zh-CN', { timeZone: beijingTimeZone, month: 'long', day: 'numeric' })
const yearDayFormat = new Intl.DateTimeFormat('zh-CN', { timeZone: beijingTimeZone, year: 'numeric', month: 'long', day: 'numeric' })

function beijingDay(date: Date): number {
  return Math.floor((date.getTime() + beijingOffsetMs) / dayMs)
}

function beijingYear(date: Date): number {
  return new Date(date.getTime() + beijingOffsetMs).getUTCFullYear()
}

export function formatDay(iso: string, now = new Date()): string {
  const date = new Date(iso)
  return (beijingYear(date) === beijingYear(now) ? dayFormat : yearDayFormat).format(date)
}

export function formatDateTime(iso: string): string {
  return `${formatDay(iso)} ${formatTime(iso)}`
}

export function formatTime(iso: string): string {
  return timeFormat.format(new Date(iso))
}

export function formatClock(iso: string): string {
  return clockFormat.format(new Date(iso))
}

export function sameDay(a: string, b: string): boolean {
  return beijingDay(new Date(a)) === beijingDay(new Date(b))
}

// formatRelative 的结果可能以数字开头或结尾，和中文拼在一起时要用 spaced，中文和数字之间才有空格。
export function spaced(...parts: string[]): string {
  return parts.reduce((text, part) => {
    const gap = (/\d$/.test(text) && /^\p{Script=Han}/u.test(part)) || (/\p{Script=Han}$/u.test(text) && /^\d/.test(part))
    return gap ? `${text} ${part}` : text + part
  })
}

export function formatRelative(iso: string, now = new Date()): string {
  const date = new Date(iso)
  const ago = now.getTime() - date.getTime()
  if (ago < minuteMs)
    return '刚刚'
  if (ago < 60 * minuteMs)
    return `${Math.floor(ago / minuteMs)} 分钟前`
  const days = beijingDay(now) - beijingDay(date)
  if (days === 0)
    return `${Math.floor(ago / (60 * minuteMs))} 小时前`
  if (days === 1)
    return `昨天 ${timeFormat.format(date)}`
  return formatDay(iso, now)
}

function twoDigits(n: number): string {
  return String(n).padStart(2, '0')
}

function beijingDate(iso: string): Date {
  return new Date(Date.parse(iso) + beijingOffsetMs)
}

function yearMonth(date: Date): string {
  return `${date.getUTCFullYear()}-${twoDigits(date.getUTCMonth() + 1)}`
}

// 写法要和 QQ 的“用量 按天”一样。
export function formatMonthDay(iso: string): string {
  const date = beijingDate(iso)
  return `${twoDigits(date.getUTCMonth() + 1)}-${twoDigits(date.getUTCDate())}`
}

// 写法要和 QQ 的“用量 按月”一样。
export function formatYearMonth(iso: string): string {
  return yearMonth(beijingDate(iso))
}

export function formatDate(iso: string): string {
  const date = beijingDate(iso)
  return `${yearMonth(date)}-${twoDigits(date.getUTCDate())}`
}

export function daysBetween(from: string, until: string): string[] {
  const labels: string[] = []
  for (let t = Date.parse(from); t < Date.parse(until); t += dayMs)
    labels.push(formatMonthDay(new Date(t).toISOString()))
  return labels
}

export function monthsBetween(from: string, until: string): string[] {
  const start = beijingDate(from)
  const end = beijingDate(until).getTime()
  const labels: string[] = []
  for (let month = start.getUTCMonth(); Date.UTC(start.getUTCFullYear(), month, 1) < end; month++)
    labels.push(yearMonth(new Date(Date.UTC(start.getUTCFullYear(), month, 1))))
  return labels
}

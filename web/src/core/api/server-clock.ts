import { useEffect, useState } from 'react'

// 重设密码的命令和待确认的任务什么时候过期，是主程序按它自己的时钟判定的，浏览器的时钟可能快或者慢，所以剩余时间要按主程序的时间算。
let offsetMs = 0
const listeners = new Set<() => void>()

function serverNow(): number {
  return Date.now() + offsetMs
}

// 响应的 Date 头只精确到秒，所以差得不到 1 秒时不改，免得每个响应都让页面重新渲染。
export function noteServerClock(response: Response) {
  const date = Date.parse(response.headers.get('Date') ?? '')
  if (Number.isNaN(date))
    return
  const offset = date - Date.now()
  if (Math.abs(offset - offsetMs) < 1000)
    return
  offsetMs = offset
  listeners.forEach(listener => listener())
}

export function useServerNow(intervalMs: number): number {
  const [now, setNow] = useState(serverNow)
  useEffect(() => {
    const tick = () => setNow(serverNow())
    const timer = window.setInterval(tick, intervalMs)
    listeners.add(tick)
    return () => {
      window.clearInterval(timer)
      listeners.delete(tick)
    }
  }, [intervalMs])
  return now
}

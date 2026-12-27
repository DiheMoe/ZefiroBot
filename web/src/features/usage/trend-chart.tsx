import type { ECharts } from 'echarts'
import type { UsageTrend } from '@/core/api'
import { useEffect, useRef, useState } from 'react'
import { UsageDays, UsageMonths } from '@/core/api'
import { useDarkTheme } from '@/shared/color-scheme'
import { formatUSD, microPerDollar } from '@/shared/money'
import { formatMonthDay, formatYearMonth, recentDays, recentMonths } from '@/shared/time'
import { ErrorAlert } from '@/shared/ui'

const spans = {
  days: { count: UsageDays, label: formatMonthDay, axis: recentDays, type: 'line' },
  months: { count: UsageMonths, label: formatYearMonth, axis: recentMonths, type: 'bar' },
} as const

export type TrendSpan = keyof typeof spans

function series(trend: UsageTrend, span: TrendSpan): { labels: string[], costMicroUSD: number[] } {
  const { count, label, axis } = spans[span]
  const spent = new Map(trend.periods.map(period => [label(period.start), period.spend.cost_micro_usd]))
  const labels = axis(trend.at, count)
  return { labels, costMicroUSD: labels.map(key => spent.get(key) ?? 0) }
}

// 颜色变量的值是 light-dark()，图表库不认，放到元素上才能读出现在的颜色。
function cssColor(container: HTMLElement, name: string): string {
  const probe = container.appendChild(document.createElement('span'))
  probe.style.color = `var(${name})`
  const color = getComputedStyle(probe).color
  probe.remove()
  return color
}

export function TrendChart({ trend, span }: { trend: UsageTrend, span: TrendSpan }) {
  const containerRef = useRef<HTMLDivElement>(null)
  // 颜色是画的时候取的，所以换深浅色时要重画。
  const dark = useDarkTheme()
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (failed)
      return
    const container = containerRef.current!
    let chart: ECharts | undefined
    let disposed = false
    const observer = new ResizeObserver(() => chart?.resize())
    observer.observe(container)
    void import('echarts').then((echarts) => {
      if (disposed)
        return
      const { labels, costMicroUSD } = series(trend, span)
      const accent = cssColor(container, '--color-blue-700')
      const muted = cssColor(container, '--color-gray-900')
      const line = cssColor(container, '--color-gray-400')
      const font = getComputedStyle(container).fontFamily
      const surface = cssColor(container, '--color-background-100')
      const ink = cssColor(container, '--color-gray-1000')
      chart = echarts.init(container, undefined, { renderer: 'svg' })
      chart.setOption({
        backgroundColor: 'transparent',
        textStyle: { fontFamily: font },
        animation: false,
        grid: { left: 0, right: 8, top: 8, bottom: 0, containLabel: true },
        tooltip: {
          trigger: 'axis',
          backgroundColor: surface,
          borderColor: line,
          borderRadius: 6,
          textStyle: { color: ink, fontSize: 13 },
          axisPointer: { lineStyle: { color: muted, type: 'solid' }, shadowStyle: { color: line, opacity: 0.5 } },
          valueFormatter: (_value: unknown, dataIndex: number) => formatUSD(costMicroUSD[dataIndex]),
        },
        xAxis: { type: 'category', data: labels, axisLine: { lineStyle: { color: line } }, axisTick: { show: false }, axisLabel: { color: muted, fontSize: 12 } },
        yAxis: { type: 'value', splitLine: { lineStyle: { color: line } }, splitNumber: 3, axisLabel: { color: muted, fontSize: 12, formatter: (value: number) => `$${value}` } },
        series: [{
          type: spans[span].type,
          data: costMicroUSD.map(micro => micro / microPerDollar),
          name: '费用',
          color: accent,
          lineStyle: { width: 1.5 },
          showSymbol: false,
          barMaxWidth: 24,
          itemStyle: { borderRadius: [2, 2, 0, 0] },
          areaStyle: spans[span].type === 'line' ? { color: accent, opacity: 0.1 } : undefined,
        }],
      })
    }, () => {
      if (!disposed)
        setFailed(true)
    })
    return () => {
      disposed = true
      observer.disconnect()
      chart?.dispose()
    }
  }, [trend, span, dark, failed])

  // 发版以后旧页面要的 echarts 文件已经不在服务器上，重试也拿不到，所以让用户刷新页面。
  if (failed)
    return <ErrorAlert error="图表加载失败，请刷新页面" />
  return <div ref={containerRef} className="h-60 w-full" role="img" aria-label={span === 'days' ? `近 ${UsageDays} 天每日费用` : `近 ${UsageMonths} 个月每月费用`} />
}

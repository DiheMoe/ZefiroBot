import type { EChartsOption } from 'echarts'

interface DrawSession {
  active: boolean
  cleanups: (() => void)[]
}

let nextMermaidId = 0

function sourceOf(figure: HTMLElement): HTMLPreElement {
  return figure.querySelector('pre')!
}

function show(figure: HTMLElement, output: HTMLElement, drawing: DrawSession): () => void {
  const source = sourceOf(figure)
  figure.append(output)
  source.hidden = true
  const revert = () => {
    output.remove()
    source.hidden = false
  }
  drawing.cleanups.push(revert)
  return revert
}

async function drawMermaid(figures: HTMLElement[], dark: boolean, drawing: DrawSession): Promise<void> {
  const { default: mermaid } = await import('mermaid')
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    suppressErrorRendering: true,
    theme: dark ? 'dark' : 'default',
    fontFamily: 'sans-serif',
    htmlLabels: false,
    // Mermaid 12 默认用 ELK 排版，每张流程图都要多下载约 450 KB。
    // 所以改回 Mermaid 11 的默认值 dagre，zfolio 用的就是 Mermaid 11。
    // 其余几项也改回 Mermaid 11 的外观和尺寸，padding 照 zfolio 的设。
    layout: 'dagre',
    look: 'classic',
    flowchart: { padding: 16, minNodeWidth: 0, wrappingWidth: 200 },
    state: { minNodeWidth: 0 },
  })
  for (const figure of figures) {
    const id = `mermaid-${nextMermaidId++}`
    try {
      const { svg } = await mermaid.render(id, sourceOf(figure).textContent)
      if (!drawing.active)
        return
      const output = document.createElement('div')
      output.className = 'diagram-output'
      output.innerHTML = svg
      // Mermaid 默认把图缩到正文的宽度，手机上字会小得看不清。
      // 所以按原始宽度显示，放不下时和代码块一样横向滚动。
      const image = output.querySelector('svg')
      if (image?.style.maxWidth) {
        image.setAttribute('width', image.style.maxWidth)
        image.style.removeProperty('max-width')
      }
      show(figure, output, drawing)
    }
    catch {
      // 语法错误时 Mermaid 可能把渲染用的临时节点留在 body 里。
      document.getElementById(id)?.remove()
      document.getElementById(`d${id}`)?.remove()
    }
  }
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

// 选项可以嵌在 baseOption、options 和 media 里，所以每一层都要清理。
function sanitizeChart(value: unknown): void {
  if (Array.isArray(value)) {
    value.forEach(sanitizeChart)
    return
  }
  if (!isObject(value))
    return
  for (const [key, child] of Object.entries(value)) {
    if (key === 'toolbox') {
      delete value[key]
      continue
    }
    if ((key === 'link' || key === 'sublink') && !(typeof child === 'string' && /^https?:\/\//i.test(child))) {
      delete value[key]
      continue
    }
    if (key === 'tooltip') {
      for (const tooltip of [child].flat()) {
        if (isObject(tooltip))
          tooltip.renderMode = 'richText'
      }
    }
    sanitizeChart(child)
  }
}

// 选项只用 JSON.parse 读，JSON 里写不出函数，原文也就没法让 ECharts 执行代码。
// ECharts 用 innerHTML 显示 HTML 模式的提示框和工具箱里的数据视图，formatter、标题这些字符串会变成真的标签。
// 所以每一处 tooltip 都改用 richText 画在画布上，工具箱整个去掉。
// 标题和数据项的 link 和 sublink 点击后交给 window.open，只留 http 和 https 的地址。
export function parseChartOption(text: string): Record<string, unknown> | null {
  try {
    const option: unknown = JSON.parse(text)
    if (!isObject(option))
      return null
    sanitizeChart(option)
    return option
  }
  catch {
    return null
  }
}

// _height 不是 ECharts 的选项，是 zfolio 约定的图表高度。
// 范围和默认值要和 zfolio 的一样，否则网页和图片里的图表不一样高。
function takeHeight(option: Record<string, unknown>): number {
  const height = option._height
  delete option._height
  return typeof height === 'number' && height >= 160 && height <= 1200 ? height : 340
}

// chartColors 加上 drawCharts 里按深浅色切换的首色，和 zfolio 的 light、dark 两套配色一样，否则网页和图片里的图表颜色不同。
const chartColors = ['#0ea5e9', '#10b981', '#f59e0b', '#ec4899', '#8b5cf6']

// zfolio 用的是 ECharts 5，ECharts 6 换了默认的位置、大小和热力图的颜色，所以在这里改回去。
// 网页不能也装 ECharts 5，因为它有跨站脚本漏洞，6.1 才修好。
const chartDefaults = {
  gradientColor: ['#f6efa6', '#d88273', '#bf444c'],
  title: { left: 0, top: 0 },
  legend: { top: 0, bottom: null },
  grid: { left: '10%', top: 60, bottom: 70 },
  pie: { radius: [0, '75%'] },
  radar: { radius: '75%' },
}

async function drawCharts(figures: HTMLElement[], dark: boolean, drawing: DrawSession): Promise<void> {
  const [echarts, { default: darkTheme }] = await Promise.all([import('echarts'), import('echarts/lib/theme/dark.js')])
  if (!drawing.active)
    return
  for (const figure of figures) {
    const option = parseChartOption(sourceOf(figure).textContent)
    if (!option)
      continue
    const output = document.createElement('div')
    output.className = 'diagram-output'
    output.style.height = `${takeHeight(option)}px`
    const revert = show(figure, output, drawing)
    const chart = echarts.init(output, echarts.util.merge(echarts.util.clone(chartDefaults), dark ? darkTheme : {}))
    try {
      chart.setOption({ backgroundColor: 'transparent', color: [dark ? '#38bdf8' : '#2563eb', ...chartColors], ...option } as EChartsOption)
      if (chart.getZr().storage.getDisplayList(true).length === 0)
        throw new Error('图表是空的')
    }
    catch {
      chart.dispose()
      revert()
      continue
    }
    const observer = new ResizeObserver(() => chart.resize())
    observer.observe(output)
    drawing.cleanups.push(() => {
      observer.disconnect()
      chart.dispose()
    })
  }
}

// 画不出来的图保留原始代码块，模块加载失败时也一样。
export function drawDiagrams(root: HTMLElement, dark: boolean): () => void {
  const drawing: DrawSession = { active: true, cleanups: [] }
  const figures = [...root.querySelectorAll<HTMLElement>('figure[data-diagram]')]
  const mermaidFigures = figures.filter(figure => figure.dataset.diagram === 'mermaid')
  const chartFigures = figures.filter(figure => figure.dataset.diagram === 'echarts')
  if (mermaidFigures.length > 0)
    drawMermaid(mermaidFigures, dark, drawing).catch(() => {})
  if (chartFigures.length > 0)
    drawCharts(chartFigures, dark, drawing).catch(() => {})
  return () => {
    drawing.active = false
    for (const cleanup of drawing.cleanups)
      cleanup()
  }
}

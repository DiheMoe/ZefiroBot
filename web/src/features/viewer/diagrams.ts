import type { ECharts, EChartsOption } from 'echarts'
import type { MermaidConfig } from 'mermaid'
import { chartTheme, diagramPalette, mermaidTheme } from './diagram-theme'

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

function choosesTheme(source: string): boolean {
  const settings = /^\s*---[ \t]*\n([\s\S]*?)\n---/.exec(source)?.[1] ?? ''
  return /%%\{\s*init(?:ialize)?\s*:[^%]*\btheme/.test(source) || /\btheme(?:Variables)?\s*:/.test(settings)
}

async function drawMermaid(figures: HTMLElement[], dark: boolean, drawing: DrawSession): Promise<void> {
  const { default: mermaid } = await import('mermaid')
  const palette = diagramPalette(dark)
  const { fontFamily } = getComputedStyle(figures[0])
  const pageTheme: MermaidConfig = {
    theme: 'base',
    themeVariables: mermaidTheme(palette, fontFamily),
    // 默认的底色是半透明的，连线会从文字后面透出来。
    themeCSS: `.edgeLabel rect, .edgeLabel .background { opacity: 1; fill: ${palette.surface} !important; }`,
  }
  for (const figure of figures) {
    const id = `mermaid-${nextMermaidId++}`
    const source = sourceOf(figure).textContent
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      suppressErrorRendering: true,
      fontFamily,
      htmlLabels: false,
      // Mermaid 12 默认用 ELK 排版，每张流程图都要多下载约 450 KB。
      // 所以改回 Mermaid 11 的默认值 dagre，zfolio 用的就是 Mermaid 11。
      // 其余几项也改回 Mermaid 11 的外观和尺寸，padding 照 zfolio 的设。
      // 思维导图用 dagre 会排成很宽的一棵树，手机上放不下。
      layout: /^\s*mindmap\s*$/m.test(source) ? 'cose-bilkent' : 'dagre',
      look: 'classic',
      flowchart: { padding: 16, minNodeWidth: 0, wrappingWidth: 200 },
      state: { minNodeWidth: 0 },
      ...(choosesTheme(source) ? { theme: dark ? 'dark' : 'default' } : pageTheme),
    })
    try {
      const { svg } = await mermaid.render(id, source)
      if (!drawing.active)
        return
      const output = document.createElement('div')
      output.className = 'diagram-output'
      output.innerHTML = svg
      // Mermaid 默认把图缩到正文的宽度，手机上字会小得看不清，所以最多缩到一半，再放不下就横向滚动。
      const image = output.querySelector('svg')
      const width = image?.style.maxWidth
      if (width) {
        image.style.width = `max(${width} / 2, min(${width}, 100%))`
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

function tightGrid(option: Record<string, unknown>): Record<string, unknown> {
  const [legend] = [option.legend].flat()
  const horizontal = !isObject(legend) || legend.orient !== 'vertical'
  if (option.grid !== undefined || !(option.xAxis ?? option.yAxis) || option.visualMap || option.timeline || !horizontal)
    return {}
  const legendBelow = isObject(legend) && (legend.bottom !== undefined || legend.top === 'bottom')
  const top = option.title || (legend && !legendBelow) ? 56 : 20
  const bottom = option.dataZoom ? 60 : legendBelow ? 40 : 8
  return { grid: { left: 6, right: 16, top, bottom, outerBoundsMode: 'same' } }
}

// 雷达图默认占满整个高度，最上面的指标名会和标题、图例叠在一起。
// 标题和图例有多高要画出来才知道，所以先把雷达图缩成一点画一遍。
function lowerRadar(chart: ECharts, option: Record<string, unknown>): Record<string, unknown> {
  const radars = [option.radar].flat()
  const [radar] = radars
  const legends = [option.legend ?? []].flat().filter(legend => isObject(legend) && legend.orient !== 'vertical')
  if (radars.length !== 1 || !isObject(radar) || radar.center !== undefined || radar.radius !== undefined || !(option.title || legends.length > 0))
    return {}
  chart.setOption({ ...option, legend: legends, radar: { ...radar, radius: 0, axisName: { show: false } }, animation: false } as EChartsOption)
  const height = chart.getHeight()
  let top = 0
  let bottom = height - 4
  for (const shape of chart.getZr().storage.getDisplayList(true)) {
    if (shape.type !== 'tspan')
      continue
    const text = shape.getPaintRect()
    if (text.y + text.height < height / 2 - 24)
      top = Math.max(top, text.y + text.height + 8)
    if (text.y > height / 2 + 24)
      bottom = Math.min(bottom, text.y - 8)
  }
  if (top === 0)
    return {}
  const nameHeight = 32
  const radius = Math.min(Math.min(chart.getWidth(), height) * 0.375, Math.max(40, (bottom - top) / 2 - nameHeight))
  return { radar: { ...radar, center: ['50%', (top + bottom) / 2], radius } }
}

async function drawCharts(figures: HTMLElement[], dark: boolean, drawing: DrawSession): Promise<void> {
  const echarts = await import('echarts')
  if (!drawing.active)
    return
  const theme = echarts.util.merge(echarts.util.clone(chartDefaults), chartTheme(diagramPalette(dark), getComputedStyle(figures[0]).fontFamily))
  for (const figure of figures) {
    const option = parseChartOption(sourceOf(figure).textContent)
    if (!option)
      continue
    const output = document.createElement('div')
    output.className = 'diagram-output'
    output.style.height = `${takeHeight(option)}px`
    const revert = show(figure, output, drawing)
    const chart = echarts.init(output, theme)
    try {
      chart.setOption({ ...option, ...tightGrid(option), ...lowerRadar(chart, option) } as EChartsOption, true)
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

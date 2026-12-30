interface DiagramPalette {
  dark: boolean
  accent: string
  text: string
  muted: string
  border: string
  strongBorder: string
  surface: string
}

// 强调色照 zfolio，其余照 style.css 里的灰阶，写成固定的颜色是因为 Mermaid 和 ECharts 不认 light-dark()。
const light: DiagramPalette = { dark: false, accent: '#2563eb', text: '#171717', muted: '#666666', border: '#e8e8e8', strongBorder: '#c9c9c9', surface: '#ffffff' }
const dark: DiagramPalette = { dark: true, accent: '#38bdf8', text: '#ededed', muted: '#a1a1a1', border: '#2a2a2a', strongBorder: '#454545', surface: '#141414' }

export function diagramPalette(isDark: boolean): DiagramPalette {
  return isDark ? dark : light
}

function chartColors(palette: DiagramPalette): string[] {
  return [palette.accent, '#10b981', '#f59e0b', '#ec4899', '#8b5cf6', '#0ea5e9']
}

function mix(top: string, base: string, ratio: number): string {
  const channel = (color: string, i: number) => Number.parseInt(color.slice(1 + i * 2, 3 + i * 2), 16)
  return `#${[0, 1, 2].map(i => Math.round(channel(top, i) * ratio + channel(base, i) * (1 - ratio)).toString(16).padStart(2, '0')).join('')}`
}

export function mermaidTheme(palette: DiagramPalette, fontFamily: string): Record<string, string | boolean> {
  const { accent, text, muted, border, strongBorder, surface } = palette
  const note = '#f59e0b'
  const danger = '#ef4444'
  const node = mix(accent, surface, palette.dark ? 0.2 : 0.1)
  const nodeBorder = mix(accent, surface, 0.7)
  const plain = mix(muted, surface, 0.12)
  const scale = Object.fromEntries(Array.from({ length: 12 }, (_, i) => {
    const colors = chartColors(palette)
    const color = colors[i % colors.length]
    return [
      [`pie${i + 1}`, mix(color, surface, 0.42)],
      [`cScale${i}`, mix(color, surface, 0.42)],
      [`cScaleLabel${i}`, text],
      [`cScaleInv${i}`, text],
      [`cScalePeer${i}`, mix(color, surface, 0.7)],
      [`git${i}`, mix(color, surface, 0.8)],
      [`gitBranchLabel${i}`, palette.dark ? surface : text],
      [`fillType${i}`, mix(color, surface, 0.42)],
    ]
  }).flat())
  return {
    darkMode: palette.dark,
    fontFamily,
    background: surface,
    primaryColor: node,
    primaryTextColor: text,
    primaryBorderColor: nodeBorder,
    secondaryColor: plain,
    secondaryTextColor: text,
    secondaryBorderColor: border,
    tertiaryColor: surface,
    tertiaryTextColor: text,
    tertiaryBorderColor: border,
    textColor: text,
    titleColor: text,
    lineColor: muted,
    arrowheadColor: muted,
    nodeTextColor: text,
    clusterBkg: mix(accent, surface, 0.04),
    clusterBorder: border,
    edgeLabelBackground: surface,
    noteBkgColor: mix(note, surface, palette.dark ? 0.22 : 0.14),
    noteTextColor: text,
    noteBorderColor: mix(note, surface, 0.6),
    actorLineColor: muted,
    labelBoxBkgColor: plain,
    labelBoxBorderColor: strongBorder,
    activationBkgColor: mix(accent, surface, 0.25),
    activationBorderColor: nodeBorder,
    sequenceNumberColor: surface,
    transitionColor: muted,
    altBackground: plain,
    compositeBackground: surface,
    compositeTitleBackground: plain,
    compositeBorder: nodeBorder,
    innerEndBackground: nodeBorder,
    specialStateColor: muted,
    rowOdd: surface,
    rowEven: plain,
    sectionBkgColor: mix(accent, surface, 0.06),
    sectionBkgColor2: mix(accent, surface, 0.06),
    altSectionBkgColor: surface,
    excludeBkgColor: plain,
    gridColor: border,
    taskBkgColor: mix(accent, surface, 0.3),
    taskBorderColor: nodeBorder,
    activeTaskBkgColor: mix(accent, surface, 0.5),
    activeTaskBorderColor: accent,
    doneTaskBkgColor: plain,
    doneTaskBorderColor: strongBorder,
    critBkgColor: mix(danger, surface, 0.3),
    critBorderColor: danger,
    todayLineColor: danger,
    taskTextColor: text,
    taskTextDarkColor: text,
    taskTextLightColor: text,
    taskTextOutsideColor: text,
    pieTitleTextColor: text,
    pieSectionTextColor: text,
    pieLegendTextColor: text,
    pieStrokeColor: surface,
    pieOuterStrokeColor: border,
    pieOpacity: '1',
    ...scale,
  }
}

export function chartTheme(palette: DiagramPalette, fontFamily: string): Record<string, unknown> {
  const { text, muted, border, strongBorder, surface } = palette
  const label = { color: muted, fontFamily }
  const stripes = { areaStyle: { color: ['transparent', mix(muted, surface, 0.06)] } }
  const axis = {
    axisLine: { lineStyle: { color: strongBorder } },
    axisTick: { lineStyle: { color: strongBorder } },
    axisLabel: label,
    nameTextStyle: label,
    splitLine: { lineStyle: { color: border } },
    splitArea: stripes,
  }
  return {
    darkMode: palette.dark,
    color: chartColors(palette),
    backgroundColor: 'transparent',
    textStyle: { color: text, fontFamily },
    title: { textStyle: { color: text }, subtextStyle: { color: muted } },
    legend: { textStyle: { color: muted }, pageTextStyle: { color: muted } },
    categoryAxis: axis,
    valueAxis: axis,
    timeAxis: axis,
    logAxis: axis,
    radar: { axisName: label, axisLine: { lineStyle: { color: border } }, splitLine: { lineStyle: { color: border } }, splitArea: stripes },
    visualMap: { textStyle: label },
    dataZoom: { borderColor: border, textStyle: label },
    timeline: { label, lineStyle: { color: strongBorder } },
    calendar: {
      itemStyle: { color: surface, borderColor: border },
      dayLabel: label,
      monthLabel: label,
      yearLabel: label,
      splitLine: { lineStyle: { color: strongBorder } },
    },
    gauge: {
      title: { color: muted },
      detail: { color: text },
      axisLabel: { color: muted },
      axisLine: { lineStyle: { color: [[1, border]] } },
    },
    graph: { lineStyle: { color: strongBorder }, label: { color: text } },
    sankey: { label: { color: text } },
    pie: { itemStyle: { borderColor: surface, borderWidth: 1 } },
    ...(palette.dark ? { line: { symbol: 'circle' } } : {}),
  }
}

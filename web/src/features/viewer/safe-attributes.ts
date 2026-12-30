import type { Token } from 'markdown-it'

const properties = new Set([
  'color',
  'background',
  'background-color',
  'opacity',
  'font-size',
  'font-weight',
  'font-style',
  'font-family',
  'line-height',
  'letter-spacing',
  'text-align',
  'text-decoration',
  'text-decoration-color',
  'text-decoration-style',
  'text-underline-offset',
  'text-transform',
  'text-indent',
  'white-space',
  'word-break',
  'overflow-wrap',
  'vertical-align',
  'padding',
  'padding-top',
  'padding-right',
  'padding-bottom',
  'padding-left',
  'margin',
  'margin-top',
  'margin-right',
  'margin-bottom',
  'margin-left',
  'border',
  'border-top',
  'border-right',
  'border-bottom',
  'border-left',
  'border-color',
  'border-width',
  'border-style',
  'border-radius',
  'box-shadow',
  'width',
  'max-width',
  'min-width',
  'height',
  'max-height',
  'min-height',
  'box-sizing',
  'overflow',
  'display',
  'gap',
  'row-gap',
  'column-gap',
  'align-items',
  'justify-content',
  'flex',
  'flex-grow',
  'flex-shrink',
  'flex-basis',
  'flex-direction',
  'flex-wrap',
  'grid-template-columns',
  'grid-column',
  'grid-row',
])

const displays = new Set(['inline', 'inline-block', 'block', 'flex', 'inline-flex', 'grid', 'inline-grid', 'none'])

// 不放行 url()、image-set() 和 src()，因为加载外面的图片会把读者的 IP 告诉图片所在的网站。
const functions = new Set([
  'rgb',
  'rgba',
  'hsl',
  'hsla',
  'hwb',
  'lab',
  'lch',
  'oklab',
  'oklch',
  'color',
  'color-mix',
  'var',
  'calc',
  'min',
  'max',
  'clamp',
  'linear-gradient',
  'radial-gradient',
  'conic-gradient',
  'repeating-linear-gradient',
  'repeating-radial-gradient',
  'repeating-conic-gradient',
  'minmax',
  'repeat',
  'fit-content',
])

const unsafeValue = /[\\<>{}]|@import|javascript:|vbscript:|data:|behavior|-moz-binding/i
const functionName = /([a-z][\w-]*)\s*\(/gi
const attribute = /([a-z_:][\w:.-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/gi
const fontColor = /^(?:#[0-9a-f]{3,8}|[a-z]{3,20}|(?:rgb|hsl)a?\([\d.,%\s/]+\))$/i
const alignments = new Set(['left', 'center', 'right', 'justify'])
const tableMargins: Record<string, string> = { center: 'margin-left: auto; margin-right: auto', right: 'margin-left: auto' }
const maxSpan = 1000

export const gaugeTags = new Set(['progress', 'meter'])
const gaugeAttributes = new Set(['value', 'max', 'min', 'low', 'high', 'optimum'])
const gaugeNumber = /^-?(?:\d{1,15}(?:\.\d{1,15})?|\.\d{1,15})$/

function safeStyle(style: string): string {
  return style.split(';').flatMap((declaration) => {
    const colon = declaration.indexOf(':')
    const property = declaration.slice(0, colon).trim().toLowerCase()
    const value = declaration.slice(colon + 1).trim()
    const safe = value !== ''
      && properties.has(property)
      && !unsafeValue.test(value)
      && [...value.matchAll(functionName)].every(([, name]) => functions.has(name.toLowerCase()))
      && (property !== 'display' || displays.has(value.toLowerCase()))
    return safe ? [`${property}: ${value}`] : []
  }).join('; ')
}

// 写了 onclick 这类属性时返回 null，整个标签当作普通文字。
export function safeAttributes(tag: string, source: string): Token['attrs'] {
  let style = ''
  let title = ''
  let align = ''
  let color = ''
  const attrs: [string, string][] = []
  for (const [, rawName, ...values] of source.matchAll(attribute)) {
    const name = rawName.toLowerCase()
    const value = values.find(text => text !== undefined)?.trim() ?? ''
    if (name.startsWith('on'))
      return null
    if (gaugeTags.has(tag)) {
      if (gaugeAttributes.has(name) && gaugeNumber.test(value))
        attrs.push([name, value])
    }
    else if (name === 'style') {
      style = safeStyle(value)
    }
    else if (name === 'title' && value.length <= 200) {
      title = value
    }
    else if (name === 'align' && alignments.has(value.toLowerCase())) {
      align = value.toLowerCase()
    }
    else if (name === 'color' && tag === 'font' && fontColor.test(value)) {
      color = value
    }
    else if ((name === 'colspan' || name === 'rowspan') && (tag === 'th' || tag === 'td') && /^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= maxSpan) {
      attrs.push([name, String(Number(value))])
    }
  }
  if (tag === 'center' && !align && !style.includes('text-align'))
    align = 'center'
  const alignment = tag === 'table' ? tableMargins[align] : align && `text-align: ${align}`
  const styles = [color && `color: ${color}`, alignment, style].filter(Boolean).join('; ')
  if (styles)
    attrs.push(['style', styles])
  if (title)
    attrs.push(['title', title])
  return attrs
}

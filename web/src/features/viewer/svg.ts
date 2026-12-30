import type { MarkdownIt, StateBlock, StateInline } from 'markdown-it'

const startsWithSvg = /^<svg(?=[\s/>])/i

// 返回开头的 <svg> 元素的长度，没有写完时返回 -1。
function svgLength(source: string): number {
  let depth = 0
  for (const tag of source.matchAll(/<!--[\s\S]*?(?:-->|$)|<svg(?=[\s/>])[^<>]*>|<\/svg\s*>/gi)) {
    if (tag[0].startsWith('<!'))
      continue
    if (tag[0].startsWith('</'))
      depth--
    else if (!tag[0].endsWith('/>'))
      depth++
    if (depth === 0)
      return tag.index + tag[0].length
  }
  return -1
}

// SVG 只放进 <img>，不内联进页面，这样浏览器不运行里面的脚本，也不加载外面的资源。
// <img> 只认完整的 XML，模型写的 SVG 可能缺命名空间或者引号，所以先按 HTML 解析，再写成 XML。
function toImage(source: string): string | null {
  const { body } = new DOMParser().parseFromString(source, 'text/html')
  const svg = body.firstElementChild
  // 引号没有写完时解析不出 <svg>，里面写了 <br> 这类 HTML 标签时后面的内容会跑到 <svg> 外面。
  if (!svg || body.childNodes.length !== 1)
    return null
  const xml = new XMLSerializer().serializeToString(svg)
  if (new DOMParser().parseFromString(xml, 'image/svg+xml').querySelector('parsererror'))
    return null
  const size = svg.hasAttribute('width') ? '' : ' svg-icon'
  return `<img class="svg${size}" alt="" src="data:image/svg+xml,${encodeURIComponent(xml)}">`
}

function toFigure(source: string): string | null {
  const image = toImage(source)
  return image && `<figure class="svg-figure">${image}</figure>\n`
}

export function drawSvg(code: string): string | null {
  const source = code.replace(/^(?:\s|<\?[^>]*>|<!doctype[^>]*>|<!--[\s\S]*?-->)*/i, '').trimEnd()
  return startsWithSvg.test(source) && svgLength(source) === source.length ? toFigure(source) : null
}

function svgBlock(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4)
    return false
  const start = state.bMarks[startLine] + state.tShift[startLine]
  if (!startsWithSvg.test(state.src.slice(start, state.eMarks[startLine])))
    return false
  const source = state.getLines(startLine, endLine, state.blkIndent, false).trimStart()
  const length = svgLength(source)
  if (length === -1 || !/^[ \t]*(?:\n|$)/.test(source.slice(length)))
    return false
  const figure = toFigure(source.slice(0, length))
  if (!figure)
    return false
  if (silent)
    return true

  state.line = startLine + source.slice(0, length).split('\n').length
  const token = state.push('html_block', '', 0)
  token.map = [startLine, state.line]
  token.content = figure
  return true
}

function svgInline(state: StateInline, silent: boolean): boolean {
  const source = state.src.slice(state.pos, state.posMax)
  const length = startsWithSvg.test(source) ? svgLength(source) : -1
  const image = length === -1 ? null : toImage(source.slice(0, length))
  if (!image)
    return false
  if (!silent)
    state.push('html_inline', '', 0).content = image
  state.pos += length
  return true
}

export function svg(md: MarkdownIt): void {
  md.block.ruler.before('html_block', 'svg_block', svgBlock, { alt: ['paragraph', 'reference', 'blockquote', 'list'] })
  md.inline.ruler.before('html_inline', 'svg_inline', svgInline)
}

import type { MarkdownIt, StateBlock, StateInline } from 'markdown-it'
import { afterCodeSpan } from './cjk-emphasis'

const lineBreak = /^<br\s*\/?>/i
// 只认 zfolio 认的标签，带属性的也不认，否则网页和图片显示的内容不同。
const codeOrTag = /`+|<(\/?)(kbd|sup|sub|mark|del|ins|strong|em|small|abbr|[bisu])\s*>/gi
const summaryLine = /^<summary\s*>(.*)<\/summary\s*>$/i
const detailsOpen = /^<details(?:\s+open(?:="[^"]*")?)?\s*>\s*(<summary\s*>.*<\/summary\s*>)?$/i
const detailsClose = /^<\/details\s*>$/i

interface Pair {
  tag: string
  inner: number
  close: number
  end: number
}

const pairsOf = new WeakMap<StateInline, Map<number, Pair>>()

// 只认成对的标签，否则一个没有写结束标签的 <b> 会让后面的整篇原文都变粗。
// 每段文字只配对一次，否则一长串没有结束的标签会让浏览器卡住。
function tagPairs(state: StateInline): Map<number, Pair> {
  const known = pairsOf.get(state)
  if (known)
    return known
  const pairs = new Map<number, Pair>()
  const opened: Record<string, { start: number, inner: number }[]> = {}
  codeOrTag.lastIndex = 0
  for (let match = codeOrTag.exec(state.src); match; match = codeOrTag.exec(state.src)) {
    const start = match.index
    if (!match[2]) {
      codeOrTag.lastIndex = afterCodeSpan(state.src, start, state.src.length)
      continue
    }
    const tag = match[2].toLowerCase()
    const inner = start + match[0].length
    const open = match[1] ? opened[tag]?.pop() : undefined
    if (open)
      pairs.set(open.start, { tag, inner: open.inner, close: start, end: inner })
    else if (!match[1])
      (opened[tag] ??= []).push({ start, inner })
  }
  pairsOf.set(state, pairs)
  return pairs
}

function safeInline(state: StateInline, silent: boolean): boolean {
  const { pos, posMax } = state
  if (state.src[pos] !== '<')
    return false
  const br = lineBreak.exec(state.src.slice(pos, posMax))
  if (br) {
    if (!silent)
      state.push('hardbreak', 'br', 0)
    state.pos += br[0].length
    return true
  }
  const pair = tagPairs(state).get(pos)
  if (!pair || pair.end > posMax)
    return false

  if (!silent) {
    state.push(`${pair.tag}_open`, pair.tag, 1)
    state.pos = pair.inner
    state.posMax = pair.close
    state.md.inline.tokenize(state)
    state.posMax = posMax
    state.push(`${pair.tag}_close`, pair.tag, -1)
  }
  state.pos = pair.end
  return true
}

function closingDetails(state: StateBlock, line: (n: number) => string, startLine: number, endLine: number): number {
  let depth = 1
  // 紧接在列表后面的 <details> 可以比列表项的缩进少，这时按它自己的缩进算。
  const indent = Math.min(state.blkIndent, state.sCount[startLine])
  for (let n = startLine + 1; n < endLine; n++) {
    // 缩进变少说明所在的列表项已经结束，继续往后找会把列表外面的内容丢掉。
    if (!state.isEmpty(n) && state.sCount[n] < indent)
      return -1
    if (detailsOpen.test(line(n)))
      depth++
    else if (detailsClose.test(line(n)))
      depth--
    if (depth === 0)
      return n
  }
  return -1
}

function details(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4)
    return false
  const line = (n: number) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]).trim()
  const open = detailsOpen.exec(line(startLine))
  const close = open ? closingDetails(state, line, startLine, endLine) : -1
  if (!open || close === -1)
    return false
  if (silent)
    return true

  let bodyLine = startLine + 1
  let summary = summaryLine.exec(open[1] ?? '')
  if (!summary) {
    const next = state.skipEmptyLines(bodyLine)
    summary = next < close ? summaryLine.exec(line(next)) : null
    if (summary)
      bodyLine = next + 1
  }

  const token = state.push('details_open', 'details', 1)
  token.map = [startLine, close + 1]
  // 图片里的折叠块总是展开的，网页上也先展开，这样看到的内容一样多。
  token.attrSet('open', '')
  if (summary) {
    state.push('summary_open', 'summary', 1)
    const inline = state.push('inline', '', 0)
    inline.content = summary[1].trim()
    inline.children = []
    state.push('summary_close', 'summary', -1)
  }
  const { lineMax } = state
  state.lineMax = close
  state.md.block.tokenize(state, bodyLine, close)
  state.lineMax = lineMax
  state.push('details_close', 'details', -1)
  state.line = close + 1
  return true
}

export function safeHtml(md: MarkdownIt): void {
  md.block.ruler.before('html_block', 'details', details, { alt: ['paragraph', 'reference', 'blockquote', 'list'] })
  md.inline.ruler.before('html_inline', 'safe_html', safeInline)
}

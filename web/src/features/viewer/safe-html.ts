import type { MarkdownIt, StateBlock, StateInline, Token } from 'markdown-it'
import { afterCodeSpan } from './cjk-emphasis'
import { blockTags, closingLine, lineStart, lineText, pushInline, tokenizeInside } from './containers'
import { closingTagAtEnd, matchHtmlTag } from './html-tag'
import { gaugeTags, safeAttributes } from './safe-attributes'

type Attributes = NonNullable<Token['attrs']>

// 只认 zfolio 认的标签和属性，否则网页和图片显示的内容不同。
const inlineTags = new Set(['span', 'kbd', 'sup', 'sub', 'mark', 'del', 's', 'u', 'ins', 'b', 'i', 'strong', 'em', 'small', 'abbr', 'code', 'font', 'q', 'cite', 'var', 'samp', 'time', 'ruby', 'rt', 'rp', ...gaugeTags])
const codeOrTag = /`+|<\/?[a-z]/gi
const summaryClose = /<\/summary\s*>/i

interface Pair {
  tag: string
  attrs: Attributes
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
  const { src } = state
  const pairs = new Map<number, Pair>()
  const opened: Record<string, { start: number, inner: number, attrs: Attributes }[]> = {}
  codeOrTag.lastIndex = 0
  for (let match = codeOrTag.exec(src); match; match = codeOrTag.exec(src)) {
    const start = match.index
    if (src[start] === '`') {
      codeOrTag.lastIndex = afterCodeSpan(src, start, src.length)
      continue
    }
    const tag = matchHtmlTag(src, start, src.length)
    if (!tag || !inlineTags.has(tag.name) || tag.selfClosing)
      continue
    codeOrTag.lastIndex = tag.end
    if (tag.closing) {
      const open = tag.attrs ? undefined : opened[tag.name]?.pop()
      if (open)
        pairs.set(open.start, { tag: tag.name, attrs: open.attrs, inner: open.inner, close: start, end: tag.end })
      continue
    }
    const attrs = safeAttributes(tag.name, tag.attrs)
    if (attrs)
      (opened[tag.name] ??= []).push({ start, inner: tag.end, attrs })
  }
  pairsOf.set(state, pairs)
  return pairs
}

function safeInline(state: StateInline, silent: boolean): boolean {
  const { pos, posMax } = state
  if (state.src[pos] !== '<')
    return false
  const tag = matchHtmlTag(state.src, pos, posMax)
  if (tag && (tag.name === 'br' || tag.name === 'wbr') && !tag.closing && !tag.attrs) {
    if (!silent)
      state.push(tag.name === 'br' ? 'hardbreak' : 'wbr', tag.name, 0)
    state.pos = tag.end
    return true
  }
  if (tag?.selfClosing && gaugeTags.has(tag.name)) {
    const attrs = safeAttributes(tag.name, tag.attrs)
    if (attrs && !silent) {
      state.push('html_open', tag.name, 1).attrs = attrs
      state.push('html_close', tag.name, -1)
    }
    state.pos = attrs ? tag.end : pos
    return attrs !== null
  }
  const pair = tagPairs(state).get(pos)
  if (!pair || pair.end > posMax)
    return false

  if (!silent) {
    const name = pair.tag === 'font' ? 'span' : pair.tag
    state.push('html_open', name, 1).attrs = pair.attrs
    state.pos = pair.inner
    state.posMax = pair.close
    state.md.inline.tokenize(state)
    state.posMax = posMax
    state.push('html_close', name, -1)
  }
  state.pos = pair.end
  return true
}

function splitSummary(text: string): { summary: string, rest: string } | null {
  const open = matchHtmlTag(text, 0, text.length)
  if (open?.name !== 'summary' || open.closing || open.selfClosing || open.attrs)
    return null
  const close = summaryClose.exec(text.slice(open.end))
  if (!close)
    return null
  const inner = text.slice(open.end)
  return { summary: inner.slice(0, close.index).trim(), rest: inner.slice(close.index + close[0].length).trim() }
}

export function pushDetails(state: StateBlock, startLine: number, endLine: number, summary: string | undefined, body: () => void): void {
  const token = state.push('details_open', 'details', 1)
  token.map = [startLine, endLine]
  // 图片里的折叠块总是展开的，网页上也先展开，这样看到的内容一样多。
  token.attrSet('open', '')
  if (summary) {
    state.push('summary_open', 'summary', 1)
    pushInline(state, summary)
    state.push('summary_close', 'summary', -1)
  }
  body()
  state.push('details_close', 'details', -1)
  state.line = endLine
}

function details(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4)
    return false
  const text = lineText(state, startLine)
  const tag = matchHtmlTag(text, 0, text.length)
  if (tag?.name !== 'details' || tag.closing || tag.selfClosing)
    return false

  const sameLine = closingTagAtEnd(text, tag.end, text.length, 'details')
  if (sameLine !== -1) {
    if (silent)
      return true
    const content = text.slice(tag.end, sameLine).trim()
    const { summary, rest } = splitSummary(content) ?? { summary: '', rest: content }
    pushDetails(state, startLine, startLine + 1, summary, () => {
      if (!rest)
        return
      state.push('paragraph_open', 'p', 1)
      pushInline(state, rest)
      state.push('paragraph_close', 'p', -1)
    })
    return true
  }

  const after = text.slice(tag.end).trim()
  let split = splitSummary(after)
  if (after && (!split || split.rest))
    return false
  const close = closingLine(state, startLine, endLine)
  if (close === -1)
    return false
  if (silent)
    return true

  let bodyLine = startLine + 1
  if (!split) {
    const next = state.skipEmptyLines(bodyLine)
    split = next < close ? splitSummary(lineText(state, next)) : null
    if (split?.rest)
      split = null
    if (split)
      bodyLine = next + 1
  }
  pushDetails(state, startLine, close + 1, split?.summary, () => tokenizeInside(state, bodyLine, close))
  return true
}

interface Block {
  tag: string
  attrs: Attributes
  hasBlocks: boolean
}

type Piece = { open: Block } | { close: Block } | { text: string }

function sameLinePieces(line: string): Piece[] | null {
  const pieces: Piece[] = []
  const opened: Block[] = []
  let textStart = 0
  for (let start = line.indexOf('<'); start !== -1; start = line.indexOf('<', start + 1)) {
    const tag = matchHtmlTag(line, start, line.length)
    if (!tag || !blockTags.has(tag.name))
      continue
    const parent = opened.at(-1)
    const text = line.slice(textStart, start).trim()
    if (text) {
      if (!parent)
        return null
      pieces.push({ text })
    }
    textStart = tag.end
    if (tag.closing) {
      if (parent?.tag !== tag.name)
        return null
      pieces.push({ close: opened.pop()! })
      continue
    }
    const attrs = safeAttributes(tag.name, tag.attrs)
    if (!attrs || tag.selfClosing || opened.length >= 32)
      return null
    if (parent)
      parent.hasBlocks = true
    const open = { tag: tag.name, attrs, hasBlocks: false }
    opened.push(open)
    pieces.push({ open })
  }
  return opened.length > 0 || line.slice(textStart).trim() ? null : pieces
}

// <p> 里不能放块级元素，浏览器会提前结束它，样式就丢了。
function tagOf({ tag, hasBlocks }: Block): string {
  return tag === 'center' || (tag === 'p' && hasBlocks) ? 'div' : tag
}

function pushOpen(state: StateBlock, block: Block): void {
  state.push('html_open', tagOf(block), 1).attrs = block.attrs
}

function pushClose(state: StateBlock, block: Block): void {
  state.push('html_close', tagOf(block), -1)
}

function safeBlock(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4 || state.src[lineStart(state, startLine)] !== '<')
    return false
  const text = lineText(state, startLine)
  const tag = matchHtmlTag(text, 0, text.length)
  if (!tag || tag.closing || (tag.name !== 'hr' && (!blockTags.has(tag.name) || tag.selfClosing)))
    return false
  const attrs = safeAttributes(tag.name, tag.attrs)
  if (!attrs)
    return false
  if (tag.name === 'hr') {
    if (tag.end !== text.length)
      return false
    if (!silent) {
      state.push('hr', 'hr', 0).attrs = attrs
      state.line = startLine + 1
    }
    return true
  }

  if (tag.end < text.length) {
    let pieces = text.includes('`') ? null : sameLinePieces(text)
    const close = closingTagAtEnd(text, tag.end, text.length, tag.name)
    if (!pieces && close !== -1) {
      const block = { tag: tag.name, attrs, hasBlocks: false }
      pieces = [{ open: block }, { text: text.slice(tag.end, close).trim() }, { close: block }]
    }
    if (!pieces)
      return false
    if (silent)
      return true
    for (const piece of pieces) {
      if ('open' in piece)
        pushOpen(state, piece.open)
      else if ('close' in piece)
        pushClose(state, piece.close)
      else
        pushInline(state, piece.text)
    }
    state.line = startLine + 1
    return true
  }

  const close = closingLine(state, startLine, endLine)
  if (close === -1)
    return false
  if (silent)
    return true
  const block = { tag: tag.name, attrs, hasBlocks: true }
  pushOpen(state, block)
  tokenizeInside(state, startLine + 1, close)
  pushClose(state, block)
  state.line = close + 1
  return true
}

export function safeHtml(md: MarkdownIt): void {
  const alt = ['paragraph', 'reference', 'blockquote', 'list']
  md.block.ruler.before('html_block', 'details', details, { alt })
  md.block.ruler.before('html_block', 'safe_block', safeBlock, { alt })
  md.inline.ruler.before('html_inline', 'safe_html', safeInline)
}

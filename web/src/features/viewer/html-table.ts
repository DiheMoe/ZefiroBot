import type { MarkdownIt, StateBlock, Token } from 'markdown-it'
import { afterCodeSpan } from './cjk-emphasis'
import { lineStart, lineText, pushInline, scopeIndent } from './containers'
import { closingTagAtEnd, matchHtmlTag } from './html-tag'
import { safeAttributes } from './safe-attributes'

interface Part {
  tag: string
  nesting: 1 | -1
  attrs: Token['attrs']
  text: string
}

const parentsOf = new Map([
  ['table', []],
  ['caption', ['table']],
  ['thead', ['table']],
  ['tbody', ['table']],
  ['tfoot', ['table']],
  ['tr', ['table', 'thead', 'tbody', 'tfoot']],
  ['th', ['tr']],
  ['td', ['tr']],
])
const textTags = new Set(['caption', 'th', 'td'])
const sectionTags = new Set(['thead', 'tbody', 'tfoot'])
const tableOpen = /^<table[\s>]/i
const tagOrLiteral = /`+|\\[\s\S]|<\/?[a-z]/gi

const maxColumns = 1000
const maxSlots = 100_000

function tableSource(state: StateBlock, startLine: number, endLine: number): { source: string, close: number } | null {
  const indent = scopeIndent(state, startLine)
  const lines: string[] = []
  for (let line = startLine; line < endLine; line++) {
    const text = lineText(state, line)
    if ((!state.isEmpty(line) && state.sCount[line] < indent) || (line > startLine && tableOpen.test(text)))
      return null
    lines.push(text)
    const start = lineStart(state, line)
    if (closingTagAtEnd(state.src, start, start + text.length, 'table') !== -1)
      return { source: lines.join('\n'), close: line }
  }
  return null
}

// 标签不成对、放错位置或者单元格外面有字时返回 null，整个表格当作普通文字。
function parseTable(source: string): Part[] | null {
  const parts: Part[] = []
  const opened: Part[] = []
  let textStart = 0
  tagOrLiteral.lastIndex = 0
  for (let match = tagOrLiteral.exec(source); match; match = tagOrLiteral.exec(source)) {
    const start = match.index
    if (source[start] === '`') {
      const lineEnd = source.indexOf('\n', start)
      tagOrLiteral.lastIndex = afterCodeSpan(source, start, lineEnd === -1 ? source.length : lineEnd)
      continue
    }
    const tag = matchHtmlTag(source, start, source.length)
    const parents = tag && parentsOf.get(tag.name)
    if (!tag || !parents)
      continue
    const parent = opened.at(-1)
    const text = source.slice(textStart, start).trim()
    textStart = tagOrLiteral.lastIndex = tag.end
    if (tag.selfClosing || (text && !(parent && textTags.has(parent.tag))))
      return null

    if (tag.closing) {
      if (tag.attrs || parent?.tag !== tag.name)
        return null
      parent.text = text
      opened.pop()
      parts.push({ tag: tag.name, nesting: -1, attrs: null, text: '' })
      if (opened.length === 0)
        return tag.end === source.length ? parts : null
      continue
    }
    const attrs = safeAttributes(tag.name, tag.attrs)
    if (!attrs || (parent ? !parents.includes(parent.tag) : tag.name !== 'table'))
      return null
    const part: Part = { tag: tag.name, nesting: 1, attrs, text: '' }
    opened.push(part)
    parts.push(part)
  }
  return null
}

function spanOf(part: Part, name: string): number {
  return Number(part.attrs?.find(([key]) => key === name)?.[1] ?? 1)
}

// 几百个字的 colspan 就能让浏览器分配上亿个格子，所以要限制整张表的大小。
function fitsBrowser(parts: Part[]): boolean {
  let slots = 0
  let column = 0
  // 每一列还要被上面的合并单元格占用几行。
  let occupied: number[] = []
  for (const part of parts) {
    if (sectionTags.has(part.tag)) {
      occupied = []
    }
    else if (part.tag === 'tr' && part.nesting === 1) {
      column = 0
    }
    else if (part.tag === 'tr') {
      slots += occupied.length
      if (slots > maxSlots)
        return false
      occupied = occupied.map(rows => Math.max(rows - 1, 0))
    }
    else if (part.nesting === 1 && (part.tag === 'th' || part.tag === 'td')) {
      while (occupied[column])
        column++
      const end = column + spanOf(part, 'colspan')
      if (end > maxColumns)
        return false
      for (; column < end; column++)
        occupied[column] = Math.max(occupied[column] ?? 0, spanOf(part, 'rowspan'))
    }
  }
  return slots > 0
}

function table(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4 || !tableOpen.test(`${lineText(state, startLine)}\n`))
    return false
  const found = tableSource(state, startLine, endLine)
  const parts = found && parseTable(found.source)
  if (!parts || !fitsBrowser(parts))
    return false
  if (silent)
    return true

  for (const part of parts) {
    state.push(`${part.tag}_${part.nesting === 1 ? 'open' : 'close'}`, part.tag, part.nesting).attrs = part.attrs
    if (part.text)
      pushInline(state, part.text)
  }
  state.line = found.close + 1
  return true
}

export function htmlTable(md: MarkdownIt): void {
  md.block.ruler.before('html_block', 'safe_table', table, { alt: ['paragraph', 'reference', 'blockquote', 'list'] })
}

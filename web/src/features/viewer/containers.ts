import type { StateBlock } from 'markdown-it'
import { closingTagAtEnd, matchHtmlTag } from './html-tag'

export const blockTags = new Set(['div', 'p', 'center', 'section', 'article', 'aside', 'header', 'footer', 'figure', 'figcaption'])

export const colonOpen = /^(:{3,})[ \t]*(note|info|abstract|summary|tip|success|important|warning|caution|danger|error|details)(?:[ \t]+(\S.*))?$/i
const colonClose = /^:{3,}$/
const fenceLine = /^(?:(`{3,})[^`]*|(~{3,})(?:[^~].*)?)$/

// 同一段原文最多扫这么多遍，否则一长串没有结束的标记会让浏览器卡住。
const maxPasses = 64

interface Opener {
  start: number
  close: number
  colons: number
}

interface Scans {
  byScope: Map<string, Map<number, Opener>>
  linesLeft: number
}

const scansOf = new WeakMap<StateBlock, Scans>()

export function lineStart(state: StateBlock, line: number): number {
  return state.bMarks[line] + state.tShift[line]
}

export function lineText(state: StateBlock, line: number): string {
  return state.src.slice(lineStart(state, line), state.eMarks[line]).trimEnd()
}

// 紧接在列表后面的容器可以比列表项的缩进少，这时按它自己的缩进算。
export function scopeIndent(state: StateBlock, line: number): number {
  return Math.min(state.blkIndent, state.sCount[line])
}

function closeColons(opened: Opener[], colons: number, line: number): void {
  // 先找冒号个数一样的，没有时更长的一行也能结束最里面的容器。
  const same = opened.map(opener => opener.colons).lastIndexOf(colons)
  const index = same === -1 && opened.length > 0 && opened.at(-1)!.colons < colons ? opened.length - 1 : same
  if (index === -1)
    return
  opened[index].close = line
  opened.length = index
}

function scan(state: StateBlock, startLine: number, endLine: number, indent: number, scans: Scans): Map<number, Opener> {
  const found = new Map<number, Opener>()
  const colons: Opener[] = []
  const tags = new Map<string, Opener[]>()
  let fence: { mark: string, line: number, indent: number } | null = null
  let fences = true

  for (let line = startLine; ; line++) {
    // 缩进变少说明所在的列表项已经结束。
    if (line >= endLine || (!state.isEmpty(line) && state.sCount[line] < indent)) {
      if (!fence)
        return found
      // 代码块没有结束时，它后面的标记仍然有效。
      line = fence.line
      fence = null
      fences = false
      continue
    }
    scans.linesLeft--
    const text = lineText(state, line)

    const mark: RegExpExecArray | null = fences || fence ? fenceLine.exec(text) : null
    if (fence) {
      const run = mark?.[1] ?? mark?.[2]
      if (run === text && run.startsWith(fence.mark) && state.sCount[line] < fence.indent + 4)
        fence = null
      continue
    }
    if (mark) {
      fence = { mark: mark[1] ?? mark[2], line, indent: state.sCount[line] }
      continue
    }

    const start = lineStart(state, line)
    if (text.startsWith(':::')) {
      if (state.sCount[line] - indent >= 4)
        continue
      const open = colonOpen.exec(text)
      if (open) {
        const opener = { start, close: -1, colons: open[1].length }
        found.set(line, opener)
        colons.push(opener)
      }
      else if (colonClose.test(text)) {
        closeColons(colons, text.length, line)
      }
      continue
    }

    const end = start + text.length
    const tag = matchHtmlTag(state.src, start, end)
    if (!tag || tag.selfClosing || (tag.name !== 'details' && !blockTags.has(tag.name)))
      continue
    const opened = tags.get(tag.name) ?? []
    tags.set(tag.name, opened)
    if (tag.closing) {
      const opener = tag.end === end ? opened.pop() : undefined
      if (opener)
        opener.close = line
    }
    else if (closingTagAtEnd(state.src, tag.end, end, tag.name) === -1) {
      const opener = { start, close: -1, colons: 0 }
      found.set(line, opener)
      opened.push(opener)
    }
  }
}

export function closingLine(state: StateBlock, startLine: number, endLine: number): number {
  const scans = scansOf.get(state) ?? { byScope: new Map(), linesLeft: state.bMarks.length * maxPasses }
  scansOf.set(state, scans)
  const indent = scopeIndent(state, startLine)
  const scope = `${endLine}:${indent}`
  let found = scans.byScope.get(scope)
  // 引用块会临时改写每行的开头，对不上说明是在另一层里找到的。
  if (found?.get(startLine)?.start !== lineStart(state, startLine)) {
    if (scans.linesLeft <= 0)
      return -1
    found = scan(state, startLine, endLine, indent, scans)
    scans.byScope.set(scope, found)
  }
  const close = found!.get(startLine)?.close ?? -1
  // 结束的那一行在外层容器之外时不算。
  if (close === -1 || close >= endLine)
    return -1
  scans.byScope.set(`${close}:${indent}`, found!)
  return close
}

export function tokenizeInside(state: StateBlock, from: number, close: number): void {
  const { lineMax, parentType } = state
  state.parentType = 'blockquote'
  state.lineMax = close
  state.md.block.tokenize(state, from, close)
  state.parentType = parentType
  state.lineMax = lineMax
}

export function pushInline(state: StateBlock, content: string): void {
  const token = state.push('inline', '', 0)
  token.content = content
  token.children = []
}

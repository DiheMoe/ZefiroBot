import type { MarkdownIt, StateBlock } from 'markdown-it'
import { lineText, pushInline, scopeIndent } from './containers'

const marker = /^:[ \t]+/

function inside(state: StateBlock, line: number, indent: number): boolean {
  const extra = state.sCount[line] - indent
  return extra >= 0 && extra < 4
}

function isDefinition(state: StateBlock, line: number, endLine: number, indent: number): boolean {
  return line < endLine && !state.isEmpty(line) && inside(state, line, indent) && marker.test(state.src.slice(state.bMarks[line] + state.tShift[line], state.eMarks[line]))
}

function firstDefinition(state: StateBlock, line: number, endLine: number, indent: number): number {
  if (line >= endLine || state.isEmpty(line) || !inside(state, line, indent) || lineText(state, line).startsWith(':'))
    return -1
  const next = line + 1 < endLine && state.isEmpty(line + 1) ? line + 2 : line + 1
  return isDefinition(state, next, endLine, indent) ? next : -1
}

function pushText(state: StateBlock, tag: 'dt' | 'dd', content: string): void {
  state.push(`${tag}_open`, tag, 1)
  pushInline(state, content)
  state.push(`${tag}_close`, tag, -1)
}

function definitions(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  if (state.sCount[startLine] - state.blkIndent >= 4)
    return false
  const indent = scopeIndent(state, startLine)
  let next = firstDefinition(state, startLine, endLine, indent)
  if (next === -1)
    return false
  if (silent)
    return true

  const list = state.push('dl_open', 'dl', 1)
  let term = startLine
  let line = startLine
  while (next !== -1) {
    pushText(state, 'dt', lineText(state, term))
    line = next
    while (isDefinition(state, line, endLine, indent)) {
      const lines = [lineText(state, line).replace(marker, '')]
      line++
      while (line < endLine && !isDefinition(state, line, endLine, indent)) {
        const text = state.isEmpty(line) ? line + 1 : line
        if (text >= endLine || state.isEmpty(text) || state.sCount[text] - indent < 2 || isDefinition(state, text, endLine, indent))
          break
        lines.push(state.getLines(line, text + 1, indent + 2, false))
        line = text + 1
      }
      pushText(state, 'dd', lines.join('\n').trim())
      if (line < endLine && state.isEmpty(line) && isDefinition(state, line + 1, endLine, indent))
        line++
    }
    term = state.skipEmptyLines(line)
    next = firstDefinition(state, term, endLine, indent)
  }
  list.map = [startLine, line]
  state.push('dl_close', 'dl', -1)
  state.line = line
  return true
}

export function definitionList(md: MarkdownIt): void {
  md.block.ruler.before('paragraph', 'definition_list', definitions, { alt: ['paragraph', 'reference'] })
}

import type { MarkdownIt, StateBlock, StateInline } from 'markdown-it'

// \\ 是公式里的换行，后面紧跟的括号不是结尾，所以遇到反斜杠时一次跳过两个字符。
function findClosing(src: string, from: number, max: number, bracket: string): number {
  for (let i = from; i < max - 1; i++) {
    if (src[i] !== '\\')
      continue
    if (src[i + 1] === bracket)
      return i
    i++
  }
  return -1
}

function mathBlock(state: StateBlock, startLine: number, endLine: number, silent: boolean): boolean {
  const { src, blkIndent } = state
  const start = state.bMarks[startLine] + state.tShift[startLine]
  if (state.sCount[startLine] - blkIndent >= 4 || !src.startsWith('\\[', start))
    return false
  for (let line = startLine; line < endLine; line++) {
    if (line > startLine && !state.isEmpty(line) && state.sCount[line] < blkIndent)
      return false
    const end = state.eMarks[line]
    const close = findClosing(src, line === startLine ? start + 2 : state.bMarks[line] + state.tShift[line], end, ']')
    if (close === -1)
      continue
    // 结尾后面还有字时交给 mathInline，否则这些字会丢掉。
    if (src.slice(close + 2, end).trim())
      return false
    const content = state.getLines(startLine, line + 1, blkIndent, false).trim().slice(2, -2).trim()
    if (!content)
      return false
    if (silent)
      return true
    const token = state.push('math_block', 'math', 0)
    token.content = content
    token.map = [startLine, line + 1]
    state.line = line + 1
    return true
  }
  return false
}

function mathInline(state: StateInline, silent: boolean): boolean {
  const { src, pos } = state
  const open = src[pos + 1]
  if (src[pos] !== '\\' || (open !== '(' && open !== '['))
    return false
  const close = findClosing(src, pos + 2, state.posMax, open === '(' ? ')' : ']')
  const content = src.slice(pos + 2, close).trim()
  if (close === -1 || !content)
    return false
  if (!silent)
    state.push(open === '(' ? 'math_inline' : 'math_block', 'math', 0).content = content
  state.pos = close + 2
  return true
}

// @mdit/plugin-katex 也能认这两种括号，但是 \[ 的结尾后面有字时，它会把后面的几段正文都当成公式。
export function latexMath(md: MarkdownIt): void {
  md.block.ruler.before('fence', 'latex_math_block', mathBlock, { alt: ['paragraph', 'reference', 'blockquote', 'list'] })
  md.inline.ruler.before('escape', 'latex_math_inline', mathInline)
}

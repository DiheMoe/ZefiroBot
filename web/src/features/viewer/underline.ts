import type { MarkdownIt, StateInline } from 'markdown-it'
import { afterCodeSpan, runEnd } from './cjk-emphasis'

const pairsOf = new WeakMap<StateInline, Map<number, number>>()

// 每段文字只找一次，否则一长串没有结束的 ++ 会让浏览器卡住。
function plusPairs(state: StateInline): Map<number, number> {
  const known = pairsOf.get(state)
  if (known)
    return known
  const { src } = state
  const pairs = new Map<number, number>()
  let open = -1
  for (let i = 0; i < src.length;) {
    if (src[i] === '\\') {
      i += 2
      continue
    }
    if (src[i] === '`') {
      i = afterCodeSpan(src, i, src.length)
      continue
    }
    if (src[i] !== '+') {
      i++
      continue
    }
    const end = runEnd(src, i, src.length)
    if (end - i === 2) {
      if (open !== -1 && !/\s/.test(src[i - 1]))
        pairs.set(open, i)
      open = i
    }
    i = end
  }
  pairsOf.set(state, pairs)
  return pairs
}

// 比如“++i 和 i++”、“++i; j++”。
function isIncrement(content: string): boolean {
  const first = /^[a-z_$][\w$]*/i.exec(content)?.[0]
  if (!first || first.length === content.length)
    return false
  let start = content.length
  while (start > 0 && /[\w$]/.test(content[start - 1]))
    start--
  const last = content.slice(start)
  if (!/^[a-z_$]/i.test(last))
    return false
  return first === last || (first.length === 1 && last.length === 1) || /[;{}=<>[\]]/.test(content)
}

function underlineMark(state: StateInline, silent: boolean): boolean {
  const { src, pos, posMax } = state
  if (!src.startsWith('++', pos) || /[a-z0-9+]/i.test(src[pos - 1] ?? '') || /[\s+]/.test(src[pos + 2] ?? ' '))
    return false
  const close = plusPairs(state).get(pos)
  if (close === undefined || close + 2 > posMax || isIncrement(src.slice(pos + 2, close)))
    return false
  if (!silent) {
    state.push('ins_open', 'ins', 1).markup = '++'
    state.pos = pos + 2
    state.posMax = close
    state.md.inline.tokenize(state)
    state.posMax = posMax
    state.push('ins_close', 'ins', -1).markup = '++'
  }
  state.pos = close + 2
  return true
}

export function underline(md: MarkdownIt): void {
  md.inline.ruler.before('emphasis', 'underline', underlineMark)
}

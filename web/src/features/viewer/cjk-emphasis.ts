import type { MarkdownIt, StateInline } from 'markdown-it'

const cjkPunctuation = /[「」『』（）【】《》“”‘’〈〉〔〕、，。！？：；]/

function isWordChar(ch: string | undefined): boolean {
  return ch !== undefined && /\w/.test(ch)
}

function isSpace(ch: string | undefined): boolean {
  return ch === ' ' || ch === '\t'
}

// 按 @mdit/plugin-tex 认行内公式的规则找 open 处的 $ 配对的 $，open 处不是公式的开头时返回 -1。
// 其他的 $ 是普通的字，否则“$5”这样的价格会让后面的 ** 找不到。
function closingDollar(src: string, open: number, max: number): number {
  if (src[open - 1] === '$' || isWordChar(src[open - 1]) || isSpace(src[open + 1]))
    return -1
  for (let close = src.indexOf('$', open + 1); close !== -1 && close < max; close = src.indexOf('$', close + 1)) {
    let backslashes = 0
    while (src[close - 1 - backslashes] === '\\')
      backslashes++
    if (backslashes % 2 === 1)
      continue
    const before = src[close - 1]
    const after = src[close + 1]
    if (after !== '$' && !isWordChar(after) && !isSpace(before))
      return close === open + 1 ? -1 : close
    if (!isSpace(before) || !(close + 1 >= max || isSpace(after)))
      return -1
  }
  return -1
}

export function runEnd(src: string, start: number, max: number): number {
  let end = start
  while (end < max && src[end] === src[start])
    end++
  return end
}

function findClosing(src: string, from: number, max: number, mark: string): number {
  let i = from
  while (i < max) {
    const ch = src[i]
    if (ch === '\\') {
      i += 2
      continue
    }
    if (ch === '`') {
      i = afterCodeSpan(src, i, max)
      continue
    }
    if (ch === '$') {
      const close = closingDollar(src, i, max)
      i = close === -1 ? i + 1 : close + 1
      continue
    }
    if (ch === mark[0]) {
      const end = runEnd(src, i, max)
      if (end - i === mark.length)
        return i
      i = end
      continue
    }
    i++
  }
  return -1
}

// 行内代码只在遇到个数相同的一串反引号时结束，找不到时这串反引号只是普通字符。
export function afterCodeSpan(src: string, start: number, max: number): number {
  const open = runEnd(src, start, max)
  const length = open - start
  for (let i = open; i < max;) {
    if (src[i] !== '`') {
      i++
      continue
    }
    const end = runEnd(src, i, max)
    if (end - i === length)
      return end
    i = end
  }
  return open
}

const marksOf = new WeakMap<StateInline, Map<string, number[]>>()

// 每段文字里的每种标记只找一次，否则标记很多的一段会让浏览器卡住。
function marksIn(state: StateInline, mark: string): number[] {
  const found = marksOf.get(state) ?? new Map<string, number[]>()
  marksOf.set(state, found)
  const key = `${mark}${state.posMax}`
  let marks = found.get(key)
  if (!marks) {
    marks = []
    for (let i = findClosing(state.src, 0, state.posMax, mark); i !== -1; i = findClosing(state.src, i + mark.length, state.posMax, mark))
      marks.push(i)
    found.set(key, marks)
  }
  return marks
}

const tags: Record<string, string> = { '*': 'em', '**': 'strong', '~~': 's', '==': 'mark' }

// **甲**，乙**丙** 里的第二个 ** 是前一个的结尾，后面虽然紧跟中文标点，也不能当作新的开头。
// 后面紧跟的是逗号、右引号这类符号时一定是结尾，因为强调的内容不会以它们开头。
// 后面紧跟的是左引号这类符号，而且剩下的同种标记是奇数个时不算结尾，因为前一个多半是落单的，比如 2**10，注意**“幂运算”**的写法。
function closesEarlier(state: StateInline, mark: string): boolean {
  // markdown-it 给每个星号各记一条，length 是这一串星号的个数，~~ 和 == 每处只记一条，length 是 0。
  const runs = state.delimiters
    .filter(({ marker, length }) => marker === mark.charCodeAt(0) && (length || mark.length) === mark.length)
    .filter(({ length }, i) => i % (length || 1) === 0)
  let open = 0
  for (const run of runs) {
    if (run.close && open > 0)
      open--
    else if (run.open)
      open++
  }
  if (open === 0 || !state.scanDelims(state.pos, true).can_close)
    return false
  if (/[，。、：；！？”’）》】」』〉〕]/.test(state.src[state.pos + mark.length]))
    return true
  return marksIn(state, mark).filter(i => i > state.pos).length % 2 === 0
}

function cjkMark(state: StateInline, silent: boolean): boolean {
  // markdown-it 找链接文字的结尾时用 silent，这时跳过整段强调会越过 ]，链接就失效了。
  if (silent)
    return false
  const start = state.pos
  const max = state.posMax
  const src = state.src
  if (!'*~='.includes(src[start]) || src[start - 1] === src[start])
    return false
  const open = runEnd(src, start, max)
  const mark = src.slice(start, open)
  const tag = tags[mark]
  if (!tag || isSpace(src[open]))
    return false

  const close = findClosing(src, open, max, mark)
  if (close === -1)
    return false
  const lastInner = src[close - 1]
  if (isSpace(lastInner))
    return false
  if (!cjkPunctuation.test(src[open]) && !cjkPunctuation.test(lastInner))
    return false
  // 紧挨着英文、数字、下划线、点和括号的 *、~~、== 多半是算式、通配符或者 Base64，不是标记。
  if (mark !== '**' && /[\w.()]/.test(`${src[start - 1] ?? ''}${src[close + mark.length] ?? ''}`))
    return false
  if (closesEarlier(state, mark))
    return false

  state.push(`${tag}_open`, tag, 1).markup = mark
  state.pos = open
  state.posMax = close
  state.md.inline.tokenize(state)
  state.posMax = max
  state.push(`${tag}_close`, tag, -1).markup = mark
  state.pos = close + mark.length
  return true
}

// CommonMark 不把紧贴中文标点、外侧又连着汉字的 ** 当作加粗的边界，比如 一段**“引号”**后面。
// 斜体、删除线和高亮也一样。
// 这种写法在中文里很常见，所以单独补上。
export function cjkEmphasis(md: MarkdownIt): void {
  md.inline.ruler.before('strikethrough', 'cjk_mark', cjkMark)
}

import type { ShikiTransformer } from 'shiki/core'
import { highlight } from './highlighter'

interface Fence {
  language: string
  title: string
  highlighted: Set<number>
  firstNumber: number | null
}

const maxLine = 10_000
const maxRanges = 200
const titlePattern = /title=(?:"([^"]+)"|'([^']+)'|(\S+))/
const rangePattern = /\{([\d\s,-]+)\}(:?)/g
const numbersPattern = /(?:^|\s)(?:showLineNumbers|lineNumbers|linenos)(?:=(\d+))?(?=\s|$)/i
const colonNumbers = /^([^:]*):(?:line-numbers(?:=(\d+))?$)?/
const annotation = /(?:(?:\/\/|#|;|--)\s*\[!code\s+(\+\+|--|highlight|hl)\]|\/\*\s*\[!code\s+(\+\+|--|highlight|hl)\]\s*\*\/)$/

function linesIn(ranges: string[]): Set<number> {
  const lines = new Set<number>()
  for (const range of ranges.join(',').split(',', maxRanges)) {
    const match = /^(\d{1,5})(?:\s*-\s*(\d{1,5}))?$/.exec(range.trim())
    if (!match)
      continue
    const first = Number(match[1])
    const last = Math.min(Number(match[2] ?? first), first + 500, maxLine)
    for (let line = Math.max(first, 1); line <= last; line++)
      lines.add(line)
  }
  return lines
}

// 比如 ts {1,3-5} title="a.ts" showLineNumbers=10 和 ts:line-numbers。
export function parseFence(source: string): Fence {
  const titled = titlePattern.exec(source)
  const ranges: string[] = []
  let info = source
    .replace(titlePattern, ' ')
    .replace(rangePattern, (_, range: string, colon: string) => {
      ranges.push(range)
      return colon || ' '
    })
    .trim()

  let firstNumber: number | null = null
  const numbers = numbersPattern.exec(info)
  if (numbers) {
    firstNumber = Math.max(1, Number(numbers[1] ?? 1))
    if (numbers.index === 0)
      info = ''
  }
  let language = info.split(/\s/, 1)[0].toLowerCase()
  const colon = colonNumbers.exec(language)
  if (colon) {
    language = colon[1]
    if (colon[0].length > language.length + 1)
      firstNumber = Math.max(1, Number(colon[2] ?? 1))
  }
  return { language, title: (titled?.[1] ?? titled?.[2] ?? titled?.[3] ?? '').trim(), highlighted: linesIn(ranges), firstNumber }
}

function markLines(source: string, fence: Fence): { code: string, classes: string[] } {
  const lines = source.replace(/\n$/, '').split('\n')
  const classes: string[] = lines.map((_, i) => fence.highlighted.has(i + 1) ? 'line-highlight' : '')
  const code = lines.map((line, i) => {
    const text = line.trimEnd()
    const match = text.endsWith(']') || text.endsWith('*/') ? annotation.exec(text) : null
    if (match) {
      classes[i] = { '++': 'line-add', '--': 'line-del' }[match[1] ?? match[2]] ?? 'line-highlight'
      return line.slice(0, match.index).trimEnd()
    }
    if (fence.language !== 'diff')
      return line
    // --- 和 +++ 挨在一起时才是文件头。
    const header = (line.startsWith('---') && lines[i + 1]?.startsWith('+++')) || (line.startsWith('+++') && lines[i - 1]?.startsWith('---'))
    if (!header && /^[+-]/.test(line))
      classes[i] = line.startsWith('+') ? 'line-add' : 'line-del'
    return line
  }).join('\n')
  return { code, classes }
}

export function codeBlock(source: string, fence: Fence, escapeHtml: (text: string) => string): string {
  const { language, title, firstNumber } = fence
  const { code, classes } = markLines(source, fence)
  const transformer: ShikiTransformer = {
    line(node, line) {
      if (firstNumber !== null)
        node.properties['data-line'] = String(firstNumber + line - 1)
      if (classes[line - 1])
        this.addClassToHast(node, classes[line - 1])
    },
  }
  const label = language && language !== 'text' && language !== 'plaintext' ? `<span>${escapeHtml(language)}</span>` : ''
  const heading = title ? `<span class="code-title">${escapeHtml(title)}</span>` : ''
  return `<div class="code-block${firstNumber === null ? '' : ' numbered'}"><div class="code-bar">${heading}${label}<button type="button" class="code-copy">复制</button></div>${highlight(code, language, transformer)}</div>\n`
}

import type { MouseEvent } from 'react'
import { useEffect, useRef } from 'react'
import { useDarkTheme } from '@/shared/color-scheme'
import { drawDiagrams } from './diagrams'
import 'katex/dist/katex.min.css'
import './markdown.css'

const resetTimers = new WeakMap<HTMLButtonElement, number>()

async function copyCode(button: HTMLButtonElement): Promise<void> {
  const code = button.closest('.code-block')!.querySelector('code')!.textContent
  let copied = true
  try {
    await navigator.clipboard.writeText(code)
  }
  catch {
    copied = false
  }
  button.textContent = copied ? '已复制' : '复制失败'
  window.clearTimeout(resetTimers.get(button))
  resetTimers.set(button, window.setTimeout(() => {
    button.textContent = '复制'
  }, 2000))
}

function onClick(event: MouseEvent<HTMLElement>): void {
  if (!(event.target instanceof Element))
    return
  const button = event.target.closest<HTMLButtonElement>('button.code-copy')
  if (button)
    void copyCode(button)
}

export function MarkdownBody({ html }: { html: string }) {
  const articleRef = useRef<HTMLElement>(null)
  const dark = useDarkTheme()

  // Mermaid 和 ECharts 的颜色是画的时候定的，所以切换深浅色时要重画。
  useEffect(() => drawDiagrams(articleRef.current!, dark), [html, dark])

  // eslint-disable-next-line react/dom-no-dangerously-set-innerhtml -- 原文里的 HTML 只认 safe-html.ts 列出的标签且不透传原文里的属性，SVG 只放进 <img>，其余的标签全是 markdown-it、Shiki 和 KaTeX 生成的
  return <article ref={articleRef} className="markdown" onClick={onClick} dangerouslySetInnerHTML={{ __html: html }} />
}

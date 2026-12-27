import { katex } from '@mdit/plugin-katex'
import MarkdownIt from 'markdown-it'
import footnote from 'markdown-it-footnote'
import mark from 'markdown-it-mark'
import sub from 'markdown-it-sub'
import sup from 'markdown-it-sup'
import taskLists from 'markdown-it-task-lists'
import { callout } from './callout'
import { cjkEmphasis } from './cjk-emphasis'
import { highlight, loadLanguages } from './highlighter'
import { latexMath } from './latex-math'
import { safeHtml } from './safe-html'
import { drawSvg, svg } from './svg'
import '@mdit/plugin-katex/mhchem'

const diagrams = new Map([
  ['mermaid', 'mermaid'],
  ['echarts', 'echarts'],
  ['chart', 'echarts'],
])

const svgLanguages = new Set(['svg', 'xml', 'html'])

function fenceLanguage(info: string): string {
  return info.trim().split(/\s+/)[0].toLowerCase()
}

function createMarkdown() {
  const md = new MarkdownIt({ html: false, linkify: true })
  const { escapeHtml } = md.utils

  // markdown-it 默认不放行 SVG 的 data: 地址。
  // 这里可以放行，因为 SVG 只会出现在 <img> 和链接里，不会内联进页面，其中的脚本碰不到这个页面。
  const allowLink = md.validateLink.bind(md)
  md.validateLink = url => /^data:image\/svg\+xml[;,]/i.test(url.trim()) || allowLink(url)

  md.renderer.rules.fence = (tokens, idx) => {
    const { info, content } = tokens[idx]
    const language = fenceLanguage(info)
    const diagram = diagrams.get(language)
    if (diagram)
      return `<figure class="diagram" data-diagram="${diagram}"><pre class="diagram-source">${escapeHtml(content)}</pre></figure>\n`
    const drawing = svgLanguages.has(language) ? drawSvg(content) : null
    if (drawing)
      return drawing
    const label = language && language !== 'text' && language !== 'plaintext' ? `<span>${escapeHtml(language)}</span>` : ''
    const code = highlight(content.replace(/\n$/, ''), language)
    return `<div class="code-block"><div class="code-bar">${label}<button type="button" class="code-copy">复制</button></div>${code}</div>\n`
  }

  // 外链图片不加载，只显示成链接，因为加载会把读者的 IP 告诉图片所在的网站。
  const renderImage = md.renderer.rules.image!
  md.renderer.rules.image = (tokens, idx, options, env, self) => {
    const token = tokens[idx]
    const src = String(token.attrGet('src') ?? '')
    if (/^data:image\//i.test(src))
      return renderImage(tokens, idx, options, env, self)
    const text = escapeHtml(self.renderInlineAsText(token.children ?? [], options, env) || src)
    return src ? `<a class="image-link" href="${escapeHtml(src)}">图片：${text}</a>` : text
  }

  md.renderer.rules.table_open = () => '<div class="table-scroll"><table>\n'
  md.renderer.rules.table_close = () => '</table></div>\n'

  md.use(katex, { mathFence: true })
  md.use(latexMath)
  md.use(cjkEmphasis)
  md.use(svg)
  md.use(safeHtml)
  md.use(callout)
  md.use(footnote)
  md.use(taskLists, { enabled: false, label: false })
  md.use(sub)
  md.use(sup)
  md.use(mark)
  return md
}

// 每次渲染新建实例，因为 KaTeX 插件只在 md.render 结束时清掉原文用 \gdef 定义的宏，这里是分开调用 parse 和 render 的。
export async function renderMarkdown(source: string): Promise<string> {
  const md = createMarkdown()
  const env = {}
  const tokens = md.parse(source, env)
  await loadLanguages(tokens.filter(token => token.type === 'fence').map(token => fenceLanguage(token.info)))
  return md.renderer.render(tokens, md.options, env)
}

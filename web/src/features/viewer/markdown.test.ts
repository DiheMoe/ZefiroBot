// @vitest-environment jsdom
import { expect, it } from 'vitest'
import { parseChartOption } from './diagrams'
import { renderMarkdown } from './markdown'

const sample = `# 示例

\`\`\`mermaid
graph TD
  A --> B
\`\`\`

\`\`\`echarts
{"tooltip": {"formatter": "<img src=x onerror=alert(3)>{b}"}, "toolbox": {"feature": {"dataView": {"title": "<b>数据</b>"}}}, "xAxis": {"type": "category", "data": ["一", "二"]}, "yAxis": {}, "series": [{"type": "bar", "tooltip": {"formatter": "<i>{c}</i>"}, "data": [{"value": 1, "tooltip": {"formatter": "<u>{c}</u>"}}, 2]}]}
\`\`\`

<script>alert(1)</script>

正文里的 <img src=x onerror=alert(2)> 也一样。

\`\`\`svg
<svg onload="alert(7)"><script>alert(8)</script></svg>
\`\`\`

<svg width="100></svg>

<div style="color: red; position: fixed; background: url(https://example.com/a.png)">容器</div>

<div style="color: red" onclick="alert(9)">带事件</div>

<table><tr><td onclick="alert(10)">带事件</td></tr></table>
`

it('keeps unsafe HTML as text and drops unsafe styles, also inside chart options, shows complete SVG only as an image, and passes diagram sources through', async () => {
  const root = document.createElement('div')
  root.innerHTML = await renderMarkdown(sample)

  expect(root.querySelector('[data-diagram="mermaid"]')?.textContent).toContain('A --> B')
  const chart = parseChartOption(root.querySelector('[data-diagram="echarts"]')!.textContent)
  expect(chart).toMatchObject({
    tooltip: { renderMode: 'richText' },
    series: [{ tooltip: { renderMode: 'richText' }, data: [{ tooltip: { renderMode: 'richText' } }, 2] }],
  })
  expect(chart).not.toHaveProperty('toolbox')

  expect(root.querySelector('script, svg, img:not([src^="data:image/svg+xml,"])')).toBeNull()
  expect(root.querySelectorAll('img')).toHaveLength(1)
  const handlers = [...root.querySelectorAll('*')].flatMap(element => [...element.attributes]).filter(attribute => attribute.name.startsWith('on'))
  expect(handlers).toEqual([])
  expect(root.textContent).toContain('<script>alert(1)</script>')
  expect(root.textContent).toContain('<img src=x onerror=alert(2)>')
  expect(root.textContent).toContain('<svg width="100></svg>')
  expect([...root.querySelectorAll('div[style]')].map(element => element.outerHTML)).toEqual(['<div style="color: red">容器</div>'])
})

it('removes toolboxes and non-web links at any depth of a chart option', () => {
  const chart = parseChartOption(JSON.stringify({
    baseOption: { toolbox: { feature: { dataView: { lang: ['<img src=x onerror=alert(4)>'] } } }, title: { text: '标题', link: 'javascript:alert(5)', sublink: 'https://example.com/sub' } },
    options: [{ toolbox: { feature: { dataView: {} } } }],
    media: [{ option: { toolbox: { feature: { dataView: {} } } } }],
    series: [{ type: 'treemap', data: [{ name: '甲', value: 1, link: 'javascript:alert(6)' }, { name: '乙', value: 2, link: 'https://example.com/b' }] }],
  }))
  const text = JSON.stringify(chart)
  expect(text).not.toContain('toolbox')
  expect(text).not.toContain('javascript:')
  expect(text).toContain('https://example.com/sub')
  expect(text).toContain('https://example.com/b')
})

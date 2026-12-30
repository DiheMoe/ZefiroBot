interface HtmlTag {
  name: string
  closing: boolean
  selfClosing: boolean
  attrs: string
  end: number
}

// 属性整段取出再去空白，在正则里去的话，没有写完的标签会让浏览器卡住。
const tagPattern = /<(\/?)([a-z][a-z0-9]*)((?:\s[^<>]*|\/)?)>/iy

export function matchHtmlTag(src: string, pos: number, max: number): HtmlTag | null {
  tagPattern.lastIndex = pos
  const match = tagPattern.exec(src)
  if (!match || tagPattern.lastIndex > max)
    return null
  const attrs = match[3].trim()
  const selfClosing = attrs.endsWith('/')
  return {
    name: match[2].toLowerCase(),
    closing: match[1] === '/',
    selfClosing,
    attrs: selfClosing ? attrs.slice(0, -1).trimEnd() : attrs,
    end: tagPattern.lastIndex,
  }
}

export function closingTagAtEnd(src: string, pos: number, max: number, name: string): number {
  const start = src.lastIndexOf('<', max - 1)
  const tag = start < pos ? null : matchHtmlTag(src, start, max)
  return tag?.closing && tag.name === name && tag.end === max ? start : -1
}

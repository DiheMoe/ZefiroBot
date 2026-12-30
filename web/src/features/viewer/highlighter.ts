import type { ShikiTransformer } from 'shiki/core'
import type { BundledLanguage } from 'shiki/langs'
import { createHighlighterCoreSync } from 'shiki/core'
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript'
import { bundledLanguages } from 'shiki/langs'
import githubDark from 'shiki/themes/github-dark.mjs'
import githubLight from 'shiki/themes/github-light.mjs'

// 用 JavaScript 的正则引擎，因为 Oniguruma 引擎是 WebAssembly，CSP 要加上 'wasm-unsafe-eval' 才能运行它。
// forgiving 让引擎跳过转换不了的个别正则，这样的语言仍然高亮，只是个别地方可能不准，而不是整段报错。
const highlighter = createHighlighterCoreSync({
  themes: [githubLight, githubDark],
  langs: [],
  engine: createJavaScriptRegexEngine({ forgiving: true }),
})

function isBundled(language: string): language is BundledLanguage {
  return Object.hasOwn(bundledLanguages, language)
}

// Shiki 不会自动加载代码里嵌的别的语言，比如 Vue 里的 lang="ts"。
const embedded = /(?:^[ \t>*+\-\d.]*(?:`{3,}|~{3,})[ \t]*|\blang[ \t]*=[ \t]*["'{]?|\[source,[ \t]*|\\begin\{minted\}\{|^[ \t]*:)([a-z][\w+#-]*)/gim

async function loadLanguage(language: BundledLanguage, code: string): Promise<void> {
  const { default: grammars } = await bundledLanguages[language]()
  await highlighter.loadLanguage(grammars)
  if (!grammars.at(-1)?.embeddedLangsLazy?.length)
    return
  const inside = [...code.matchAll(embedded)].map(match => match[1].toLowerCase()).filter(isBundled)
  await Promise.allSettled([...new Set(inside)].map(name => highlighter.loadLanguage(bundledLanguages[name])))
}

// 某个语言加载失败时，它的代码块按纯文本显示，不影响整篇原文。
export async function loadLanguages(blocks: { language: string, code: string }[]): Promise<void> {
  await Promise.allSettled(blocks.map(({ language, code }) => isBundled(language) ? loadLanguage(language, code) : undefined))
}

export function highlight(code: string, language: string, transformer: ShikiTransformer): string {
  const lang = highlighter.getLoadedLanguages().includes(language) ? language : 'text'
  return highlighter.codeToHtml(code, {
    lang,
    themes: { light: 'github-light', dark: 'github-dark' },
    // github-dark 的注释在深色底上看不清。
    colorReplacements: { 'github-dark': { '#6a737d': '#8b949e' } },
    transformers: [transformer],
  })
}

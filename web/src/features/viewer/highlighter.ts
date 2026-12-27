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

// 某个语言加载失败时，它的代码块按纯文本显示，不影响整篇原文。
export async function loadLanguages(languages: string[]): Promise<void> {
  const wanted = [...new Set(languages)].filter(isBundled)
  await Promise.allSettled(wanted.map(language => highlighter.loadLanguage(bundledLanguages[language])))
}

export function highlight(code: string, language: string): string {
  const lang = highlighter.getLoadedLanguages().includes(language) ? language : 'text'
  return highlighter.codeToHtml(code, { lang, themes: { light: 'github-light', dark: 'github-dark' } })
}

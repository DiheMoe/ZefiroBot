// 有些浏览器的 User-Agent 里也带着别家的名字，比如 Edge 带着 Chrome、微信带着 QQ 浏览器，所以按顺序取第一个匹配的。
const browsers: [RegExp, string][] = [
  [/MicroMessenger\//, '微信'],
  [/ QQ\//, 'QQ'],
  [/QQBrowser\//, 'QQ 浏览器'],
  [/Edg(?:e|A|iOS)?\//, 'Edge'],
  [/OPR\/|Opera/, 'Opera'],
  [/SamsungBrowser\//, '三星浏览器'],
  [/Firefox\/|FxiOS\//, 'Firefox'],
  [/Chrome\/|CriOS\//, 'Chrome'],
  [/Safari\//, 'Safari'],
]

const systems: [RegExp, string][] = [
  [/iPhone/, 'iPhone'],
  [/iPad/, 'iPad'],
  [/HarmonyOS|OpenHarmony/, 'HarmonyOS'],
  [/Android/, 'Android'],
  [/Windows/, 'Windows'],
  [/Macintosh|Mac OS X/, 'macOS'],
  [/CrOS/, 'ChromeOS'],
  [/Linux/, 'Linux'],
]

const rawLimit = 40

function firstMatch(table: [RegExp, string][], userAgent: string): string | undefined {
  return table.find(([pattern]) => pattern.test(userAgent))?.[1]
}

export function deviceLabel(userAgent: string): string {
  if (!userAgent)
    return '未知设备'
  const browser = firstMatch(browsers, userAgent)
  if (!browser)
    return userAgent.length > rawLimit ? `${userAgent.slice(0, rawLimit)}…` : userAgent
  const system = firstMatch(systems, userAgent)
  return system ? `${system} ${browser}` : browser
}

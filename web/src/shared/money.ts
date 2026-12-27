export const microPerDollar = 1_000_000

// 小数位要和 QQ 的用量一样，不到 1 美元写 4 位小数，否则写 2 位，都是四舍五入。
// 只有 0 和 QQ 不同，写成 $0.00。
export function formatUSD(micro: number): string {
  if (micro === 0)
    return '$0.00'
  const tenThousandths = Math.trunc((micro + 50) / 100)
  if (tenThousandths < 10_000)
    return `$0.${String(tenThousandths).padStart(4, '0')}`
  const cents = Math.trunc((micro + 5_000) / 10_000)
  return `$${Math.trunc(cents / 100)}.${String(cents % 100).padStart(2, '0')}`
}

// 预算和价格不舍入，和 QQ 一样完整显示。
export function exactUSD(micro: number): string {
  const fraction = String(micro % microPerDollar).padStart(6, '0').replace(/0+$/, '')
  return `$${Math.trunc(micro / microPerDollar)}${fraction ? `.${fraction}` : ''}`
}

const dollarsPattern = /^(\d{1,7})(?:\.(\d{1,6}))?$/

// 按十进制的字符串换算，不经过浮点数，否则可能有误差。
export function parseUSD(text: string): number | null {
  const match = dollarsPattern.exec(text.trim())
  if (!match)
    return null
  return Number(match[1]) * microPerDollar + Number((match[2] ?? '').padEnd(6, '0'))
}

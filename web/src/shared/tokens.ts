import { formatCount } from './count'

// k 和 M 的写法要和 QQ 的用量一样。
export function tokensText(n: number): string {
  if (n >= 1_000_000)
    return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 10_000)
    return `${(n / 1_000).toFixed(1)}k`
  return formatCount(n)
}

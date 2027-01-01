import type { Spend, Tokens, UsageDates } from '@/core/api'
import { formatUSD } from '@/shared/money'
import { formatDateTime } from '@/shared/time'

export const hiddenOnPhone = 'hidden sm:table-cell'

export function allUnpriced(spend: Spend): boolean {
  return spend.requests > 0 && spend.unpriced === spend.requests
}

// 未定价的请求不算进费用，全部未定价时写 $0.00 会让人以为没有费用。
export function spendText(spend: Spend): string {
  if (allUnpriced(spend))
    return '未定价'
  return formatUSD(spend.cost_micro_usd)
}

export function promptTokens(tokens: Tokens): number {
  return tokens.input + tokens.cache_read + tokens.cache_write + tokens.cache_write_1h
}

export function cacheHitText(tokens: Tokens): string {
  const prompt = promptTokens(tokens)
  return `${prompt > 0 ? Math.round(tokens.cache_read / prompt * 100) : 0}%`
}

export function sumTokens(all: Tokens[]): Tokens {
  const sum: Tokens = { input: 0, output: 0, cache_read: 0, cache_write: 0, cache_write_1h: 0 }
  for (const tokens of all) {
    sum.input += tokens.input
    sum.output += tokens.output
    sum.cache_read += tokens.cache_read
    sum.cache_write += tokens.cache_write
    sum.cache_write_1h += tokens.cache_write_1h
  }
  return sum
}

export function costPercent(spend: Spend, total: Spend): number {
  return total.cost_micro_usd > 0 ? spend.cost_micro_usd * 100 / total.cost_micro_usd : 0
}

export function updatedText(at: string): string {
  return `更新于 ${formatDateTime(at)}`
}

export function datesText({ from, to }: UsageDates): string {
  return from === to ? from : `${from} 至 ${to}`
}

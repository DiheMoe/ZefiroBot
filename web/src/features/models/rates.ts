import type { LabeledValue } from './labeled-values'
import type { PriceSaved, Rates } from '@/core/api'
import { PriceCatalog, PriceManual, PriceNone, PriceUnchecked } from '@/core/api'
import { formatCount } from '@/shared/count'
import { formatUSD } from '@/shared/money'

export const emptyRates: Rates = { input: '', output: '', cache_read: '', cache_write: '', cache_write_1h: '' }

export const rateFields: { key: keyof Rates, label: string }[] = [
  { key: 'input', label: '输入' },
  { key: 'output', label: '输出' },
  { key: 'cache_read', label: '缓存读取' },
  { key: 'cache_write', label: '缓存写入' },
  { key: 'cache_write_1h', label: '缓存写入（1 小时）' },
]

export const rateUnitText = '美元 / 百万 tokens'

export function labeledRates(rates: Rates, count: number): LabeledValue[] {
  return rateFields.slice(0, count).map(({ key, label }) => ({ label, value: `$${rates[key]}` }))
}

const sources: Record<string, string> = {
  [PriceManual]: '手动设置',
  [PriceCatalog]: 'models.dev',
  [PriceNone]: '未设置价格',
  [PriceUnchecked]: '未查询价格',
}

export function priceSourceLabel(source: string): string {
  return sources[source]
}

export function priceSavedText(text: string, saved: PriceSaved): string {
  if (!saved.filled)
    return `${text}。历史请求的费用补算失败，每日更新 models.dev 价格后会再次补算。`
  if (saved.filled_calls > 0)
    return `${text}，已补算 ${formatCount(saved.filled_calls)} 次请求的费用，共 ${formatUSD(saved.filled_micro_usd)}`
  return text
}

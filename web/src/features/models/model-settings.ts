import type { ModelSelection } from '@/core/api'
import { EffortHigh, EffortLow, EffortMax, EffortMedium, EffortXHigh } from '@/core/api'

// 要从低到高排，因为 effortNote 按下标比较高低。
export const efforts = ['', EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax]

const effortLabels: Record<string, string> = {
  '': '默认',
  [EffortLow]: '低',
  [EffortMedium]: '中',
  [EffortHigh]: '高',
  [EffortXHigh]: '超高',
  [EffortMax]: '最高',
}

export function effortLabel(effort: string): string {
  return effortLabels[effort]
}

export function effortText({ effort, effective_effort: effective }: ModelSelection): string {
  if (effective === effort)
    return effortLabel(effort)
  return effective === '' ? `${effortLabel(effort)}（模型不支持，不发送）` : `${effortLabel(effort)}（实际发送${effortLabel(effective)}）`
}

export function effortNote({ effort, effective_effort: effective }: ModelSelection): string {
  if (effective === effort)
    return ''
  if (effective === '')
    return '该模型不支持推理强度，此设置不会发送。'
  // 主程序先往高找这个模型支持的档位，找不到才往低找，所以只有实际的比选的低时，才能说它最高到哪一档。
  if (efforts.indexOf(effective) < efforts.indexOf(effort))
    return `该模型最高支持“${effortLabel(effective)}”，实际按“${effortLabel(effective)}”发送。`
  return `该模型不支持“${effortLabel(effort)}”，实际按“${effortLabel(effective)}”发送。`
}

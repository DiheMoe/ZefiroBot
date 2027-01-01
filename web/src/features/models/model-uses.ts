import type { ChosenModel, ModelSelection, ModelUse, TextModelUse } from '@/core/api'

export const modelUseLabels: Record<ModelUse, string> = {
  main: '主模型',
  compaction: '压缩模型',
  fallback: '备用模型',
  image: '默认画图模型',
}

export const unsetTexts: Record<ModelUse, string> = {
  main: '未设置',
  compaction: '未设置，使用主模型',
  fallback: '未设置，主模型出错时回答失败',
  image: '未设置，每次由智能对话选择',
}

export const textModelUses: TextModelUse[] = ['main', 'compaction', 'fallback']
const allModelUses: ModelUse[] = [...textModelUses, 'image']

export interface ModelRef {
  provider: string
  model: string
}

export function rowIdFor(use: ModelUse): string {
  return `use-${use}`
}

export function chosenFor(selection: ModelSelection, use: TextModelUse): ChosenModel {
  return use === 'main' ? selection : selection[use]
}

export function sameModel(a: ModelRef, b: ModelRef): boolean {
  return a.provider === b.provider && a.model === b.model
}

export function modelUsesOf(selection: ModelSelection, provider: string, model?: string): ModelUse[] {
  return allModelUses.filter((use) => {
    const chosen: ModelRef = use === 'image' ? selection.image : chosenFor(selection, use)
    return chosen.model !== '' && chosen.provider === provider && (model === undefined || chosen.model === model)
  })
}

export function usesText(uses: ModelUse[]): string {
  return uses.map(use => modelUseLabels[use]).join('、')
}

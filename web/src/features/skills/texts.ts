export function switchedText(name: string, enabled: boolean): string {
  return `技能 ${name} ${enabled ? '已启用' : '已停用'}`
}

export function savedText(name: string): string {
  return `技能 ${name} 已保存`
}

export const incompleteText = '正文引用了 scripts/，机器人无法运行技能附带的脚本，该技能的功能可能不完整。'

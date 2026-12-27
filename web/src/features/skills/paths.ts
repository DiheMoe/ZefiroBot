export function skillPath(name: string): string {
  return `/skills/${encodeURIComponent(name)}`
}

// 技能名只能有小写字母、数字和连字符，新建页的地址里有下划线，不会和叫 new 的技能撞上。
export const newSkillPath = '/skills/_new'

export interface SkillsPageState {
  deleted: true
}

export interface SkillPageState {
  saved: true
}

export interface NewSkillPageState {
  newVersionOf: { name: string, hash: string }
}

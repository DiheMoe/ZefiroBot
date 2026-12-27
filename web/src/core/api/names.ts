import { KindPrivate } from './types.gen'

export function shortID(id: string): string {
  return id.slice(0, 8)
}

export function workspaceName(kind: string, id: string, name: string): string {
  if (kind === KindPrivate)
    return '我的私聊'
  return name || `群聊 ${shortID(id)}`
}

// 没有记下昵称时和 QQ 里一样叫“用户”。
export function nicknameOrDefault(nickname: string): string {
  return nickname.trim() || '用户'
}

// 标题、面包屑和提示里要认得出是谁，所以用 nicknameOrShortID，不用 nicknameOrDefault。
export function nicknameOrShortID(openid: string, nickname = ''): string {
  return nickname.trim() || `用户 ${shortID(openid)}`
}

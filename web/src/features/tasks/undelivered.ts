export type Undelivered = { text: string, error: string, refused: boolean } & ({ kind: 'answer', questionId: number } | { kind: 'message' })

export function failureText({ kind, error, refused }: Undelivered): string {
  const what = kind === 'answer' ? '回答' : '消息'
  return refused ? `${what}未送达：${error}` : `无法确认${what}是否已送达：${error}`
}

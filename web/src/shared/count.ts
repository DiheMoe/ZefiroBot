const countFormat = new Intl.NumberFormat('zh-CN')

export function formatCount(n: number): string {
  return countFormat.format(n)
}

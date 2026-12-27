export function definitionText(definition: string): string {
  return JSON.stringify(JSON.parse(definition), null, 2)
}

export function toolDescription(definition: string): string {
  const { description, title = '' } = JSON.parse(definition) as { description: string, title?: string }
  return description.trim() || title.trim()
}

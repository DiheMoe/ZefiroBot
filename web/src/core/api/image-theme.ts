import type { ImageTheme, ThemeChange } from './types.gen'
import { request } from './client'

export function getImageTheme(): Promise<ImageTheme> {
  return request('GET', 'image-theme')
}

export function setImageTheme(template: string, palette: string): Promise<void> {
  return request('PUT', 'image-theme', { body: { template, palette } satisfies ThemeChange })
}

export function resetImageTheme(): Promise<void> {
  return request('DELETE', 'image-theme')
}

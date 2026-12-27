import type { Document } from './types.gen'
import { request } from './client'

export function getDocument(token: string): Promise<Document> {
  return request('GET', `documents/${token}`)
}

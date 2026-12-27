import { createContext } from 'react'
import { ApiError, errorMessage } from './client'

export interface Loaded<T> {
  data: T | undefined
  error: string
  errorStatus: number
}

interface Entry {
  loaded?: Loaded<unknown>
  lastStartedRead: number
  adoptedRead: number
  listeners: Set<() => void>
}

export class ResourceCache {
  private readonly entries = new Map<string, Entry>()

  peek<T>(key: string): Loaded<T> | undefined {
    return this.entries.get(key)?.loaded as Loaded<T> | undefined
  }

  subscribe(key: string, listener: () => void, remember: boolean): () => void {
    const entry = this.entryFor(key)
    entry.listeners.add(listener)
    return () => {
      entry.listeners.delete(listener)
      // 失败的结果不留到下次打开，否则重新读完以前会先显示上次的报错。
      if (entry.listeners.size === 0 && (!remember || entry.loaded?.error))
        this.entries.delete(key)
    }
  }

  async read(key: string, load: () => Promise<unknown>, opening: boolean): Promise<void> {
    const entry = this.entryFor(key)
    const turn = ++entry.lastStartedRead
    let next: Loaded<unknown>
    try {
      next = { data: await load(), error: '', errorStatus: 0 }
    }
    catch (error) {
      if (entry.listeners.size === 0)
        return
      next = { data: undefined, error: errorMessage(error), errorStatus: error instanceof ApiError ? error.status : 0 }
    }
    // 先发出的请求晚回来时不盖掉新的数据。
    if (turn < entry.adoptedRead)
      return
    entry.adoptedRead = turn
    // 打开页面时才知道数据没有了或者不能看，就不再显示上次打开时的数据。
    // 页面开着时才没有的，数据要留着，因为正在编辑的文字还要给人复制。
    const gone = opening && (next.errorStatus === 403 || next.errorStatus === 404)
    entry.loaded = next.error && !gone ? { ...next, data: entry.loaded?.data } : next
    entry.listeners.forEach(listener => listener())
  }

  // 正在显示的数据由页面自己重新读，这里只清掉没有在显示的。
  forgetUnused() {
    for (const [key, entry] of this.entries) {
      if (entry.listeners.size === 0)
        this.entries.delete(key)
    }
  }

  private entryFor(key: string): Entry {
    let entry = this.entries.get(key)
    if (!entry) {
      entry = { lastStartedRead: 0, adoptedRead: 0, listeners: new Set() }
      this.entries.set(key, entry)
    }
    return entry
  }
}

export const ResourceCacheContext = createContext<ResourceCache | null>(null)

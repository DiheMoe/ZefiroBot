import type { Error as ErrorBody } from './types.gen'
import { noteServerClock } from './server-clock'
import { PathPrefix, RequestTimeoutSeconds } from './types.gen'

// 浏览器要等得比主程序久，否则会先放弃一个还在进行的请求。
const extraSeconds = 10

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly field: string

  constructor(status: number, code: string, message: string, field = '') {
    super(message)
    this.status = status
    this.code = code
    this.field = field
  }
}

export function errorMessage(error: unknown): string {
  return error instanceof ApiError ? error.message : '请求失败，请稍后重试'
}

const unauthorizedListeners = new Set<() => void>()
const forbiddenListeners = new Set<() => void>()
const writeSettledListeners = new Set<() => void>()

export function onUnauthorized(listener: () => void): () => void {
  unauthorizedListeners.add(listener)
  return () => unauthorizedListeners.delete(listener)
}

export function onForbidden(listener: () => void): () => void {
  forbiddenListeners.add(listener)
  return () => forbiddenListeners.delete(listener)
}

// 写请求失败时也调用 listener，因为超时的请求可能已经办成了。
export function onWriteSettled(listener: () => void): () => void {
  writeSettledListeners.add(listener)
  return () => writeSettledListeners.delete(listener)
}

interface RequestOptions {
  body?: unknown
  // 登录请求的 401 和 403 是这一次登录被拒，不是已有的登录失效或者身份变了。
  signingIn?: boolean
  // 主程序最多处理这个请求多久。
  timeoutSeconds?: number
}

export async function request<T = void>(method: string, path: string, { body, signingIn = false, timeoutSeconds = RequestTimeoutSeconds }: RequestOptions = {}): Promise<T> {
  let response: Response
  try {
    response = await fetch(PathPrefix + path, {
      method,
      // 写请求没有请求体也要带上 JSON 的类型，否则主程序回 415。
      headers: method === 'GET' ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
      // 不限时的话，丢包的手机网络上 fetch 要等很久才失败，页面会一直停在加载中。
      signal: AbortSignal.timeout((timeoutSeconds + extraSeconds) * 1000),
    })
  }
  catch {
    throw new ApiError(0, '', '无法连接服务器，请检查网络后重试')
  }
  finally {
    if (method !== 'GET')
      writeSettledListeners.forEach(listener => listener())
  }
  noteServerClock(response)
  if (response.status === 401 && !signingIn)
    unauthorizedListeners.forEach(listener => listener())
  if (response.status === 403 && !signingIn)
    forbiddenListeners.forEach(listener => listener())
  if (!response.ok)
    throw await errorOf(response)
  if (response.status === 204)
    return undefined as T
  return await response.json() as T
}

// 路径不存在、方法不对和代理出错时响应体不是 JSON。
async function errorOf(response: Response): Promise<ApiError> {
  const body = await response.json().catch(() => null) as Partial<ErrorBody> | null
  if (typeof body?.message === 'string' && body.message !== '')
    return new ApiError(response.status, String(body.code ?? ''), body.message, typeof body.field === 'string' ? body.field : '')
  return new ApiError(response.status, '', `请求失败（HTTP ${response.status}）`)
}

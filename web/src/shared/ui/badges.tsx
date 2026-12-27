import type { ReactNode } from 'react'
import { useState } from 'react'

// Array.from 按码点切分，名字以表情开头时不会切出半个字符。
function initialOf(name: string): string {
  return (Array.from(name.trim())[0] ?? '?').toUpperCase()
}

const avatarSizes = {
  sm: 'h-6 w-6 text-xs',
  md: 'h-8 w-8 text-13',
  lg: 'h-12 w-12 text-base',
}

// 人是圆的，群是方的。
export function Avatar({ name, src = '', size = 'md', square = false }: { name: string, src?: string, size?: keyof typeof avatarSizes, square?: boolean }) {
  // 状态里带着地址，换了地址时旧地址的结果自然作废。
  const [settled, setSettled] = useState({ src: '', loaded: false })
  const loaded = settled.src === src && settled.loaded
  const failed = settled.src === src && !settled.loaded
  return (
    <span className={`relative flex shrink-0 items-center justify-center overflow-hidden border border-gray-alpha-400 bg-gray-100 font-medium text-gray-900 ${square ? 'rounded-lg' : 'rounded-full'} ${avatarSizes[size]}`} aria-hidden="true">
      {/* 加载完才去掉底下的字，否则头像有透明的部分时会透出字来。 */}
      {!loaded && initialOf(name)}
      {src && !failed && (
        <img
          src={src}
          alt=""
          loading="lazy"
          className="absolute inset-0 h-full w-full object-cover"
          onLoad={() => setSettled({ src, loaded: true })}
          onError={() => setSettled({ src, loaded: false })}
        />
      )}
    </span>
  )
}

const badgeTones = {
  gray: 'bg-gray-200 text-gray-1000',
  blue: 'bg-blue-100 text-blue-900',
  green: 'bg-green-100 text-green-900',
  amber: 'bg-amber-100 text-amber-900',
  red: 'bg-red-100 text-red-900',
}

export function Badge({ children, tone = 'gray' }: { children: ReactNode, tone?: keyof typeof badgeTones }) {
  return <span className={`inline-flex h-5 shrink-0 items-center rounded-full px-2 text-xs font-medium whitespace-nowrap ${badgeTones[tone]}`}>{children}</span>
}

const dotTones = {
  gray: 'bg-gray-600',
  blue: 'bg-blue-700',
  green: 'bg-green-700',
  amber: 'bg-amber-700',
  red: 'bg-red-700',
}

export type StatusTone = keyof typeof dotTones

export function Status({ children, tone }: { children: ReactNode, tone: StatusTone }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-2 text-sm whitespace-nowrap text-gray-1000">
      <span className={`h-2 w-2 rounded-full ${dotTones[tone]}`} aria-hidden="true" />
      {children}
    </span>
  )
}

export function EnabledStatus({ enabled }: { enabled: boolean }) {
  return <Status tone={enabled ? 'green' : 'gray'}>{enabled ? '已启用' : '已停用'}</Status>
}

import type { ComponentProps, ReactNode } from 'react'
import { Fragment } from 'react'
import { Link } from 'react-router'
import { ErrorAlert } from './feedback'

export function PageShell({ children }: { children: ReactNode }) {
  return <div className="mx-auto w-full max-w-[1240px] px-4 pt-6 pb-16 sm:px-6 sm:pt-8 lg:px-8">{children}</div>
}

interface SplitLayoutProps {
  lead?: ReactNode
  aside: ReactNode
  children?: ReactNode
}

export function SplitLayout({ lead, aside, children }: SplitLayoutProps) {
  // 第二行占掉多出来的高度，否则 aside 比左边高时，lead 和 children 之间会被撑开。
  return (
    <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:grid-rows-[auto_1fr]">
      <div className="min-w-0 space-y-6 empty:hidden">{lead}</div>
      <div className="min-w-0 space-y-6 xl:col-start-2 xl:row-span-2 xl:row-start-1">{aside}</div>
      <div className="min-w-0 space-y-6 empty:hidden">{children}</div>
    </div>
  )
}

export function FormColumns({ left, right }: { left: ReactNode, right: ReactNode }) {
  return (
    <div className="grid items-start gap-6 max-xl:max-w-[720px] xl:grid-cols-2">
      <div className="min-w-0 space-y-6">{left}</div>
      <div className="min-w-0 space-y-6">{right}</div>
    </div>
  )
}

interface Crumb {
  label: string
  to: string
}

interface PageHeaderProps {
  title: string
  description?: ReactNode
  // 从最上面的一级排到上一级，不包括当前页。
  crumbs?: Crumb[]
  avatar?: ReactNode
  badges?: ReactNode
  actions?: ReactNode
}

export function PageHeader({ title, description, crumbs, avatar, badges, actions }: PageHeaderProps) {
  return (
    <header className="mb-6 space-y-3">
      <title>{`${title} – Zefiro`}</title>
      {crumbs && (
        <nav aria-label="面包屑" className="flex min-w-0 items-center gap-2 text-sm text-gray-900">
          {crumbs.map(crumb => (
            <Fragment key={crumb.to}>
              <Link to={crumb.to} className="-my-2 truncate py-2 transition-colors hover:text-gray-1000">{crumb.label}</Link>
              <span aria-hidden="true" className="text-gray-500">/</span>
            </Fragment>
          ))}
          <span aria-current="page" className="min-w-0 truncate text-gray-1000">{title}</span>
        </nav>
      )}
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
        <div className="flex min-w-0 items-center gap-3">
          {avatar}
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <h1 className="min-w-0 text-2xl font-semibold tracking-[-0.02em] break-words">{title}</h1>
              {badges}
            </div>
            {description && <p className="text-sm text-gray-900">{description}</p>}
          </div>
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
    </header>
  )
}

export function SectionTitle({ children, action }: { children: ReactNode, action?: ReactNode }) {
  return (
    <div className="mb-3 flex min-h-8 items-center justify-between gap-3">
      <h2 className="text-base font-semibold">{children}</h2>
      {action}
    </div>
  )
}

type CardProps = Omit<ComponentProps<'section'>, 'title'> & {
  title?: string
  description?: ReactNode
  action?: ReactNode
  footer?: ReactNode
  footerAction?: ReactNode
  flush?: boolean
}

export function Card({ title, description, action, footer, footerAction, flush = false, className = '', children, ...props }: CardProps) {
  return (
    <section {...props} className={`surface overflow-hidden focus:outline-none ${className}`}>
      {(title || action) && (
        <div className={`flex justify-between gap-4 px-4 py-4 sm:px-6 sm:py-5 ${description ? 'items-start' : 'items-center'}`}>
          <div className="min-w-0 space-y-1">
            <h2 className="text-base font-semibold">{title}</h2>
            {description && <p className="text-13 text-gray-900">{description}</p>}
          </div>
          {action}
        </div>
      )}
      {children && (flush ? <div className={title ? 'border-t border-gray-400' : ''}>{children}</div> : <div className={`space-y-4 px-4 pb-4 empty:hidden sm:px-6 sm:pb-5 ${title || action ? '' : 'pt-4 sm:pt-5'}`}>{children}</div>)}
      {(footer || footerAction) && (
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3 border-t border-gray-400 px-4 py-3 sm:min-h-14 sm:px-6">
          <div className="min-w-0 flex-1 basis-48 text-13 text-gray-900 empty:hidden">{footer}</div>
          {footerAction && <div className="ml-auto flex gap-2">{footerAction}</div>}
        </div>
      )}
    </section>
  )
}

// flush 的 Card 没有内边距，里面的报错要用 CardError，直接用 ErrorAlert 会贴着卡片的边。
export function CardError(props: ComponentProps<typeof ErrorAlert>) {
  return props.error && <div className="border-gray-400 p-4 not-first:border-t not-last:border-b sm:px-6"><ErrorAlert {...props} /></div>
}

const textLink = 'text-blue-900 underline-offset-4 hover:underline'

export function TextLink({ className = '', ...props }: ComponentProps<typeof Link>) {
  return <Link {...props} className={`${textLink} ${className}`} />
}

export function ExternalLink({ href, children }: { href: string, children: ReactNode }) {
  return <a href={href} target="_blank" rel="noreferrer" className={textLink}>{children}</a>
}

export function CardLink({ to, children }: { to: string, children: string }) {
  return <TextLink to={to} className="shrink-0 max-sm:-my-3 max-sm:py-3">{children}</TextLink>
}

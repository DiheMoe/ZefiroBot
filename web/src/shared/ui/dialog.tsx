import type { ReactNode, SyntheticEvent } from 'react'
import { useLayoutEffect, useRef } from 'react'
import { Button, IconButton } from './button'
import { InlineError } from './feedback'
import { CloseIcon } from './icons'
import { playExit } from './motion'

// 卸载以前先关掉，浏览器才会把焦点还给打开它的按钮，直接从页面上拿掉时焦点会落到页面开头。
function useModal() {
  const dialogRef = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    const dialog = dialogRef.current!
    dialog.showModal()
    return () => {
      // playExit 要在 close() 前面，因为关掉以后就读不到滚动的位置了。
      playExit(dialog, () => {
        // showModal() 和 show() 都会把焦点抢回来，所以只加上 open，遮罩自己画。
        dialog.open = true
        dialog.classList.add('inset-y-0')
        const backdrop = document.createElement('div')
        backdrop.className = 'fixed inset-0 z-50 animate-fade bg-overlay'
        backdrop.append(dialog)
        return backdrop
      })
      dialog.close()
    }
  }, [])
  return dialogRef
}

interface ModalProps {
  label: string
  onClose: () => void
  busy?: boolean
  // 点外面就会关掉，所以里面有填到一半的内容时不要用。
  dismissible?: boolean
  className: string
  children: ReactNode
}

export function Modal({ label, onClose, busy = false, dismissible = false, className, children }: ModalProps) {
  const dialogRef = useModal()
  // 从输入框里拖选文字、在外面松开时，click 也算在对话框上，所以还要看是不是在外面按下的。
  const pressedOutsideRef = useRef(false)

  // 浏览器不理会 preventDefault 硬关掉时也要通知调用方，否则调用方以为它还开着。
  // close 事件是异步到达的，到达时对话框又开着，说明是开发时 StrictMode 关掉又重新打开的那一次，不是用户关的。
  function closed(event: SyntheticEvent<HTMLDialogElement>) {
    if (!event.currentTarget.open)
      onClose()
  }

  return (
    <dialog
      ref={dialogRef}
      aria-label={label}
      onCancel={(event) => {
        // 让浏览器自己关的话，到 React 拿掉它以前会空出一帧，退出动画就断开了。
        event.preventDefault()
        if (!busy)
          onClose()
      }}
      onClose={closed}
      onPointerDown={(event) => {
        pressedOutsideRef.current = event.target === event.currentTarget
      }}
      onClick={(event) => {
        if (dismissible && !busy && pressedOutsideRef.current && event.target === event.currentTarget)
          onClose()
      }}
      className={`border-gray-400 bg-background-100 p-0 text-gray-1000 backdrop:animate-fade backdrop:bg-overlay ${className}`}
    >
      {children}
    </dialog>
  )
}

const sheet = 'mx-0 mt-auto mb-0 max-h-[92dvh] w-full max-w-none flex-col overflow-hidden rounded-t-xl border-t shadow-(--shadow-modal) open:flex max-sm:open:animate-rise sm:m-auto sm:max-h-[min(88dvh,48rem)] sm:w-[calc(100%-2rem)] sm:rounded-xl sm:border sm:open:animate-pop'
const footer = 'flex shrink-0 gap-2 border-t border-gray-400 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:justify-between sm:px-6 sm:py-4'

interface ConfirmDialogProps {
  title: string
  children: ReactNode
  confirmLabel: string
  cancelLabel?: string
  danger?: boolean
  onConfirm: () => void
  onClose: () => void
}

export function ConfirmDialog({ title, children, confirmLabel, cancelLabel = '取消', danger, onConfirm, onClose }: ConfirmDialogProps) {
  return (
    <Modal label={title} onClose={onClose} dismissible className={`${sheet} sm:max-w-md`}>
      <div className="space-y-3 px-4 py-5 sm:px-6 sm:py-6">
        <h2 className="text-xl font-semibold tracking-[-0.01em] break-words">{title}</h2>
        <div className="space-y-2 text-sm text-gray-900">{children}</div>
      </div>
      <div className={footer}>
        <Button onClick={onClose} className="max-sm:flex-1">{cancelLabel}</Button>
        <Button
          variant={danger ? 'danger' : 'primary'}
          onClick={() => {
            onClose()
            onConfirm()
          }}
          className="max-sm:flex-1"
        >
          {confirmLabel}
        </Button>
      </div>
    </Modal>
  )
}

interface DialogProps {
  title: string
  description?: ReactNode
  onClose: () => void
  busy?: boolean
  notes?: ReactNode
  error?: string
  submit: { label: string, form?: string, onClick?: () => void, disabled?: boolean }
  children: ReactNode
}

export function Dialog({ title, description, onClose, busy = false, notes, error = '', submit, children }: DialogProps) {
  const bodyRef = useRef<HTMLDivElement>(null)
  // 浏览器默认把焦点交给第一个能操作的元素，也就是“关闭”，打开以后不能直接填写。
  useLayoutEffect(() => {
    bodyRef.current?.querySelector<HTMLElement>('input, select, textarea')?.focus()
  }, [])

  return (
    <Modal label={title} onClose={onClose} busy={busy} className={`${sheet} sm:max-w-xl`}>
      <div className="flex shrink-0 items-start gap-3 border-b border-gray-400 px-4 py-4 sm:px-6 sm:py-5">
        <div className="min-w-0 flex-1 space-y-1">
          <h2 className="text-xl font-semibold tracking-[-0.01em] break-words">{title}</h2>
          {description && <p className="text-sm text-gray-900">{description}</p>}
        </div>
        <IconButton label="关闭" onClick={onClose} disabled={busy} className="-my-2 -mr-2 sm:-my-0.5"><CloseIcon className="h-4 w-4" /></IconButton>
      </div>
      <div ref={bodyRef} className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 sm:px-6">{children}</div>
      {(notes || error) && (
        <div className="shrink-0 space-y-2 border-t border-gray-400 px-4 py-3 text-13 text-gray-900 empty:hidden sm:px-6">
          {notes}
          <InlineError error={error} />
        </div>
      )}
      <div className={footer}>
        <Button onClick={onClose} disabled={busy} className="max-sm:flex-1">取消</Button>
        <Button
          type={submit.form ? 'submit' : 'button'}
          variant="primary"
          form={submit.form}
          disabled={submit.disabled}
          busy={busy}
          onClick={submit.onClick}
          className="max-sm:flex-[2]"
        >
          {submit.label}
        </Button>
      </div>
    </Modal>
  )
}

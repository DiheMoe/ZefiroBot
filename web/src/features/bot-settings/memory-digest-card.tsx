import { useState } from 'react'
import { errorAlertProps, getMemoryDigest, switchMemoryDigest, useResource, useSwitchAction } from '@/core/api'
import { Card, ConfirmDialog, ErrorAlert, Skeleton, ToggleSwitch } from '@/shared/ui'

export function MemoryDigestCard() {
  const digest = useResource('memory-digest', getMemoryDigest)
  const action = useSwitchAction(digest.refresh)
  const [confirmingOff, setConfirmingOff] = useState(false)
  const enabled = action.wanted ?? digest.data?.enabled

  function switchTo(next: boolean) {
    return action.switchTo(next, () => switchMemoryDigest(next), next ? '记忆自动整理已启用' : '记忆自动整理已停用')
  }

  return (
    <>
      <Card
        title="记忆自动整理"
        action={enabled === undefined
          ? digest.loading && <Skeleton className="h-5 w-9 rounded-full" />
          : <ToggleSwitch enabled={enabled} busy={action.pending} label="记忆自动整理" onChange={next => next ? void switchTo(true) : setConfirmingOff(true)} />}
      >
        <ErrorAlert {...errorAlertProps(action, digest)} />
      </Card>
      {confirmingOff && (
        <ConfirmDialog title="停用记忆自动整理" confirmLabel="停用" danger onConfirm={() => void switchTo(false)} onClose={() => setConfirmingOff(false)}>
          <p>未完成的整理会被丢弃且无法恢复，已有的记忆不受影响。</p>
        </ConfirmDialog>
      )}
    </>
  )
}

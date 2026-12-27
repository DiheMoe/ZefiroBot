import { Button, Card, ErrorAlert, PlainText } from '@/shared/ui'
import { minutesLeftText } from './labels'

interface ConfirmCardProps {
  text: string
  leftMs: number
  busy: 'confirm' | 'cancel' | null
  error: string
  onConfirm: () => void
  onCancel: () => void
}

// 任务说明要全部显示在按钮上面，因为确认的人要看全原文才能确认，和 QQ 里的确认卡片一样。
export function ConfirmCard({ text, leftMs, busy, error, onConfirm, onCancel }: ConfirmCardProps) {
  const open = leftMs > 0
  return (
    <Card
      title="确认任务"
      description={!open && '已超过确认期限，任务即将过期。'}
      footer={open && minutesLeftText(leftMs)}
      footerAction={open && (
        <>
          <Button blocked={busy !== null} busy={busy === 'cancel'} onClick={onCancel}>取消任务</Button>
          <Button variant="primary" blocked={busy !== null} busy={busy === 'confirm'} onClick={onConfirm}>确认任务</Button>
        </>
      )}
    >
      <PlainText text={text} />
      <ErrorAlert error={error} />
    </Card>
  )
}

import { CopyButton } from '@/shared/ui'
import { shortID } from './api'

export function CopyableID({ id, label }: { id: string, label: string }) {
  return (
    <span className="flex items-center gap-1">
      <span className="font-mono text-13">{shortID(id)}</span>
      <span className="-my-3 sm:-my-1.5"><CopyButton text={id} label={label} /></span>
    </span>
  )
}

import { MaxPasswordRunes, MinPasswordRunes } from '@/core/api'
import { FormInput } from '@/shared/ui'

export const passwordMismatchText = '两次输入的密码不一致'

// 长度用 pattern 按字符检查，和主程序一样，因为 minLength 和 maxLength 按 UTF-16 码元计数，带 emoji 时结论和主程序不同。
const lengthPattern = `[\\s\\S]{${MinPasswordRunes},${MaxPasswordRunes}}`
const lengthHint = `${MinPasswordRunes}–${MaxPasswordRunes} 个字符`

interface NewPasswordFieldsProps {
  password: string
  confirmation: string
  onPassword: (password: string) => void
  onConfirmation: (confirmation: string) => void
}

export function NewPasswordFields({ password, confirmation, onPassword, onConfirmation }: NewPasswordFieldsProps) {
  return (
    <>
      <FormInput
        label="新密码"
        type="password"
        value={password}
        onChange={event => onPassword(event.target.value)}
        hint={lengthHint}
        required
        pattern={lengthPattern}
        title={lengthHint}
        autoComplete="new-password"
      />
      <FormInput
        label="确认新密码"
        type="password"
        value={confirmation}
        onChange={event => onConfirmation(event.target.value)}
        required
        pattern={lengthPattern}
        title={lengthHint}
        autoComplete="new-password"
      />
    </>
  )
}

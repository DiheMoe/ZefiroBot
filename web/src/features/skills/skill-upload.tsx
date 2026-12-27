import type { ChangeEvent } from 'react'
import type { SavedSkill } from '@/core/api'
import { useState } from 'react'
import { MaxSkillFileBytes, MaxSkillZipBytes, useAction } from '@/core/api'
import { Card, Field, FileInput, Spinner } from '@/shared/ui'
import { base64Of, save } from './save'

// 主程序先去掉开头的 BOM、把 CRLF 换成 LF 再检查大小，这里照样算，否则 Windows 上写的 SKILL.md 可能被网页先拦下。
// 去掉的字节不超过一半再加上 BOM，所以超过上限两倍加 3 字节的文件不用读出来就知道太大。
async function skillMDTooLarge(file: File): Promise<boolean> {
  if (file.size <= MaxSkillFileBytes)
    return false
  if (file.size > 2 * MaxSkillFileBytes + 3)
    return true
  const bytes = new Uint8Array(await file.arrayBuffer())
  let size = bytes.length
  if (bytes[0] === 0xEF && bytes[1] === 0xBB && bytes[2] === 0xBF)
    size -= 3
  for (let i = 1; i < bytes.length; i++) {
    if (bytes[i - 1] === 0x0D && bytes[i] === 0x0A)
      size--
  }
  return size > MaxSkillFileBytes
}

interface SkillUploadProps {
  // 上传已有技能的新版本时是打开它的页面时看到的 Hash，添加新技能时为空。
  replaces: string
  conflict: string
  onSaved: (saved: SavedSkill) => void
}

export function SkillUpload({ replaces, conflict, onSaved }: SkillUploadProps) {
  const saving = useAction()
  const [fileError, setFileError] = useState('')

  async function upload(file: File, kind: 'zip' | 'skill_md') {
    const saved = await saving.run(async () => {
      const content = await base64Of(file).catch((error: unknown) => {
        setFileError('文件读取失败，请重新选择。')
        throw error
      })
      return save({ skill_md: '', zip: '', [kind]: content, replaces }, conflict)
    })
    if (saved.ok)
      onSaved(saved.value)
  }

  async function pick(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]
    event.target.value = ''
    setFileError('')
    if (!file || saving.pending)
      return
    const name = file.name.toLowerCase()
    if (name.endsWith('.zip')) {
      if (file.size > MaxSkillZipBytes) {
        setFileError(`zip 包不能超过 ${MaxSkillZipBytes >> 20} MiB。仅支持文本文件，请移除图片、字体等文件后重新打包。`)
        return
      }
      await upload(file, 'zip')
      return
    }
    if (!name.endsWith('.md')) {
      setFileError('仅支持 SKILL.md 或技能目录的 zip 包。')
      return
    }
    let tooLarge: boolean
    try {
      tooLarge = await skillMDTooLarge(file)
    }
    catch {
      setFileError('文件读取失败，请重新选择。')
      return
    }
    if (tooLarge) {
      setFileError(`SKILL.md 不能超过 ${MaxSkillFileBytes >> 10} KiB。`)
      return
    }
    // 不用 file.text()，它把不是 UTF-8 的字节悄悄换成 U+FFFD，主程序就拦不住 GBK 这类编码了。
    await upload(file, 'skill_md')
  }

  return (
    <Card title="上传文件">
      <Field
        label="SKILL.md 或技能目录的 zip 包"
        hint="zip 包中的 SKILL.md 须位于根目录，或位于唯一的顶层目录且目录名与 name 相同。仅支持 UTF-8 文本文件，scripts/ 下的脚本和图片等文件会被跳过。"
        error={fileError || saving.error}
      >
        {control => <FileInput {...control} accept=".md,.zip" onChange={event => void pick(event)} />}
      </Field>
      {saving.pending && (
        <p role="status" className="flex items-center gap-2 text-13 text-gray-900">
          <Spinner />
          正在上传
        </p>
      )}
    </Card>
  )
}

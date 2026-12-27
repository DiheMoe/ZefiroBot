import type { ConversationImage, ConversationQuote, RecalledMemory } from '@/core/api'
import { ImageDisabled, ImageInChat, ImageOverLimit, ImageStored, ImageUnreadable, ImageUnsupported, MemoryGlobal, MemoryPerson, MemoryWorkspace, shortID } from '@/core/api'
import { Badge, BoxedText, ClampedText, PlainText } from '@/shared/ui'

const imageStates: Record<string, string> = {
  [ImageInChat]: '图片，群聊记录中的图片不下载',
  [ImageUnreadable]: '图片，读取失败',
  [ImageOverLimit]: '图片，超出单条消息的图片数上限',
  [ImageDisabled]: '图片，未启用图片功能',
  [ImageUnsupported]: '图片，模型不支持图片输入',
}

function imageText(image: ConversationImage): string {
  return image.state === ImageStored ? `图片 ${image.width}×${image.height}` : imageStates[image.state]
}

export function MessageContent({ text, voices, images }: { text: string, voices: string[], images: ConversationImage[] }) {
  return (
    <>
      {text && <ClampedText text={text} />}
      {voices.map((voice, index) => (
        // eslint-disable-next-line react/no-array-index-key -- 同一条消息里两段语音的文字可能一样
        <PlainText key={index} text={voice ? `语音转文字：${voice}` : '语音，未识别出文字'} />
      ))}
      {images.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {images.map((image, index) => (
            // eslint-disable-next-line react/no-array-index-key -- 同一条消息里可能有两张一样的图片
            <Badge key={index} tone={image.state === ImageUnreadable ? 'red' : 'gray'}>{imageText(image)}</Badge>
          ))}
        </div>
      )}
    </>
  )
}

export function Quote({ quote }: { quote: ConversationQuote }) {
  return (
    <div className="space-y-1.5 border-l-2 border-gray-400 pl-3 text-gray-900">
      <p className="text-13">引用的消息</p>
      <MessageContent text={quote.text} voices={quote.voices} images={quote.images} />
    </div>
  )
}

const scopes: Record<string, string> = {
  [MemoryGlobal]: '全局记忆',
  [MemoryWorkspace]: '群记忆',
  [MemoryPerson]: '个人记忆',
}

export function Recalls({ recalls, className }: { recalls: RecalledMemory[], className: string }) {
  return recalls.map((recall) => {
    const key = `${recall.scope}:${recall.subject_openid}`
    if (recall.text)
      return <BoxedText key={key} text={recall.text} className={className} />
    const owner = recall.subject_openid ? `（${shortID(recall.subject_openid)}）` : ''
    return <p key={key} className="text-13 text-gray-900">{`${scopes[recall.scope]}${owner}已全部删除`}</p>
  })
}

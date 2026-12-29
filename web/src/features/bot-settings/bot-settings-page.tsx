import { FormColumns, PageHeader, PageShell } from '@/shared/ui'
import { AlertMailboxCard } from './alert-mailbox-card'
import { CommitAuthorCard } from './commit-author-card'
import { GlobalMemories } from './global-memories'
import { ImageThemeCard } from './image-theme-card'
import { MemoryDigestCard } from './memory-digest-card'
import { PersonaCard } from './persona-card'
import { SteamKeysCard } from './steam-keys-card'
import { ToolKeysCard } from './tool-keys-card'

export function BotSettingsPage() {
  return (
    <PageShell>
      <PageHeader title="机器人设置" />
      <FormColumns
        left={(
          <>
            <PersonaCard />
            <ImageThemeCard />
            <ToolKeysCard />
            <SteamKeysCard />
            <CommitAuthorCard />
          </>
        )}
        right={(
          <>
            <GlobalMemories />
            <MemoryDigestCard />
            <AlertMailboxCard />
          </>
        )}
      />
    </PageShell>
  )
}

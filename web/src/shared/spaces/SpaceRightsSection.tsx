import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { updateSpace, type Account, type Space } from '../bridge/index.ts'
import { t } from '../i18n/index.ts'
import { useMutation, wentThrough } from '../query/index.ts'
import { Section } from '../ui/index.ts'
import { changed, problemsOf, type Draft } from './rights.ts'
import { RightsEditor } from './RightsEditor.tsx'

type Props = {
  space: Space
  accounts: Account[]
  title: string
  description: string
}

// The rights of a space's accounts, edited together and saved with one button.
export function SpaceRightsSection({ space, accounts, title, description }: Props) {
  const saved: Draft = { accounts: space.accounts, default_account_id: space.default_account_id }
  // A new answer from the server (after saving) starts the draft over.
  return (
    <Section title={title} description={description}>
      <RightsForm key={JSON.stringify(saved)} space={space} saved={saved} accounts={accounts} />
    </Section>
  )
}

function RightsForm({ space, saved, accounts }: { space: Space; saved: Draft; accounts: Account[] }) {
  const [draft, setDraft] = useState<Draft>(saved)
  const save = useMutation({
    mutationFn: (next: Draft) =>
      updateSpace(space.id, space.kind === 'account' ? { accounts: next.accounts } : { accounts: next.accounts, default_account_id: next.default_account_id }),
    meta: { errorToast: true },
  })
  const dirty = changed(saved, draft)
  const problems = draft.accounts.flatMap(problemsOf)

  async function submit() {
    if (await wentThrough(save.mutateAsync(draft))) toast.success(t({ defaultMessage: 'The rights were saved.' }))
  }

  return (
    <>
      <RightsEditor
        draft={draft}
        onChange={setDraft}
        accounts={accounts}
        savedIds={saved.accounts.map((row) => row.account_id)}
        accesses={space.accesses}
        fixed={space.kind === 'account'}
      />
      {dirty ? (
        <div className="save-bar">
          <span className="muted">
            {problems.length > 0 ? t({ defaultMessage: 'Some accounts may send only to allowed recipients, but have none.' }) : t({ defaultMessage: 'You have changes that aren’t saved yet.' })}
          </span>
          <Button disabled={save.isPending} onClick={() => setDraft(saved)}>
            {t({ defaultMessage: 'Discard changes' })}
          </Button>
          <Button data-variant="solid" disabled={save.isPending} onClick={submit}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save rights' })}
          </Button>
        </div>
      ) : null}
    </>
  )
}

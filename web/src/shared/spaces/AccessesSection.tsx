import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { errorMessage } from '../api/index.ts'
import { ADD } from '../areas/index.ts'
import { accessesKey, createAccess, deleteAccess, listAccesses, type Access, type NewAccess, type Space } from '../bridge/index.ts'
import { formatDate, isPast, isoTimestamp } from '../format/index.ts'
import { FormattedMessage, t } from '../i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../query/index.ts'
import { EmptyState, ErrorState, LoadingState, Section, StatusBadge } from '../ui/index.ts'
import { CreateAccessDialog } from './CreateAccessDialog.tsx'
import { KeyDialog } from './KeyDialog.tsx'

// The programs connected to a space (by signing in) and its access keys, with creating and removing them.
export function AccessesSection({ space }: { space: Space }) {
  const accesses = useQuery({ queryKey: accessesKey(space.id), queryFn: () => listAccesses(space.id) })
  const [creating, setCreating] = useState(false)
  const [shown, setShown] = useState<{ name: string; key: string } | null>(null)
  const create = useMutation({ mutationFn: (input: NewAccess) => createAccess(space.id, input) })
  const remove = useMutation({ mutationFn: deleteAccess, meta: { errorToast: true } })

  async function add(input: NewAccess) {
    const created = await create.mutateAsync(input)
    create.reset()
    setCreating(false)
    setShown({ name: created.access.name, key: created.token })
  }

  async function removeOne(access: Access) {
    const program = access.kind === 'oauth'
    const name = programName(access)
    const yes = await confirm({
      title: program ? t({ defaultMessage: 'Disconnect {name}?' }, { name }) : t({ defaultMessage: 'Delete the access key {name}?' }, { name }),
      description: program
        ? t({ defaultMessage: 'The program is turned away right away. To use it again, connect it again from the program.' })
        : t({ defaultMessage: 'Programs that use this key are turned away right away. This can’t be undone.' }),
      confirmLabel: program ? t({ defaultMessage: 'Disconnect' }) : t({ defaultMessage: 'Delete key' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    if (!(await wentThrough(remove.mutateAsync(access.id)))) return
    toast.success(program ? t({ defaultMessage: '{name} was disconnected.' }, { name }) : t({ defaultMessage: 'The access key {name} was deleted.' }, { name }))
  }

  return (
    <Section
      title={t({ defaultMessage: 'Connected programs' })}
      description={t({ defaultMessage: 'Programs that sign in by themselves only need the address above. For others, create an access key.' })}
      actions={<Button onClick={() => setCreating(true)}>{ADD.accessKey}</Button>}
    >
      {accesses.status === 'pending' ? <LoadingState /> : null}
      {accesses.status === 'error' ? (
        <ErrorState title={t({ defaultMessage: 'Couldn’t load the connected programs' })} message={errorMessage(accesses.error)} onRetry={() => accesses.refetch()} />
      ) : null}
      {accesses.status === 'success' && accesses.data.length === 0 ? (
        <EmptyState title={t({ defaultMessage: 'No programs are connected yet' })} description={t({ defaultMessage: 'Add the address to your AI program, or create an access key for it.' })} />
      ) : null}
      {accesses.status === 'success' && accesses.data.length > 0 ? (
        <ul className="record-list access-list" aria-label={t({ defaultMessage: 'Connected programs' })}>
          {accesses.data.map((access) => (
            <li className="record-row" key={access.id}>
              <div className="record-main">
                <h3 className="record-title">
                  {programName(access)}
                  {access.expires_at && isPast(access.expires_at) ? <StatusBadge tone="warning">{t({ defaultMessage: 'Expired' })}</StatusBadge> : null}
                </h3>
                <ul className="record-facts">
                  <li>{access.kind === 'oauth' ? t({ defaultMessage: 'Signed in by itself' }) : t({ defaultMessage: 'Access key' })}</li>
                  <li>{narrowingText(access)}</li>
                  <li>
                    <FormattedMessage
                      defaultMessage="Created <time>{when}</time>"
                      values={{ when: formatDate(access.created_at), time: (c) => <time dateTime={isoTimestamp(access.created_at)}>{c}</time> }}
                    />
                  </li>
                  <li>
                    {access.last_used_at ? (
                      <FormattedMessage
                        defaultMessage="Last used <time>{when}</time>"
                        values={{ when: formatDate(access.last_used_at), time: (c) => <time dateTime={isoTimestamp(access.last_used_at ?? '')}>{c}</time> }}
                      />
                    ) : (
                      t({ defaultMessage: 'Not used yet' })
                    )}
                  </li>
                  {access.expires_at && !isPast(access.expires_at) ? <li>{t({ defaultMessage: 'Works until {when}' }, { when: formatDate(access.expires_at) })}</li> : null}
                </ul>
              </div>
              <div className="record-actions">
                <Button data-variant="destructive" onClick={() => removeOne(access)}>
                  {access.kind === 'oauth' ? t({ defaultMessage: 'Disconnect' }) : t({ defaultMessage: 'Delete', description: 'Deletes an access key' })}
                  <span className="visually-hidden"> {programName(access)}</span>
                </Button>
              </div>
            </li>
          ))}
        </ul>
      ) : null}
      <CreateAccessDialog open={creating} onOpenChange={setCreating} onSubmit={add} />
      <KeyDialog shown={shown} url={space.url} onClose={() => setShown(null)} />
    </Section>
  )
}

function programName(access: Access): string {
  return access.kind === 'oauth' && access.client_name ? access.client_name : access.name
}

function narrowingText(access: Access): string {
  if (access.read_only) return t({ defaultMessage: 'Read only' })
  if (access.no_send) return t({ defaultMessage: 'No sending' })
  return t({ defaultMessage: 'Everything the space allows' })
}

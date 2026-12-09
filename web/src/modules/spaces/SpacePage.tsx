import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { ApiError, errorMessage, isNotFound } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { deleteSpace, getSpace, spaceKey, updateSpace, useAccounts, type Space } from '../../shared/bridge/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { hrefFor, navigate } from '../../shared/routing/index.ts'
import { AccessesSection, SpaceRightsSection } from '../../shared/spaces/index.ts'
import { ArrowLeftIcon, CopyField, EmptyState, ErrorState, LoadingState, PageHeader, Section } from '../../shared/ui/index.ts'

export function SpacePage({ id }: { id: string }) {
  const space = useQuery({ queryKey: spaceKey(id), queryFn: () => getSpace(id) })
  const accounts = useAccounts()
  usePageTitle(space.data?.name ?? AREA.spaces)

  const back = (
    <a className="back-link" href={hrefFor('spaces')}>
      <ArrowLeftIcon />
      {AREA.spaces}
    </a>
  )

  if (space.status === 'pending' || accounts.status === 'pending') return <LoadingState />
  if (space.status === 'error' && isNotFound(space.error)) {
    return <EmptyState title={t({ defaultMessage: 'This space doesn’t exist' })} description={t({ defaultMessage: 'The space may have been deleted.' })} action={back} />
  }
  if (space.status === 'error') return <ErrorState message={errorMessage(space.error)} onRetry={() => space.refetch()} />
  if (accounts.status === 'error') return <ErrorState message={errorMessage(accounts.error)} onRetry={() => accounts.refetch()} />
  return <SpaceView space={space.data} accounts={accounts.data} back={back} />
}

function SpaceView({ space, accounts, back }: { space: Space; accounts: Parameters<typeof SpaceRightsSection>[0]['accounts']; back: React.ReactNode }) {
  const remove = useMutation({ mutationFn: () => deleteSpace(space.id), meta: { errorToast: true } })

  async function removeSpace() {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete the space {name}?' }, { name: space.name }),
      description: t({ defaultMessage: 'Its address stops working and its connected programs and access keys are deleted. The accounts themselves stay.' }),
      confirmLabel: t({ defaultMessage: 'Delete space' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes || !(await wentThrough(remove.mutateAsync()))) return
    toast.success(t({ defaultMessage: 'The space {name} was deleted.' }, { name: space.name }))
    navigate('spaces')
  }

  return (
    <>
      <PageHeader
        back={back}
        title={space.name}
        description={
          space.kind === 'all'
            ? t({ defaultMessage: 'Every account you add is offered to this space, read only at first.' })
            : t({ defaultMessage: 'AI programs connected to this space can use the accounts below, as far as you allow.' })
        }
      />
      <Section title={t({ defaultMessage: 'Address for AI programs' })} description={t({ defaultMessage: 'Add this address to your AI program. It asks you to sign in, or uses an access key.' })}>
        <CopyField value={space.url} what={t({ defaultMessage: 'address for AI programs' })} />
      </Section>
      <SpaceRightsSection
        space={space}
        accounts={accounts}
        title={t({ defaultMessage: 'Accounts and rights' })}
        description={t({ defaultMessage: 'Programs can always read. Choose what else they may do, per account.' })}
      />
      <AccessesSection space={space} />
      <NameSection space={space} />
      {space.kind === 'custom' ? (
        <Section tone="danger" title={t({ defaultMessage: 'Delete space' })} description={t({ defaultMessage: 'The address stops working for every connected program. The accounts stay.' })}>
          <div>
            <Button data-variant="destructive" onClick={removeSpace}>
              {t({ defaultMessage: 'Delete space' })}
            </Button>
          </div>
        </Section>
      ) : null}
    </>
  )
}

// The name and the address part of the space, changed in place.
function NameSection({ space }: { space: Space }) {
  const [name, setName] = useState(space.name)
  const [slug, setSlug] = useState(space.slug)
  const [errors, setErrors] = useState<{ name?: string; slug?: string; form?: string }>({})
  const save = useMutation({ mutationFn: (input: { name: string; slug: string }) => updateSpace(space.id, input) })
  const dirty = name.trim() !== space.name || slug.trim() !== space.slug

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!name.trim()) {
      setErrors({ name: t({ defaultMessage: 'Give the space a name.' }) })
      return
    }
    try {
      await save.mutateAsync({ name: name.trim(), slug: slug.trim() })
      setErrors({})
      toast.success(t({ defaultMessage: 'Saved.' }))
    } catch (caught) {
      if (caught instanceof ApiError && caught.code.startsWith('slug_')) setErrors({ slug: errorMessage(caught) })
      else setErrors({ form: errorMessage(caught) })
    }
  }

  return (
    <Section title={t({ defaultMessage: 'Name and address' })}>
      <form className="form" onSubmit={submit} noValidate>
        <Field name="name" invalid={errors.name ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Name' })}</FieldLabel>
          <Input value={name} autoComplete="off" onValueChange={setName} />
          {errors.name ? <FieldError match>{errors.name}</FieldError> : null}
        </Field>
        <Field name="slug" invalid={errors.slug ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Address part' })}</FieldLabel>
          <Input value={slug} autoComplete="off" autoCapitalize="none" spellCheck={false} onValueChange={setSlug} />
          <FieldDescription>
            {t({ defaultMessage: 'The end of the address for AI programs. Changing it means adding the new address to every connected program.' })}
          </FieldDescription>
          {errors.slug ? <FieldError match>{errors.slug}</FieldError> : null}
        </Field>
        {errors.form ? (
          <p className="form-error" role="alert">
            {errors.form}
          </p>
        ) : null}
        <div className="form-actions">
          <Button type="submit" disabled={!dirty || save.isPending}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save name and address' })}
          </Button>
        </div>
      </form>
    </Section>
  )
}

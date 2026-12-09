import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { ApiError, errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { createSpace, useAccounts } from '../../shared/bridge/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation } from '../../shared/query/index.ts'
import { hrefFor, navigate } from '../../shared/routing/index.ts'
import { readOnlyRights, slugify } from '../../shared/spaces/index.ts'
import { ArrowLeftIcon, CheckboxChoice, ErrorState, LoadingState, PageHeader, Section } from '../../shared/ui/index.ts'

type Errors = { name?: string; slug?: string; form?: string }

export function NewSpacePage() {
  const accounts = useAccounts()
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [slugTouched, setSlugTouched] = useState(false)
  const [chosen, setChosen] = useState<string[]>([])
  const [errors, setErrors] = useState<Errors>({})
  const create = useMutation({ mutationFn: createSpace })
  usePageTitle(ADD.space)
  const shownSlug = slugTouched ? slug : slugify(name)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!name.trim()) {
      setErrors({ name: t({ defaultMessage: 'Give the space a name.' }) })
      return
    }
    const rows = (accounts.data ?? []).filter((account) => chosen.includes(account.id)).map(readOnlyRights)
    try {
      const space = await create.mutateAsync({ name: name.trim(), slug: shownSlug.trim() || undefined, accounts: rows })
      toast.success(t({ defaultMessage: 'The space {name} was created. Choose what programs may do with its accounts.' }, { name: space.name }))
      navigate('spaces', space.id)
    } catch (caught) {
      if (caught instanceof ApiError && caught.code.startsWith('slug_')) setErrors({ slug: errorMessage(caught) })
      else if (caught instanceof ApiError && caught.code === 'space_name_needed') setErrors({ name: errorMessage(caught) })
      else setErrors({ form: errorMessage(caught) })
    }
  }

  return (
    <>
      <PageHeader
        back={
          <a className="back-link" href={hrefFor('spaces')}>
            <ArrowLeftIcon />
            {AREA.spaces}
          </a>
        }
        title={ADD.space}
        description={t({ defaultMessage: 'A space groups accounts for AI programs. They get their own address and only see these accounts.' })}
      />
      <form className="form" onSubmit={submit} noValidate>
        <Section title={t({ defaultMessage: 'Name and address' })}>
          <div className="form">
            <Field name="name" invalid={errors.name ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Name' })}</FieldLabel>
              <Input
                value={name}
                autoComplete="off"
                autoFocus
                placeholder={t({ defaultMessage: 'Work' })}
                onValueChange={(value) => {
                  setName(value)
                  setErrors({})
                }}
              />
              {errors.name ? <FieldError match>{errors.name}</FieldError> : null}
            </Field>
            <Field name="slug" invalid={errors.slug ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address part' })}</FieldLabel>
              <Input
                value={shownSlug}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                onValueChange={(value) => {
                  setSlug(value)
                  setSlugTouched(true)
                  setErrors({})
                }}
              />
              <FieldDescription>{t({ defaultMessage: 'The end of the space’s address for AI programs: lower-case letters, digits and dashes.' })}</FieldDescription>
              {errors.slug ? <FieldError match>{errors.slug}</FieldError> : null}
            </Field>
          </div>
        </Section>
        <Section
          title={AREA.accounts}
          description={t({ defaultMessage: 'Programs may only read these accounts at first. You choose more rights on the space’s page.' })}
        >
          {accounts.status === 'pending' ? <LoadingState /> : null}
          {accounts.status === 'error' ? <ErrorState message={errorMessage(accounts.error)} onRetry={() => accounts.refetch()} /> : null}
          {accounts.status === 'success' && accounts.data.length === 0 ? (
            <p className="muted">
              {t({ defaultMessage: 'You have no accounts yet. You can add them to the space later.' })} <a href={hrefFor('accounts', 'new')}>{ADD.account}</a>
            </p>
          ) : null}
          {accounts.status === 'success' && accounts.data.length > 0 ? (
            <div className="form">
              {accounts.data.map((account) => (
                <CheckboxChoice
                  key={account.id}
                  label={account.name}
                  description={account.name !== account.address ? account.address : undefined}
                  checked={chosen.includes(account.id)}
                  onCheckedChange={(on) => setChosen((current) => (on ? [...current, account.id] : current.filter((id) => id !== account.id)))}
                />
              ))}
            </div>
          ) : null}
        </Section>
        {errors.form ? (
          <p className="form-error" role="alert">
            {errors.form}
          </p>
        ) : null}
        <div className="form-actions">
          <Button render={<a href={hrefFor('spaces')} />}>{t({ defaultMessage: 'Cancel' })}</Button>
          <Button type="submit" data-variant="solid" disabled={create.isPending}>
            {create.isPending ? t({ defaultMessage: 'Creating…' }) : ADD.space}
          </Button>
        </div>
      </form>
    </>
  )
}

import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { DialogClose } from '@ui-sdk/react/dialog'
import { Field, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { createUser, deleteUser, listUsers, usersKey, type User } from '../../shared/bridge/index.ts'
import { formatDate } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { PASSWORD_MIN, useSession, validateEmail, validatePassword } from '../../shared/session/index.ts'
import { CheckboxChoice, ErrorState, FormDialog, LoadingState, PageHeader, PasswordField, Section, StatusBadge } from '../../shared/ui/index.ts'

type NewUser = { email: string; password: string; admin: boolean }

export function PeoplePage() {
  const { me } = useSession()
  const users = useQuery({ queryKey: usersKey, queryFn: listUsers })
  const [adding, setAdding] = useState(false)
  const create = useMutation({ mutationFn: createUser })
  const remove = useMutation({ mutationFn: deleteUser, meta: { errorToast: true } })
  usePageTitle(AREA.people)

  async function add(input: NewUser) {
    await create.mutateAsync(input)
    create.reset()
    setAdding(false)
    toast.success(t({ defaultMessage: '{email} can sign in now. Tell them their start password.' }, { email: input.email }))
  }

  async function removeOne(user: User) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete {email}?' }, { email: user.email }),
      description: t({ defaultMessage: 'Their accounts, spaces and connected programs in OwnBridge are deleted too. Their mail stays with their providers.' }),
      confirmLabel: t({ defaultMessage: 'Delete person' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes || !(await wentThrough(remove.mutateAsync(user.id)))) return
    toast.success(t({ defaultMessage: '{email} was deleted.' }, { email: user.email }))
  }

  return (
    <>
      <PageHeader
        title={AREA.people}
        description={t({ defaultMessage: 'Everyone who can sign in to OwnBridge. Each person sees only their own accounts and spaces.' })}
        actions={
          <Button data-variant="solid" onClick={() => setAdding(true)}>
            {ADD.person}
          </Button>
        }
      />
      {users.status === 'pending' ? <LoadingState /> : null}
      {users.status === 'error' ? <ErrorState title={t({ defaultMessage: 'Couldn’t load the people' })} message={errorMessage(users.error)} onRetry={() => users.refetch()} /> : null}
      {users.status === 'success' ? (
        <Section title={t({ defaultMessage: 'Who can sign in' })}>
          <ul className="record-list" aria-label={AREA.people}>
            {users.data.map((user) => {
              const self = user.id === me.id
              return (
                <li className="record-row" key={user.id}>
                  <div className="record-main">
                    <h3 className="record-title record-email">
                      {user.email} {self ? <StatusBadge tone="neutral">{t({ defaultMessage: 'You' })}</StatusBadge> : null}
                    </h3>
                    <ul className="record-facts">
                      <li>{user.admin ? t({ defaultMessage: 'Admin: also manages people' }) : t({ defaultMessage: 'Manages their own accounts' })}</li>
                      {user.created_at ? <li>{t({ defaultMessage: 'Since {when}' }, { when: formatDate(user.created_at) })}</li> : null}
                    </ul>
                  </div>
                  {self ? null : (
                    <div className="record-actions">
                      <Button data-variant="destructive" onClick={() => removeOne(user)}>
                        {t({ defaultMessage: 'Delete', description: 'Deletes a person' })}
                        <span className="visually-hidden"> {user.email}</span>
                      </Button>
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        </Section>
      ) : null}
      <FormDialog
        open={adding}
        onOpenChange={setAdding}
        title={ADD.person}
        description={t({ defaultMessage: 'They sign in with this address and the start password, and can change it afterwards.' })}
      >
        <AddPersonForm onSubmit={add} />
      </FormDialog>
    </>
  )
}

function AddPersonForm({ onSubmit }: { onSubmit: (input: NewUser) => Promise<void> }) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [admin, setAdmin] = useState(false)
  const [errors, setErrors] = useState<{ email?: string; password?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next = { email: validateEmail(email) ?? undefined, password: validatePassword(password) ?? undefined }
    if (next.email || next.password) {
      setErrors(next)
      return
    }
    setBusy(true)
    try {
      await onSubmit({ email: email.trim(), password, admin })
    } catch (caught) {
      setErrors({ form: errorMessage(caught) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="email" invalid={errors.email ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
        <Input type="email" value={email} autoComplete="off" autoCapitalize="none" spellCheck={false} autoFocus onValueChange={(value) => { setEmail(value); setErrors({}) }} />
        {errors.email ? <FieldError match>{errors.email}</FieldError> : null}
      </Field>
      <PasswordField
        name="password"
        label={t({ defaultMessage: 'Start password' })}
        autoComplete="new-password"
        value={password}
        description={t({ defaultMessage: 'At least {count} characters.' }, { count: PASSWORD_MIN })}
        error={errors.password}
        onValueChange={(value) => {
          setPassword(value)
          setErrors({})
        }}
      />
      <CheckboxChoice label={t({ defaultMessage: 'Admin' })} description={t({ defaultMessage: 'May also add and delete people.' })} checked={admin} onCheckedChange={setAdmin} />
      {errors.form ? (
        <p className="form-error" role="alert">
          {errors.form}
        </p>
      ) : null}
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Adding…' }) : ADD.person}
        </Button>
      </div>
    </form>
  )
}

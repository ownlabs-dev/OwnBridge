import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { DialogClose } from '@ui-sdk/react/dialog'
import { Field, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { createUser, deleteUser, listUsers, updateUser, usersKey, type User, type UserUpdate } from '../../shared/bridge/index.ts'
import { formatDate } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'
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
  const [editing, setEditing] = useState<User | null>(null)
  const change = useMutation({ mutationFn: (input: { id: string; changes: UserUpdate }) => updateUser(input.id, input.changes) })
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

  async function saveChanges(user: User, changes: UserUpdate) {
    if (Object.keys(changes).length === 0) {
      setEditing(null)
      return
    }
    await change.mutateAsync({ id: user.id, changes })
    change.reset()
    setEditing(null)
    toast.success(t({ defaultMessage: 'The changes for {email} were saved.' }, { email: user.email }))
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
                      <li>{limitsText(user)}</li>
                      {user.created_at ? <li>{t({ defaultMessage: 'Since {when}' }, { when: formatDate(user.created_at) })}</li> : null}
                    </ul>
                  </div>
                  <div className="record-actions">
                    <Button onClick={() => setEditing(user)}>
                      {t({ defaultMessage: 'Change', description: 'Opens the role and limits of a person' })}
                      <span className="visually-hidden"> {user.email}</span>
                    </Button>
                    {self ? null : (
                      <Button data-variant="destructive" onClick={() => removeOne(user)}>
                        {t({ defaultMessage: 'Delete', description: 'Deletes a person' })}
                        <span className="visually-hidden"> {user.email}</span>
                      </Button>
                    )}
                  </div>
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
      <FormDialog
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        title={editing ? t({ defaultMessage: 'Change {email}' }, { email: editing.email }) : ''}
        description={t({ defaultMessage: 'On a server several people share, limits keep one person from using it all up.' })}
      >
        {editing ? <EditPersonForm user={editing} self={editing.id === me.id} onSubmit={(changes) => saveChanges(editing, changes)} /> : null}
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

type Limit = 'max_accounts' | 'max_spaces' | 'max_accesses'
const LIMITS: Limit[] = ['max_accounts', 'max_spaces', 'max_accesses']
// The largest limit the server takes.
const LIMIT_MAX = 1_000_000

function limitLabel(limit: Limit): string {
  switch (limit) {
    case 'max_accounts':
      return t({ defaultMessage: 'Accounts at most' })
    case 'max_spaces':
      return t({ defaultMessage: 'Spaces at most' })
    case 'max_accesses':
      return t({ defaultMessage: 'Connected programs and access keys at most' })
  }
}

// A person's limits in a few words; 0 means no limit.
function limitsText(user: User): string {
  if (!user.max_accounts && !user.max_spaces && !user.max_accesses) return t({ defaultMessage: 'No limits' })
  const parts: string[] = []
  if (user.max_accounts) parts.push(t({ defaultMessage: '{count, plural, one {# account} other {# accounts}}' }, { count: user.max_accounts }))
  if (user.max_spaces) parts.push(t({ defaultMessage: '{count, plural, one {# space} other {# spaces}}' }, { count: user.max_spaces }))
  if (user.max_accesses) parts.push(t({ defaultMessage: '{count, plural, one {# program or key} other {# programs or keys}}' }, { count: user.max_accesses }))
  return t({ defaultMessage: 'At most {limits}' }, { limits: currentIntl().formatList(parts) })
}

function EditPersonForm({ user, self, onSubmit }: { user: User; self: boolean; onSubmit: (changes: UserUpdate) => Promise<void> }) {
  const [admin, setAdmin] = useState(user.admin)
  const [limits, setLimits] = useState<Record<Limit, string>>({
    max_accounts: user.max_accounts ? String(user.max_accounts) : '',
    max_spaces: user.max_spaces ? String(user.max_spaces) : '',
    max_accesses: user.max_accesses ? String(user.max_accesses) : '',
  })
  const [errors, setErrors] = useState<Partial<Record<Limit | 'form', string>>>({})
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next: Partial<Record<Limit, string>> = {}
    const changes: UserUpdate = {}
    for (const limit of LIMITS) {
      const value = limits[limit].trim()
      const n = value === '' ? 0 : Number(value)
      if (!/^\d*$/.test(value) || n > LIMIT_MAX) next[limit] = t({ defaultMessage: 'Enter a whole number up to {max, number}, or leave it empty for no limit.' }, { max: LIMIT_MAX })
      else if (n !== user[limit]) changes[limit] = n
    }
    if (Object.keys(next).length > 0) {
      setErrors(next)
      return
    }
    if (!self && admin !== user.admin) changes.admin = admin
    setBusy(true)
    try {
      await onSubmit(changes)
    } catch (caught) {
      setErrors({ form: errorMessage(caught) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <CheckboxChoice
        label={t({ defaultMessage: 'Admin' })}
        description={self ? t({ defaultMessage: 'You can’t change your own role. Ask another admin.' }) : t({ defaultMessage: 'May also add and delete people.' })}
        checked={admin}
        disabled={self}
        onCheckedChange={setAdmin}
      />
      {LIMITS.map((limit) => (
        <Field key={limit} name={limit} invalid={errors[limit] ? true : undefined}>
          <FieldLabel>{limitLabel(limit)}</FieldLabel>
          <Input
            value={limits[limit]}
            inputMode="numeric"
            autoComplete="off"
            placeholder={t({ defaultMessage: 'No limit' })}
            onValueChange={(value) => {
              setLimits({ ...limits, [limit]: value })
              setErrors({})
            }}
          />
          {errors[limit] ? <FieldError match>{errors[limit]}</FieldError> : null}
        </Field>
      ))}
      <p className="muted">{t({ defaultMessage: 'Empty means no limit. What the person has already stays; only adding more is refused.' })}</p>
      {errors.form ? (
        <p className="form-error" role="alert">
          {errors.form}
        </p>
      ) : null}
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save changes' })}
        </Button>
      </div>
    </form>
  )
}

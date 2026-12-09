import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { errorMessage, isNotFound } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import {
  accountKey,
  deleteAccount,
  getAccount,
  getSpace,
  spaceKey,
  testAccount,
  updateAccount,
  useAccounts,
  type Account,
  type AccountInput,
  type Identity,
  type Pins,
  type SentCopy,
  type TestResults,
} from '../../shared/bridge/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { hrefFor, navigate } from '../../shared/routing/index.ts'
import { AccessesSection, SpaceRightsSection } from '../../shared/spaces/index.ts'
import {
  ArrowLeftIcon,
  CopyField,
  EmptyState,
  ErrorState,
  LoadingState,
  PageHeader,
  PasswordField,
  Section,
  StatusBadge,
  TypeToConfirmDialog,
} from '../../shared/ui/index.ts'
import { formOf, SIEVE_PORT, toInput, validate, type AccountForm, type FormErrors } from './accountForm.ts'
import { CapabilitiesList } from './CapabilitiesList.tsx'
import { ServerFields } from './ServerFields.tsx'
import { TestResultsList } from './TestResultsList.tsx'
import { accountProblem, accountState } from './words.ts'

export function AccountPage({ id }: { id: string }) {
  const account = useQuery({ queryKey: accountKey(id), queryFn: () => getAccount(id) })
  usePageTitle(account.data?.name ?? AREA.accounts)
  const back = (
    <a className="back-link" href={hrefFor('accounts')}>
      <ArrowLeftIcon />
      {AREA.accounts}
    </a>
  )
  if (account.status === 'pending') return <LoadingState />
  if (account.status === 'error' && isNotFound(account.error)) {
    return <EmptyState title={t({ defaultMessage: 'This account doesn’t exist' })} description={t({ defaultMessage: 'The account may have been deleted.' })} action={back} />
  }
  if (account.status === 'error') return <ErrorState message={errorMessage(account.error)} onRetry={() => account.refetch()} />
  return <AccountView account={account.data} back={back} />
}

function AccountView({ account, back }: { account: Account; back: React.ReactNode }) {
  const [results, setResults] = useState<TestResults | null>(null)
  const [deleting, setDeleting] = useState(false)
  const test = useMutation({ mutationFn: () => testAccount({ id: account.id }), meta: { errorToast: true } })
  const trust = useMutation({ mutationFn: (pins: Partial<Pins>) => updateAccount(account.id, { pins }), meta: { errorToast: true } })
  const remove = useMutation({ mutationFn: () => deleteAccount(account.id), meta: { errorToast: true } })
  const state = accountState(account)
  const problem = accountProblem(account)

  async function runTest() {
    try {
      setResults(await test.mutateAsync())
    } catch {
      // The toast says what went wrong.
    }
  }

  async function trustCertificate(pin: keyof Pins, fingerprint: string) {
    if (!fingerprint) return
    if (await wentThrough(trust.mutateAsync({ [pin]: fingerprint }))) {
      toast.success(t({ defaultMessage: 'The certificate is trusted now. Testing again…' }))
      await runTest()
    }
  }

  async function removeAccount(): Promise<boolean> {
    if (!(await wentThrough(remove.mutateAsync()))) return false
    toast.success(t({ defaultMessage: '{name} was deleted.' }, { name: account.name }))
    navigate('accounts')
    return true
  }

  const hosts = {
    imap: `${account.imap.host}:${account.imap.port}`,
    smtp: `${account.smtp.host}:${account.smtp.port}`,
    caldav: account.dav.calendar_url,
    carddav: account.dav.contacts_url,
    jmap: account.jmap?.url ?? '',
    sieve: `${account.sieve?.host || account.imap.host}:${account.sieve?.port || SIEVE_PORT}`,
  }

  return (
    <>
      <PageHeader
        back={back}
        title={account.name}
        description={account.name !== account.address ? account.address : undefined}
        meta={
          <>
            <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
            {account.checked_at ? <span className="muted">{t({ defaultMessage: 'Tested {when}' }, { when: formatDateTime(account.checked_at) })}</span> : null}
          </>
        }
        actions={
          <Button disabled={test.isPending} onClick={runTest}>
            {test.isPending ? t({ defaultMessage: 'Testing…' }) : t({ defaultMessage: 'Test again' })}
          </Button>
        }
      />
      {problem && !results ? (
        <p className="notice" data-tone="warning">
          {problem}
        </p>
      ) : null}
      {results ? (
        <Section title={t({ defaultMessage: 'Connection test' })}>
          <TestResultsList results={results} hosts={hosts} pins={{}} protocol={account.protocol} onTrust={trustCertificate} />
        </Section>
      ) : null}
      <Section
        title={t({ defaultMessage: 'What the mail server offers' })}
        description={
          account.checked_at
            ? t({ defaultMessage: 'Besides mail, as the last connection test found it. AI programs can use what is available, within the rights of their space.' })
            : t({ defaultMessage: 'Test the connection to find out what the mail server offers besides mail.' })
        }
      >
        <CapabilitiesList capabilities={results?.capabilities ?? account.capabilities} />
      </Section>
      <SettingsSection account={account} />
      <IdentitiesSection account={account} />
      <SentCopySection account={account} />
      <AccountSpace account={account} />
      <Section tone="danger" title={t({ defaultMessage: 'Delete account' })} description={t({ defaultMessage: 'OwnBridge forgets the account, its passwords and its own address for AI programs. Your mail stays on your provider’s server.' })}>
        <div>
          <Button data-variant="destructive" onClick={() => setDeleting(true)}>
            {t({ defaultMessage: 'Delete account' })}
          </Button>
        </div>
      </Section>
      <TypeToConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t({ defaultMessage: 'Delete {name}?' }, { name: account.name })}
        description={t({ defaultMessage: 'Programs lose access to it in every space at once. The mail on your provider’s server is not touched.' })}
        name={account.name}
        confirmLabel={t({ defaultMessage: 'Delete account' })}
        onConfirm={removeAccount}
      />
    </>
  )
}

// A stored password: shown as set, with a way to type a new one.
function StoredPassword({ value, onValueChange }: { value: string; onValueChange: (value: string) => void }) {
  const [changing, setChanging] = useState(false)
  if (!changing) {
    return (
      <Field name="password-set">
        <FieldLabel>{t({ defaultMessage: 'Password' })}</FieldLabel>
        <div className="password-set">
          <span>{t({ defaultMessage: 'Set' , description: 'A password is stored' })}</span>
          <Button onClick={() => setChanging(true)}>{t({ defaultMessage: 'Change', description: 'Opens a field for a new password' })}</Button>
        </div>
      </Field>
    )
  }
  return (
    <PasswordField
      name="password"
      label={t({ defaultMessage: 'New password' })}
      autoComplete="new-password"
      value={value}
      autoFocus
      description={t({ defaultMessage: 'Leave this empty to keep the stored password.' })}
      onValueChange={onValueChange}
    />
  )
}

function SettingsSection({ account }: { account: Account }) {
  const [form, setForm] = useState<AccountForm>(() => formOf(account))
  const [errors, setErrors] = useState<FormErrors>({})
  const [failure, setFailure] = useState<string | null>(null)
  const [version, setVersion] = useState(0)
  const save = useMutation({ mutationFn: (input: Partial<AccountInput>) => updateAccount(account.id, input) })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next = validate(form, false)
    setErrors(next)
    if (Object.keys(next).length > 0) return
    setFailure(null)
    const { pins: _pins, ...input } = toInput(form)
    void _pins
    try {
      await save.mutateAsync(input)
      setForm({ ...form, password: '', smtpPassword: '', davPassword: '', jmapPassword: '' })
      setVersion((v) => v + 1)
      toast.success(t({ defaultMessage: 'Saved. Test the connection to check the new settings.' }))
    } catch (caught) {
      setFailure(errorMessage(caught))
    }
  }

  return (
    <Section title={t({ defaultMessage: 'Name and servers' })}>
      <form className="form" onSubmit={submit} noValidate>
        <Field name="name">
          <FieldLabel>{t({ defaultMessage: 'Name of the account' })}</FieldLabel>
          <Input value={form.name} autoComplete="off" onValueChange={(name) => setForm({ ...form, name })} />
        </Field>
        <Field name="address" invalid={errors.address ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
          <Input type="email" value={form.address} autoComplete="off" autoCapitalize="none" spellCheck={false} onValueChange={(address) => setForm({ ...form, address })} />
          {errors.address ? <FieldError match>{t({ defaultMessage: 'Enter a valid e-mail address, like name@example.com.' })}</FieldError> : null}
        </Field>
        <Field name="display-name">
          <FieldLabel>{t({ defaultMessage: 'Your name as sender' })}</FieldLabel>
          <Input value={form.display_name} autoComplete="off" onValueChange={(display_name) => setForm({ ...form, display_name })} />
        </Field>
        <StoredPassword key={version} value={form.password} onValueChange={(password) => setForm({ ...form, password })} />
        <ServerFields form={form} errors={errors} onChange={setForm} stored={{ smtp: account.has.smtp, dav: account.has.dav, jmap: account.has.jmap }} />
        {failure ? (
          <p className="form-error" role="alert">
            {failure}
          </p>
        ) : null}
        <div className="form-actions">
          <Button type="submit" data-variant="solid" disabled={save.isPending}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save settings' })}
          </Button>
        </div>
      </form>
    </Section>
  )
}

function IdentitiesSection({ account }: { account: Account }) {
  const [address, setAddress] = useState('')
  const [name, setName] = useState('')
  const [error, setError] = useState<string | null>(null)
  const save = useMutation({ mutationFn: (identities: Identity[]) => updateAccount(account.id, { identities }), meta: { errorToast: true } })

  async function add(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const value = address.trim().toLowerCase()
    if (!/^[^\s@]+@[^\s@]+\.[^\s@.]+$/.test(value)) {
      setError(t({ defaultMessage: 'Enter a valid e-mail address, like name@example.com.' }))
      return
    }
    if (value === account.address.toLowerCase() || account.identities.some((identity) => identity.address.toLowerCase() === value)) {
      setError(t({ defaultMessage: 'That address is on the list already.' }))
      return
    }
    if (await wentThrough(save.mutateAsync([...account.identities, { address: value, display_name: name.trim() }]))) {
      setAddress('')
      setName('')
      setError(null)
    }
  }

  async function remove(identity: Identity) {
    await wentThrough(save.mutateAsync(account.identities.filter((existing) => existing.address !== identity.address)))
  }

  return (
    <Section
      title={t({ defaultMessage: 'Sender addresses' })}
      description={t({ defaultMessage: 'Further addresses this account may send from, like aliases your provider set up. Programs can choose them as sender.' })}
    >
      <ul className="record-list" aria-label={t({ defaultMessage: 'Sender addresses' })}>
        <li className="record-row">
          <div className="record-main">
            <h3 className="record-title record-email">{account.address}</h3>
            <ul className="record-facts">
              <li>{t({ defaultMessage: 'Main address' })}</li>
              {account.display_name ? <li>{account.display_name}</li> : null}
            </ul>
          </div>
        </li>
        {account.identities.map((identity) => (
          <li className="record-row" key={identity.address}>
            <div className="record-main">
              <h3 className="record-title record-email">{identity.address}</h3>
              {identity.display_name ? (
                <ul className="record-facts">
                  <li>{identity.display_name}</li>
                </ul>
              ) : null}
            </div>
            <div className="record-actions">
              <Button data-variant="ghost" disabled={save.isPending} onClick={() => remove(identity)}>
                {t({ defaultMessage: 'Remove', description: 'Removes a sender address from the list' })}
                <span className="visually-hidden"> {identity.address}</span>
              </Button>
            </div>
          </li>
        ))}
      </ul>
      <form className="identity-add" onSubmit={add} noValidate>
        <Field name="identity-address" invalid={error ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Address' })}</FieldLabel>
          <Input
            type="email"
            value={address}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            onValueChange={(value) => {
              setAddress(value)
              setError(null)
            }}
          />
          {error ? <FieldError match>{error}</FieldError> : null}
        </Field>
        <Field name="identity-name">
          <FieldLabel>{t({ defaultMessage: 'Sender name' })}</FieldLabel>
          <Input value={name} autoComplete="off" onValueChange={setName} />
          <FieldDescription>{t({ defaultMessage: 'Optional.' })}</FieldDescription>
        </Field>
        <Button type="submit" disabled={save.isPending}>
          {t({ defaultMessage: 'Add address' })}
        </Button>
      </form>
    </Section>
  )
}

function sentCopyText(value: SentCopy): { label: string; description: string } {
  switch (value) {
    case 'auto':
      return {
        label: t({ defaultMessage: 'Automatically' }),
        description: t({ defaultMessage: 'OwnBridge keeps a copy unless your provider does so by itself (like Gmail does).' }),
      }
    case 'on':
      return { label: t({ defaultMessage: 'Always' }), description: t({ defaultMessage: 'Puts every sent message into the sent folder.' }) }
    case 'off':
      return { label: t({ defaultMessage: 'Never' }), description: t({ defaultMessage: 'For providers that keep a copy themselves; otherwise sent mail can’t be found later.' }) }
  }
}

function SentCopySection({ account }: { account: Account }) {
  const save = useMutation({ mutationFn: (sent_copy: SentCopy) => updateAccount(account.id, { sent_copy }), meta: { errorToast: true } })
  return (
    <Section title={t({ defaultMessage: 'Keep a copy of sent mail' })} description={t({ defaultMessage: 'Whether messages sent by programs are also put into the account’s sent folder.' })}>
      <RadioGroup
        value={account.sent_copy}
        disabled={save.isPending}
        aria-label={t({ defaultMessage: 'Keep a copy of sent mail' })}
        onValueChange={(value) => {
          if (value === 'auto' || value === 'on' || value === 'off') void wentThrough(save.mutateAsync(value))
        }}
      >
        {(['auto', 'on', 'off'] as const).map((value) => {
          const text = sentCopyText(value)
          return (
            <Field key={value}>
              <Radio value={value}>
                <RadioIndicator />
              </Radio>
              <div className="choice-text">
                <FieldLabel>{text.label}</FieldLabel>
                <FieldDescription>{text.description}</FieldDescription>
              </div>
            </Field>
          )
        })}
      </RadioGroup>
    </Section>
  )
}

// The account's own space: its address for AI programs, the rights there and the programs connected to it.
function AccountSpace({ account }: { account: Account }) {
  const id = account.space_id
  const own = useQuery({ queryKey: spaceKey(id), queryFn: () => getSpace(id), enabled: id !== '' })
  const accounts = useAccounts()
  if (!id) return null
  if (own.status === 'pending' || accounts.status === 'pending') return <LoadingState />
  if (own.status === 'error') return <ErrorState message={errorMessage(own.error)} onRetry={() => own.refetch()} />
  if (accounts.status === 'error') return <ErrorState message={errorMessage(accounts.error)} onRetry={() => accounts.refetch()} />
  const space = own.data
  return (
    <>
      <Section
        title={t({ defaultMessage: 'Its own address for AI programs' })}
        description={t({ defaultMessage: 'Programs connected here see only this account. Add this address to the program; it asks you to sign in, or uses an access key.' })}
      >
        <CopyField value={space.url} what={t({ defaultMessage: 'address for AI programs' })} />
      </Section>
      <SpaceRightsSection
        space={space}
        accounts={accounts.data}
        title={t({ defaultMessage: 'Rights at this address' })}
        description={t({ defaultMessage: 'Programs can always read. Choose what else they may do here.' })}
      />
      <AccessesSection space={space} />
    </>
  )
}

import { Button } from '@ui-sdk/react/button'
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from '@ui-sdk/react/collapsible'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useState, type FormEvent } from 'react'
import { ApiError, errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { createAccount, detectSettings, testAccount, useSpaces, type Space, type TestResults } from '../../shared/bridge/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation } from '../../shared/query/index.ts'
import { hrefFor, navigate } from '../../shared/routing/index.ts'
import { ArrowLeftIcon, CheckboxChoice, ChevronDownIcon, ErrorState, LoadingState, PageHeader, PasswordField, Section } from '../../shared/ui/index.ts'
import { emptyForm, SIEVE_PORT, testPassed, toInput, tokenNeeded, validate, withDetected, type AccountForm, type FormErrors } from './accountForm.ts'
import { CapabilitiesList } from './CapabilitiesList.tsx'
import { ServerFields, TokenField } from './ServerFields.tsx'
import { TestResultsList } from './TestResultsList.tsx'

type Step = 1 | 2 | 3

// Adding an account in three steps: the address and password (the servers are looked up), the connection test,
// and the spaces the account goes into.
export function AddAccountPage() {
  const [step, setStep] = useState<Step>(1)
  const [form, setForm] = useState<AccountForm>(emptyForm)
  const [found, setFound] = useState<boolean | null>(null)
  const [results, setResults] = useState<TestResults | null>(null)
  usePageTitle(ADD.account)

  const steps = [t({ defaultMessage: 'Address and password' }), t({ defaultMessage: 'Connection' }), t({ defaultMessage: 'Spaces' })]

  return (
    <>
      <PageHeader
        back={
          <a className="back-link" href={hrefFor('accounts')}>
            <ArrowLeftIcon />
            {AREA.accounts}
          </a>
        }
        title={ADD.account}
        description={t({ defaultMessage: 'Connect a mail account you already have, so AI programs can work with it through OwnBridge.' })}
      />
      <ol className="steps" aria-label={t({ defaultMessage: 'Steps' })}>
        {steps.map((label, index) => (
          <li key={label} aria-current={index + 1 === step ? 'step' : undefined}>
            {label}
          </li>
        ))}
      </ol>
      {step === 1 ? (
        <AddressStep
          form={form}
          onChange={setForm}
          onDone={(next, detected) => {
            setForm(next)
            setFound(detected)
            setResults(null)
            setStep(2)
          }}
        />
      ) : null}
      {step === 2 ? (
        <ConnectionStep
          form={form}
          found={found}
          results={results}
          onChange={(next, keepResults) => {
            setForm(next)
            if (!keepResults) setResults(null)
          }}
          onResults={setResults}
          onBack={() => setStep(1)}
          onDone={() => setStep(3)}
        />
      ) : null}
      {step === 3 ? <SpacesStep form={form} onChange={setForm} onBack={() => setStep(2)} /> : null}
    </>
  )
}

function AddressStep({ form, onChange, onDone }: { form: AccountForm; onChange: (form: AccountForm) => void; onDone: (form: AccountForm, found: boolean) => void }) {
  const [errors, setErrors] = useState<FormErrors>({})
  const detect = useMutation({ mutationFn: detectSettings })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const all = validate(form, true)
    const next: FormErrors = { address: all.address, password: all.password }
    if (next.address || next.password) {
      setErrors(next)
      return
    }
    try {
      const settings = await detect.mutateAsync(form.address.trim())
      onDone(withDetected(form, settings), Boolean(settings.source && settings.imap?.host))
    } catch (caught) {
      // Without settings found, the person enters them on the next step.
      if (caught instanceof ApiError && caught.status === 0) {
        toast.error(errorMessage(caught))
        return
      }
      onDone(form, false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Section title={t({ defaultMessage: 'Address and password' })} description={t({ defaultMessage: 'The address and password you use to sign in to this mail account.' })}>
        <div className="form">
          <Field name="address" invalid={errors.address ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
            <Input
              type="email"
              value={form.address}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus
              onValueChange={(address) => {
                onChange({ ...form, address })
                setErrors({})
              }}
            />
            {errors.address ? <FieldError match>{t({ defaultMessage: 'Enter a valid e-mail address, like name@example.com.' })}</FieldError> : null}
          </Field>
          <PasswordField
            name="password"
            label={t({ defaultMessage: 'Password' })}
            autoComplete="new-password"
            value={form.password}
            description={t({ defaultMessage: 'If your provider offers app passwords, use one made for OwnBridge.' })}
            error={errors.password ? t({ defaultMessage: 'Enter the password of the mail account.' }) : null}
            onValueChange={(password) => {
              onChange({ ...form, password })
              setErrors({})
            }}
          />
        </div>
      </Section>
      <div className="form-actions">
        <Button render={<a href={hrefFor('accounts')} />}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" disabled={detect.isPending}>
          {detect.isPending ? t({ defaultMessage: 'Looking up the settings…' }) : t({ defaultMessage: 'Continue' })}
        </Button>
      </div>
    </form>
  )
}

type ConnectionProps = {
  form: AccountForm
  found: boolean | null
  results: TestResults | null
  onChange: (form: AccountForm, keepResults?: boolean) => void
  onResults: (results: TestResults | null) => void
  onBack: () => void
  onDone: () => void
}

function ConnectionStep({ form, found, results, onChange, onResults, onBack, onDone }: ConnectionProps) {
  const [errors, setErrors] = useState<FormErrors>({})
  const [settingsOpen, setSettingsOpen] = useState(!found)
  const [failure, setFailure] = useState<string | null>(null)
  const test = useMutation({ mutationFn: testAccount })
  const passed = testPassed(results, form.protocol)

  async function runTest() {
    const next = validate(form, true)
    setErrors(next)
    // The access token is asked for above the settings; only other mistakes open them.
    if (Object.keys(next).some((key) => key !== 'jmapPassword')) {
      setSettingsOpen(true)
      return
    }
    if (next.jmapPassword) return
    setFailure(null)
    try {
      onResults(await test.mutateAsync(toInput(form)))
    } catch (caught) {
      setFailure(errorMessage(caught))
    }
  }

  const domain = form.address.split('@')[1] ?? ''
  const hosts = {
    imap: `${form.imap.host}:${form.imap.port}`,
    smtp: `${form.smtp.host}:${form.smtp.port}`,
    caldav: form.calendar_url,
    carddav: form.contacts_url,
    jmap: form.jmapUrl,
    sieve: `${form.sieveHost || form.imap.host}:${form.sievePort || SIEVE_PORT}`,
  }

  return (
    <>
      <Section
        title={t({ defaultMessage: 'Servers' })}
        description={
          found
            ? t({ defaultMessage: 'These settings were found for {domain}. Change them only if your provider says otherwise.' }, { domain })
            : t({ defaultMessage: 'No settings were found for {domain}. Enter them from your provider’s help pages.' }, { domain })
        }
      >
        <dl className="server-summary">
          <dt>{t({ defaultMessage: 'Incoming mail server' })}</dt>
          <dd>{form.imap.host ? hosts.imap : '—'}</dd>
          <dt>{t({ defaultMessage: 'Outgoing mail server' })}</dt>
          <dd>{form.smtp.host ? hosts.smtp : '—'}</dd>
          <dt>{t({ defaultMessage: 'Modern mail access' })}</dt>
          <dd>{form.protocol === 'jmap' ? t({ defaultMessage: 'Used' }) : t({ defaultMessage: 'Not used' })}</dd>
          <dt>{t({ defaultMessage: 'Calendars and contacts' })}</dt>
          <dd>{form.dav ? t({ defaultMessage: 'Used' }) : t({ defaultMessage: 'Not used' })}</dd>
        </dl>
        {found && form.protocol === 'jmap' ? (
          <p className="muted">{t({ defaultMessage: 'Your provider offers a modern mail access. OwnBridge uses it for reading, organising and sending, and the servers above as well where needed.' })}</p>
        ) : null}
        {tokenNeeded(form) ? (
          <TokenField
            form={form}
            error={errors.jmapPassword}
            autoFocus
            onChange={(next) => {
              onChange(next)
              setErrors({})
            }}
          />
        ) : null}
        <Collapsible className="server-settings" open={settingsOpen} onOpenChange={setSettingsOpen}>
          <CollapsibleTrigger>
            {t({ defaultMessage: 'Change server settings' })}
            <ChevronDownIcon />
          </CollapsibleTrigger>
          <CollapsiblePanel>
            <ServerFields
              form={form}
              errors={errors}
              tokenShown
              onChange={(next) => {
                onChange(next)
                setErrors({})
              }}
            />
          </CollapsiblePanel>
        </Collapsible>
      </Section>
      <Section title={t({ defaultMessage: 'Connection test' })} description={t({ defaultMessage: 'OwnBridge signs in to each server once to check the settings and the password. Nothing is changed.' })}>
        {failure ? (
          <p className="form-error" role="alert">
            {failure}
          </p>
        ) : null}
        {test.isPending ? <LoadingState label={t({ defaultMessage: 'Testing the connection…' })} /> : null}
        {results && !test.isPending ? (
          <>
            <TestResultsList
              results={results}
              hosts={hosts}
              pins={form.pins}
              protocol={form.protocol}
              onTrust={(pin, fingerprint) => onChange({ ...form, pins: { ...form.pins, [pin]: fingerprint } }, true)}
            />
            <h3 className="capabilities-heading">{t({ defaultMessage: 'What the mail server offers' })}</h3>
            <CapabilitiesList capabilities={results.capabilities} />
          </>
        ) : null}
        {!results && !test.isPending ? <p className="muted">{t({ defaultMessage: 'Test the connection before you continue.' })}</p> : null}
      </Section>
      <div className="form-actions">
        <Button onClick={onBack}>{t({ defaultMessage: 'Back' })}</Button>
        <Button data-variant={passed ? undefined : 'solid'} disabled={test.isPending} onClick={runTest}>
          {results ? t({ defaultMessage: 'Test again' }) : t({ defaultMessage: 'Test connection' })}
        </Button>
        <Button data-variant="solid" disabled={!passed || test.isPending} onClick={onDone}>
          {t({ defaultMessage: 'Continue' })}
        </Button>
      </div>
    </>
  )
}

// The spaces offered for a new account: "All accounts" first and chosen, then the person's own.
function offeredSpaces(spaces: Space[]): Space[] {
  return spaces.filter((space) => space.kind !== 'account').sort((a, b) => (a.kind === 'all' ? -1 : b.kind === 'all' ? 1 : a.name.localeCompare(b.name)))
}

function SpacesStep({ form, onChange, onBack }: { form: AccountForm; onChange: (form: AccountForm) => void; onBack: () => void }) {
  const spaces = useSpaces()
  const [chosen, setChosen] = useState<string[] | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const create = useMutation({ mutationFn: createAccount })
  const [checking, setChecking] = useState(false)
  const offered = offeredSpaces(spaces.data ?? [])
  const picked = chosen ?? offered.filter((space) => space.kind === 'all').map((space) => space.id)

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setFailure(null)
    try {
      const account = await create.mutateAsync({ ...toInput(form), sent_copy: 'auto', spaces: picked })
      // Tested once more as stored, so its page shows the result instead of “not tested yet”. The account is
      // saved either way; a failed test shows on its page.
      setChecking(true)
      try {
        await testAccount({ id: account.id })
      } catch {
        // Its page says how the last test went, or that there was none.
      }
      toast.success(t({ defaultMessage: '{name} was added.' }, { name: account.name }))
      navigate('accounts', account.id)
    } catch (caught) {
      setFailure(errorMessage(caught))
    }
  }

  return (
    <form className="form" onSubmit={save} noValidate>
      <Section title={t({ defaultMessage: 'Name' })}>
        <div className="form">
          <Field name="name">
            <FieldLabel>{t({ defaultMessage: 'Name of the account' })}</FieldLabel>
            <Input value={form.name} autoComplete="off" placeholder={form.address} onValueChange={(name) => onChange({ ...form, name })} />
            <FieldDescription>{t({ defaultMessage: 'Shown to you and to AI programs, like “Work” or “Family”.' })}</FieldDescription>
          </Field>
          <Field name="display-name">
            <FieldLabel>{t({ defaultMessage: 'Your name as sender' })}</FieldLabel>
            <Input value={form.display_name} autoComplete="name" onValueChange={(display_name) => onChange({ ...form, display_name })} />
            <FieldDescription>{t({ defaultMessage: 'Recipients see this next to the address.' })}</FieldDescription>
          </Field>
        </div>
      </Section>
      <Section title={AREA.spaces} description={t({ defaultMessage: 'Programs connected to these spaces may read this account. You can allow more on each space’s page.' })}>
        {spaces.status === 'pending' ? <LoadingState /> : null}
        {spaces.status === 'error' ? <ErrorState message={errorMessage(spaces.error)} onRetry={() => spaces.refetch()} /> : null}
        {spaces.status === 'success' ? (
          <div className="form">
            {offered.map((space) => (
              <CheckboxChoice
                key={space.id}
                label={space.name}
                description={t({ defaultMessage: 'Read only · {count, plural, =0 {no connected programs} one {# connected program} other {# connected programs}}' }, { count: space.accesses })}
                checked={picked.includes(space.id)}
                onCheckedChange={(on) => setChosen(on ? [...picked, space.id] : picked.filter((id) => id !== space.id))}
              />
            ))}
            <p className="muted">{t({ defaultMessage: 'The account also gets an address of its own for AI programs, shown on its page.' })}</p>
          </div>
        ) : null}
      </Section>
      {failure ? (
        <p className="form-error" role="alert">
          {failure}
        </p>
      ) : null}
      <div className="form-actions">
        <Button onClick={onBack}>{t({ defaultMessage: 'Back' })}</Button>
        <Button type="submit" data-variant="solid" disabled={create.isPending || checking || spaces.status !== 'success'}>
          {checking ? t({ defaultMessage: 'Checking the connection…' }) : create.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save account' })}
        </Button>
      </div>
    </form>
  )
}

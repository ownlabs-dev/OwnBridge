import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import type { Security } from '../../shared/bridge/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { PasswordField, SelectChoice, SwitchChoice } from '../../shared/ui/index.ts'
import { SIEVE_PORT, tokenNeeded, withoutMovedPins, withSecurity, type AccountForm, type FormErrors, type ServerForm } from './accountForm.ts'

type Props = {
  form: AccountForm
  errors: FormErrors
  onChange: (form: AccountForm) => void
  // On the account's page: passwords are stored already and kept unless a new one is typed.
  stored?: { smtp: boolean; dav: boolean; jmap?: boolean }
  // The provider's access token is asked for outside these fields (adding an account), so it is not repeated here.
  tokenShown?: boolean
}

// The access token for a provider whose modern mail access takes only that (found by the address lookup), with a
// link to the provider's page where it is made.
export function TokenField({
  form,
  error,
  onChange,
  autoFocus,
  stored,
}: {
  form: AccountForm
  error?: boolean
  onChange: (form: AccountForm) => void
  autoFocus?: boolean
  // On the account's page: a token is stored and kept unless a new one is typed.
  stored?: boolean
}) {
  return (
    <div className="token-field">
      <PasswordField
        name="jmap-password"
        label={t({ defaultMessage: 'Access token from your provider' })}
        autoComplete="new-password"
        autoFocus={autoFocus}
        value={form.jmapPassword}
        description={
          stored
            ? t({ defaultMessage: 'Your provider lets other programs into the modern mail access only with an access token. One is stored; leave this empty to keep it, or paste a new one.' })
            : t({ defaultMessage: 'Your provider lets other programs into the modern mail access only with an access token, not with your password. Create one there that may use mail and the out-of-office reply, and paste it here.' })
        }
        error={error ? t({ defaultMessage: 'Enter the access token from your provider.' }) : null}
        onValueChange={(jmapPassword) => onChange({ ...form, jmapPassword })}
      />
      {form.jmapTokenUrl ? (
        <a className="token-link" href={form.jmapTokenUrl} target="_blank" rel="noopener noreferrer">
          {t({ defaultMessage: 'Create an access token at your provider' })}
        </a>
      ) : null}
    </div>
  )
}

function securityOptions() {
  return [
    { value: 'tls' as Security, label: t({ defaultMessage: 'Encrypted from the start' }) },
    { value: 'starttls' as Security, label: t({ defaultMessage: 'Encrypted after connecting' }) },
  ]
}

function ServerRow({
  kind,
  server,
  hostError,
  portError,
  hostHint,
  onChange,
}: {
  kind: 'imap' | 'smtp'
  server: ServerForm
  hostError?: boolean
  portError?: boolean
  hostHint: string
  onChange: (server: ServerForm) => void
}) {
  return (
    <>
      <div className="field-row">
        <Field name={`${kind}-host`} invalid={hostError ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Server name' })}</FieldLabel>
          <Input value={server.host} autoComplete="off" autoCapitalize="none" spellCheck={false} onValueChange={(host) => onChange({ ...server, host })} />
          <FieldDescription>{hostHint}</FieldDescription>
          {hostError ? <FieldError match>{t({ defaultMessage: 'Enter a server name like mail.example.com.' })}</FieldError> : null}
        </Field>
        <Field name={`${kind}-port`} invalid={portError ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Port' })}</FieldLabel>
          <Input value={server.port} inputMode="numeric" autoComplete="off" onValueChange={(port) => onChange({ ...server, port })} />
          {portError ? <FieldError match>{t({ defaultMessage: 'Enter a number between 1 and 65535.' })}</FieldError> : null}
        </Field>
        <SelectChoice
          label={t({ defaultMessage: 'Security' })}
          value={server.tls}
          options={securityOptions()}
          onValueChange={(tls) => onChange(withSecurity(server, kind, tls))}
        />
      </div>
      <Field name={`${kind}-user`}>
        <FieldLabel>{t({ defaultMessage: 'User name' })}</FieldLabel>
        <Input value={server.user} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={t({ defaultMessage: 'Same as the address' })} onValueChange={(user) => onChange({ ...server, user })} />
      </Field>
    </>
  )
}

// The settings of the servers behind an account: receiving and sending mail, calendars and contacts.
export function ServerFields({ form, errors, onChange, stored, tokenShown }: Props) {
  // A trusted certificate belongs to its server: a new server address drops it.
  const change = (next: AccountForm) => onChange(withoutMovedPins(form, next))
  return (
    <div className="form">
      <fieldset>
        <legend>{t({ defaultMessage: 'Incoming mail server' })}</legend>
        <ServerRow
          kind="imap"
          server={form.imap}
          hostError={errors.imapHost}
          portError={errors.imapPort}
          hostHint={t({ defaultMessage: 'The server for receiving mail, often imap.… in your provider’s help.' })}
          onChange={(imap) => change({ ...form, imap })}
        />
      </fieldset>
      <fieldset>
        <legend>{t({ defaultMessage: 'Outgoing mail server' })}</legend>
        <ServerRow
          kind="smtp"
          server={form.smtp}
          hostError={errors.smtpHost}
          portError={errors.smtpPort}
          hostHint={t({ defaultMessage: 'The server for sending mail, often smtp.… in your provider’s help.' })}
          onChange={(smtp) => change({ ...form, smtp })}
        />
        <PasswordField
          name="smtp-password"
          label={t({ defaultMessage: 'Password for sending' })}
          autoComplete="new-password"
          value={form.smtpPassword}
          description={
            stored?.smtp
              ? t({ defaultMessage: 'A separate password is set. Leave this empty to keep it.' })
              : t({ defaultMessage: 'Leave this empty to use the same password as for receiving.' })
          }
          onValueChange={(smtpPassword) => change({ ...form, smtpPassword })}
        />
      </fieldset>
      <fieldset>
        <legend>{t({ defaultMessage: 'Modern mail access' })}</legend>
        <SwitchChoice
          label={t({ defaultMessage: 'Use the modern mail access' })}
          description={t({ defaultMessage: 'Optional. Some providers offer a newer way to reach mail besides the servers above; OwnBridge then reads, organises and sends through it.' })}
          checked={form.protocol === 'jmap'}
          onCheckedChange={(on) => change({ ...form, protocol: on ? 'jmap' : 'imap' })}
        />
        {form.protocol === 'jmap' ? (
          <>
            <Field name="jmap-url" invalid={errors.jmapUrl ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the modern mail access' })}</FieldLabel>
              <Input value={form.jmapUrl} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(jmapUrl) => change({ ...form, jmapUrl })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the JMAP address.' })}</FieldDescription>
              {errors.jmapUrl ? <FieldError match>{t({ defaultMessage: 'Enter an address that starts with https://.' })}</FieldError> : null}
            </Field>
            {tokenNeeded(form) ? (
              tokenShown ? null : <TokenField form={form} error={errors.jmapPassword} stored={stored?.jmap} onChange={change} />
            ) : (
              <PasswordField
                name="jmap-password"
                label={t({ defaultMessage: 'Password for the modern mail access' })}
                autoComplete="new-password"
                value={form.jmapPassword}
                description={
                  stored?.jmap
                    ? t({ defaultMessage: 'A separate password is set. Leave this empty to keep it.' })
                    : t({ defaultMessage: 'Leave this empty to use the same password as for receiving.' })
                }
                onValueChange={(jmapPassword) => change({ ...form, jmapPassword })}
              />
            )}
          </>
        ) : null}
      </fieldset>
      <fieldset>
        <legend>{t({ defaultMessage: 'Out-of-office reply' })}</legend>
        <p className="muted">
          {t({ defaultMessage: 'OwnBridge looks for the server of the out-of-office reply on the incoming mail server. Enter it only if your provider names another one; their help may call it ManageSieve.' })}
        </p>
        <div className="field-row">
          <Field name="sieve-host" invalid={errors.sieveHost ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Server name' })}</FieldLabel>
            <Input value={form.sieveHost} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={form.imap.host || t({ defaultMessage: 'Same as the incoming mail server' })} onValueChange={(sieveHost) => change({ ...form, sieveHost })} />
            {errors.sieveHost ? <FieldError match>{t({ defaultMessage: 'Enter a server name like mail.example.com.' })}</FieldError> : null}
          </Field>
          <Field name="sieve-port" invalid={errors.sievePort ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Port' })}</FieldLabel>
            <Input value={form.sievePort} inputMode="numeric" autoComplete="off" placeholder={String(SIEVE_PORT)} onValueChange={(sievePort) => change({ ...form, sievePort })} />
            {errors.sievePort ? <FieldError match>{t({ defaultMessage: 'Enter a number between 1 and 65535.' })}</FieldError> : null}
          </Field>
        </div>
      </fieldset>
      <fieldset>
        <legend>{t({ defaultMessage: 'Calendars and contacts' })}</legend>
        <SwitchChoice
          label={t({ defaultMessage: 'Use calendars and contacts' })}
          description={t({ defaultMessage: 'Optional. Only if your provider offers them.' })}
          checked={form.dav}
          onCheckedChange={(dav) => change({ ...form, dav })}
        />
        {form.dav ? (
          <>
            <Field name="calendar-url" invalid={errors.dav ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the calendars' })}</FieldLabel>
              <Input value={form.calendar_url} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(calendar_url) => change({ ...form, calendar_url })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the CalDAV address.' })}</FieldDescription>
            </Field>
            <Field name="contacts-url" invalid={errors.dav ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the contacts' })}</FieldLabel>
              <Input value={form.contacts_url} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(contacts_url) => change({ ...form, contacts_url })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the CardDAV address.' })}</FieldDescription>
              {errors.dav ? <FieldError match>{t({ defaultMessage: 'Enter at least one of the two addresses, or turn calendars and contacts off.' })}</FieldError> : null}
            </Field>
            <Field name="dav-user">
              <FieldLabel>{t({ defaultMessage: 'User name' })}</FieldLabel>
              <Input value={form.davUser} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={t({ defaultMessage: 'Same as the address' })} onValueChange={(davUser) => change({ ...form, davUser })} />
            </Field>
            <PasswordField
              name="dav-password"
              label={t({ defaultMessage: 'Password for calendars and contacts' })}
              autoComplete="new-password"
              value={form.davPassword}
              description={
                stored?.dav
                  ? t({ defaultMessage: 'A separate password is set. Leave this empty to keep it.' })
                  : t({ defaultMessage: 'Leave this empty to use the same password as for receiving.' })
              }
              onValueChange={(davPassword) => change({ ...form, davPassword })}
            />
          </>
        ) : null}
      </fieldset>
    </div>
  )
}

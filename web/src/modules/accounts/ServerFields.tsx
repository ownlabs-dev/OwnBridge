import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import type { Security } from '../../shared/bridge/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { PasswordField, SelectChoice, SwitchChoice } from '../../shared/ui/index.ts'
import { SIEVE_PORT, withSecurity, type AccountForm, type FormErrors, type ServerForm } from './accountForm.ts'

type Props = {
  form: AccountForm
  errors: FormErrors
  onChange: (form: AccountForm) => void
  // On the account's page: passwords are stored already and kept unless a new one is typed.
  stored?: { smtp: boolean; dav: boolean; jmap?: boolean }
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
export function ServerFields({ form, errors, onChange, stored }: Props) {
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
          onChange={(imap) => onChange({ ...form, imap })}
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
          onChange={(smtp) => onChange({ ...form, smtp })}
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
          onValueChange={(smtpPassword) => onChange({ ...form, smtpPassword })}
        />
      </fieldset>
      <fieldset>
        <legend>{t({ defaultMessage: 'Modern mail access' })}</legend>
        <SwitchChoice
          label={t({ defaultMessage: 'Use the modern mail access' })}
          description={t({ defaultMessage: 'Optional. Some providers offer a newer way to reach mail besides the servers above; OwnBridge then reads, organises and sends through it.' })}
          checked={form.protocol === 'jmap'}
          onCheckedChange={(on) => onChange({ ...form, protocol: on ? 'jmap' : 'imap' })}
        />
        {form.protocol === 'jmap' ? (
          <>
            <Field name="jmap-url" invalid={errors.jmapUrl ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the modern mail access' })}</FieldLabel>
              <Input value={form.jmapUrl} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(jmapUrl) => onChange({ ...form, jmapUrl })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the JMAP address.' })}</FieldDescription>
              {errors.jmapUrl ? <FieldError match>{t({ defaultMessage: 'Enter an address that starts with https://.' })}</FieldError> : null}
            </Field>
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
              onValueChange={(jmapPassword) => onChange({ ...form, jmapPassword })}
            />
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
            <Input value={form.sieveHost} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={form.imap.host || t({ defaultMessage: 'Same as the incoming mail server' })} onValueChange={(sieveHost) => onChange({ ...form, sieveHost })} />
            {errors.sieveHost ? <FieldError match>{t({ defaultMessage: 'Enter a server name like mail.example.com.' })}</FieldError> : null}
          </Field>
          <Field name="sieve-port" invalid={errors.sievePort ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Port' })}</FieldLabel>
            <Input value={form.sievePort} inputMode="numeric" autoComplete="off" placeholder={String(SIEVE_PORT)} onValueChange={(sievePort) => onChange({ ...form, sievePort })} />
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
          onCheckedChange={(dav) => onChange({ ...form, dav })}
        />
        {form.dav ? (
          <>
            <Field name="calendar-url" invalid={errors.dav ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the calendars' })}</FieldLabel>
              <Input value={form.calendar_url} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(calendar_url) => onChange({ ...form, calendar_url })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the CalDAV address.' })}</FieldDescription>
            </Field>
            <Field name="contacts-url" invalid={errors.dav ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Address of the contacts' })}</FieldLabel>
              <Input value={form.contacts_url} type="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://" onValueChange={(contacts_url) => onChange({ ...form, contacts_url })} />
              <FieldDescription>{t({ defaultMessage: 'Your provider’s help may call it the CardDAV address.' })}</FieldDescription>
              {errors.dav ? <FieldError match>{t({ defaultMessage: 'Enter at least one of the two addresses, or turn calendars and contacts off.' })}</FieldError> : null}
            </Field>
            <Field name="dav-user">
              <FieldLabel>{t({ defaultMessage: 'User name' })}</FieldLabel>
              <Input value={form.davUser} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={t({ defaultMessage: 'Same as the address' })} onValueChange={(davUser) => onChange({ ...form, davUser })} />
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
              onValueChange={(davPassword) => onChange({ ...form, davPassword })}
            />
          </>
        ) : null}
      </fieldset>
    </div>
  )
}

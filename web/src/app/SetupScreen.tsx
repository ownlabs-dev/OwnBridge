import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { ApiError, errorMessage } from '../shared/api/index.ts'
import { usePageTitle } from '../shared/hooks/index.ts'
import { FormattedMessage, LanguageSwitch, t } from '../shared/i18n/index.ts'
import { useMutation } from '../shared/query/index.ts'
import { completeSetup, loadSession, PASSWORD_MIN, validateEmail, validatePasswordPair } from '../shared/session/index.ts'
import { PasswordField } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'

type Errors = { code?: string; email?: string; password?: string; repeat?: string; form?: string }

// Creates the first person, an admin, with the one-time code OwnBridge wrote to its log.
export function SetupScreen() {
  const [code, setCode] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [errors, setErrors] = useState<Errors>({})
  const [busy, setBusy] = useState(false)
  const create = useMutation({ mutationFn: (input: { code: string; email: string; password: string }) => completeSetup(input.code, input.email, input.password) })
  usePageTitle(t({ defaultMessage: 'Set up' }))

  function clear(field: keyof Errors) {
    setErrors((current) => ({ ...current, [field]: undefined, form: undefined }))
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next: Errors = {}
    if (!code.trim()) next.code = t({ defaultMessage: 'Enter the setup code.' })
    const emailError = validateEmail(email)
    if (emailError) next.email = emailError
    Object.assign(next, validatePasswordPair(password, repeat))
    if (next.code || next.email || next.password || next.repeat) {
      setErrors(next)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      await create.mutateAsync({ code: code.trim(), email: email.trim(), password })
    } catch (caught) {
      if (caught instanceof ApiError && caught.code === 'already_set_up') {
        await loadSession(t({ defaultMessage: 'OwnBridge is set up already. Sign in to continue.' }))
        return
      }
      if (caught instanceof ApiError && caught.code === 'setup_code_wrong') setErrors({ code: errorMessage(caught) })
      else setErrors({ form: errorMessage(caught) })
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <Brand />
          <h1>{t({ defaultMessage: 'Set up OwnBridge' })}</h1>
          <p className="muted">
            <FormattedMessage
              defaultMessage="Create the first account for signing in. The one-time setup code was written to the log when OwnBridge started: look for it next to <code>setup_code</code>."
              values={{ code: (chunks) => <code>{chunks}</code> }}
            />
          </p>
        </div>
        <div className="form">
          <Field name="setup-code" invalid={errors.code ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Setup code' })}</FieldLabel>
            <Input
              value={code}
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              autoFocus
              onValueChange={(value) => {
                setCode(value)
                clear('code')
              }}
            />
            {errors.code ? <FieldError match>{errors.code}</FieldError> : null}
          </Field>
          <Field name="email" invalid={errors.email ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Your e-mail address' })}</FieldLabel>
            <Input
              type="email"
              value={email}
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              onValueChange={(value) => {
                setEmail(value)
                clear('email')
              }}
            />
            <FieldDescription>{t({ defaultMessage: 'You sign in with this. OwnBridge doesn’t send mail to it.' })}</FieldDescription>
            {errors.email ? <FieldError match>{errors.email}</FieldError> : null}
          </Field>
          <PasswordField
            name="password"
            label={t({ defaultMessage: 'Password' })}
            autoComplete="new-password"
            value={password}
            description={t({ defaultMessage: 'At least {count} characters.' }, { count: PASSWORD_MIN })}
            error={errors.password}
            onValueChange={(value) => {
              setPassword(value)
              clear('password')
            }}
          />
          <PasswordField
            name="repeat"
            label={t({ defaultMessage: 'Repeat password' })}
            autoComplete="new-password"
            value={repeat}
            error={errors.repeat}
            onValueChange={(value) => {
              setRepeat(value)
              clear('repeat')
            }}
          />
          {errors.form ? (
            <p className="form-error" role="alert">
              {errors.form}
            </p>
          ) : null}
          <Button type="submit" data-variant="solid" disabled={busy}>
            {busy ? t({ defaultMessage: 'Setting up…' }) : t({ defaultMessage: 'Set up' })}
          </Button>
        </div>
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </form>
    </div>
  )
}

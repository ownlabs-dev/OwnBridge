import { Button } from '@ui-sdk/react/button'
import { Field, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { usePageTitle } from '../shared/hooks/index.ts'
import { FormattedMessage, LanguageSwitch, t } from '../shared/i18n/index.ts'
import { useMutation } from '../shared/query/index.ts'
import { signIn, signInErrorMessage } from '../shared/session/index.ts'
import { PasswordField } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'

export function SignInScreen({ notice }: { notice: string | null }) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [missing, setMissing] = useState<'email' | 'password' | null>(null)
  const [busy, setBusy] = useState(false)
  const signInWithPassword = useMutation({ mutationFn: (input: { email: string; password: string }) => signIn(input.email, input.password) })
  usePageTitle(t({ defaultMessage: 'Sign in' }))

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = email.trim()
    if (!trimmed || !password) {
      setMissing(!trimmed ? 'email' : 'password')
      setError(!trimmed ? t({ defaultMessage: 'Enter your e-mail address.' }) : t({ defaultMessage: 'Enter your password.' }))
      return
    }
    setMissing(null)
    setError(null)
    setBusy(true)
    try {
      await signInWithPassword.mutateAsync({ email: trimmed, password })
    } catch (caught) {
      setError(signInErrorMessage(caught))
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <Brand />
          <h1>{t({ defaultMessage: 'Sign in' })}</h1>
          <p className="muted">{t({ defaultMessage: 'Manage your mail accounts and what AI programs may do with them.' })}</p>
        </div>
        {notice ? (
          <p className="notice" role="status">
            {notice}
          </p>
        ) : null}
        <div className="form">
          <Field name="email" invalid={missing === 'email' ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
            <Input
              type="email"
              value={email}
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus
              onValueChange={(value) => {
                setEmail(value)
                setError(null)
              }}
            />
            {missing === 'email' && error ? <FieldError match>{error}</FieldError> : null}
          </Field>
          <PasswordField
            name="password"
            label={t({ defaultMessage: 'Password' })}
            autoComplete="current-password"
            value={password}
            error={missing === 'password' && error ? error : undefined}
            onValueChange={(value) => {
              setPassword(value)
              setError(null)
            }}
          />
          {error && missing === null ? (
            <p className="form-error" role="alert">
              {error}
            </p>
          ) : null}
          <Button type="submit" data-variant="solid" disabled={busy}>
            {busy ? t({ defaultMessage: 'Signing in…' }) : t({ defaultMessage: 'Sign in' })}
          </Button>
        </div>
        <p className="gate-foot muted">
          <FormattedMessage
            defaultMessage="Forgot your password? Someone with access to the server can set a new one with <code>ownbridge admin reset-password</code>."
            values={{ code: (chunks) => <code>{chunks}</code> }}
          />
        </p>
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </form>
    </div>
  )
}

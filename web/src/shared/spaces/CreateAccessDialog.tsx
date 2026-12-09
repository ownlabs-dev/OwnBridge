import { Button } from '@ui-sdk/react/button'
import { DialogClose } from '@ui-sdk/react/dialog'
import { Field, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../api/index.ts'
import type { NewAccess } from '../bridge/index.ts'
import { t } from '../i18n/index.ts'
import { CheckboxChoice, FormDialog, SelectChoice } from '../ui/index.ts'

const EXPIRIES = ['never', '30', '90', '365'] as const
type Expiry = (typeof EXPIRIES)[number]

function expiryText(expiry: Expiry): string {
  switch (expiry) {
    case 'never':
      return t({ defaultMessage: 'Never', description: 'An access key that does not expire' })
    case '30':
      return t({ defaultMessage: 'After 30 days' })
    case '90':
      return t({ defaultMessage: 'After 90 days' })
    case '365':
      return t({ defaultMessage: 'After a year' })
  }
}

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSubmit: (input: NewAccess) => Promise<void>
}

export function CreateAccessDialog({ open, onOpenChange, onSubmit }: Props) {
  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t({ defaultMessage: 'Create an access key' })}
      description={t({ defaultMessage: 'A key lets one program use this space. It can only do what the space allows, or less.' })}
    >
      <CreateAccessForm onSubmit={onSubmit} />
    </FormDialog>
  )
}

function CreateAccessForm({ onSubmit }: { onSubmit: (input: NewAccess) => Promise<void> }) {
  const [name, setName] = useState('')
  const [readOnly, setReadOnly] = useState(false)
  const [noSend, setNoSend] = useState(false)
  const [expiry, setExpiry] = useState<Expiry>('never')
  const [error, setError] = useState<{ name?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!name.trim()) {
      setError({ name: t({ defaultMessage: 'Give the key a name, like the program that uses it.' }) })
      return
    }
    setBusy(true)
    try {
      await onSubmit({
        name: name.trim(),
        read_only: readOnly,
        no_send: readOnly || noSend,
        ...(expiry === 'never' ? {} : { expires_in_days: Number(expiry) }),
      })
    } catch (caught) {
      setError({ form: errorMessage(caught) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="name" invalid={error.name ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Name' })}</FieldLabel>
        <Input
          value={name}
          autoComplete="off"
          autoFocus
          placeholder={t({ defaultMessage: 'Claude Code on my laptop' })}
          onValueChange={(value) => {
            setName(value)
            setError({})
          }}
        />
        {error.name ? <FieldError match>{error.name}</FieldError> : null}
      </Field>
      <CheckboxChoice
        label={t({ defaultMessage: 'Read only' })}
        description={t({ defaultMessage: 'The program can read but not write drafts, organise or send.' })}
        checked={readOnly}
        onCheckedChange={setReadOnly}
      />
      <CheckboxChoice
        label={t({ defaultMessage: 'No sending' })}
        description={t({ defaultMessage: 'Everything the space allows, except sending mail.' })}
        checked={readOnly || noSend}
        disabled={readOnly}
        onCheckedChange={setNoSend}
      />
      <SelectChoice
        label={t({ defaultMessage: 'Stops working' })}
        value={expiry}
        options={EXPIRIES.map((value) => ({ value, label: expiryText(value) }))}
        onValueChange={setExpiry}
      />
      {error.form ? (
        <p className="form-error" role="alert">
          {error.form}
        </p>
      ) : null}
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Creating…' }) : t({ defaultMessage: 'Create key' })}
        </Button>
      </div>
    </form>
  )
}

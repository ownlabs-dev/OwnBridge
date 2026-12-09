import { Button } from '@ui-sdk/react/button'
import { DialogClose } from '@ui-sdk/react/dialog'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { FormDialog } from './FormDialog.tsx'
import { t } from '../i18n/index.ts'

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  // What has to be typed to confirm, like the account's name.
  name: string
  confirmLabel: string
  // Resolves when done; a failure shows itself (a toast) and keeps the dialog open.
  onConfirm: () => Promise<boolean>
}

// A confirmation for something that can't be undone and takes a lot with it: the person types the name first.
export function TypeToConfirmDialog({ open, onOpenChange, title, description, name, confirmLabel, onConfirm }: Props) {
  return (
    <FormDialog
      open={open}
      onOpenChange={(next) => onOpenChange(next)}
      title={title}
      description={description}
    >
      <ConfirmForm name={name} confirmLabel={confirmLabel} onConfirm={onConfirm} onDone={() => onOpenChange(false)} />
    </FormDialog>
  )
}

function ConfirmForm({ name, confirmLabel, onConfirm, onDone }: { name: string; confirmLabel: string; onConfirm: () => Promise<boolean>; onDone: () => void }) {
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const matches = typed.trim() === name.trim()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!matches) return
    setBusy(true)
    const done = await onConfirm()
    setBusy(false)
    if (done) onDone()
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="confirm-name">
        <FieldLabel>{t({ defaultMessage: 'Type “{name}” to confirm' }, { name })}</FieldLabel>
        <Input value={typed} autoComplete="off" spellCheck={false} autoFocus onValueChange={setTyped} />
        <FieldDescription>{t({ defaultMessage: 'This can’t be undone.' })}</FieldDescription>
      </Field>
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="destructive" disabled={!matches || busy}>
          {confirmLabel}
        </Button>
      </div>
    </form>
  )
}

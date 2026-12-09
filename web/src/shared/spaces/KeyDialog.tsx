import { Dialog, DialogBackdrop, DialogClose, DialogContent, DialogDescription, DialogTitle } from '@ui-sdk/react/dialog'
import { t } from '../i18n/index.ts'
import { CopyField } from '../ui/index.ts'
import { claudeCommand, headerLine } from './commands.ts'

type Props = {
  shown: { name: string; key: string } | null
  url: string
  onClose: () => void
}

// A new access key, shown this one time, with how to add it to a program.
export function KeyDialog({ shown, url, onClose }: Props) {
  return (
    <Dialog
      open={shown !== null}
      onOpenChange={(next, details) => {
        if (next) return
        // A press beside the dialog must not lose the key.
        if (details.reason === 'outside-press') {
          details.cancel()
          return
        }
        onClose()
      }}
    >
      <DialogBackdrop />
      <DialogContent data-size="wide">
        <div className="dialog-head">
          <DialogTitle>{t({ defaultMessage: 'Your new access key' })}</DialogTitle>
          <DialogDescription>
            {t({ defaultMessage: 'Copy the key for “{name}” now. It won’t be shown again; if you lose it, delete it and create a new one.' }, { name: shown?.name ?? '' })}
          </DialogDescription>
        </div>
        {shown ? (
          <div className="form key-steps">
            <div>
              <h3>{t({ defaultMessage: 'Access key' })}</h3>
              <CopyField value={shown.key} what={t({ defaultMessage: 'access key' })} />
            </div>
            <div>
              <h3>{t({ defaultMessage: 'Add it to Claude Code' })}</h3>
              <p className="muted">{t({ defaultMessage: 'Run this in a terminal:' })}</p>
              <CopyField block value={claudeCommand(shown.name, url, shown.key)} what={t({ defaultMessage: 'command for Claude Code' })} />
            </div>
            <div>
              <h3>{t({ defaultMessage: 'Other programs' })}</h3>
              <p className="muted">{t({ defaultMessage: 'Give the program this address, and send the key with every request in this header:' })}</p>
              <CopyField value={url} what={t({ defaultMessage: 'address for AI programs' })} />
              <CopyField value={headerLine(shown.key)} what={t({ defaultMessage: 'header with the access key' })} />
            </div>
            <div className="form-actions">
              <DialogClose data-variant="solid">{t({ defaultMessage: 'I’ve saved it' })}</DialogClose>
            </div>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}

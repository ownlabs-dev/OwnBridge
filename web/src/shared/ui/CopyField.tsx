import { Button } from '@ui-sdk/react/button'
import { CopyIcon } from './Icons.tsx'
import { copyText } from './copy.ts'
import { t } from '../i18n/index.ts'

type CopyFieldProps = {
  value: string
  // What is copied, for screen readers after "Copy" ("address for AI programs").
  what: string
  // The value is long and technical (a command): shown in a block that keeps its lines.
  block?: boolean
}

// A value people copy somewhere else (an address, a key, a command), with a button that copies it.
export function CopyField({ value, what, block }: CopyFieldProps) {
  return (
    <div className="copy-field" data-block={block ? '' : undefined}>
      {block ? <pre className="copy-field-value">{value}</pre> : <code className="copy-field-value">{value}</code>}
      <Button onClick={() => copyText(value)}>
        <CopyIcon />
        {t({ defaultMessage: 'Copy' })}
        <span className="visually-hidden"> {what}</span>
      </Button>
    </div>
  )
}

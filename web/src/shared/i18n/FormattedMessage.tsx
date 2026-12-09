import type { ReactNode } from 'react'
import { currentIntl } from './messages.ts'

type Props = {
  defaultMessage: string
  description?: string
  // Set by the build (FormatJS); never written by hand.
  id?: string
  values?: Record<string, ReactNode | ((chunks: ReactNode[]) => ReactNode)>
}

/**
 * FormattedMessage writes a text with parts that are elements, e.g.
 * <FormattedMessage defaultMessage="<b>{name}</b> wants to use your mailbox." values={{ name, b: (c) => <strong>{c}</strong> }} />.
 * Like t(), it works without a surrounding provider (in tests), in the current language.
 */
export function FormattedMessage({ id, defaultMessage, description, values }: Props) {
  return <>{currentIntl().formatMessage({ id, defaultMessage, description }, values as never)}</>
}

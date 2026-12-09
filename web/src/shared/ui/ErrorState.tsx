import { Button } from '@ui-sdk/react/button'
import { useStateHeading } from './sectionLevel.ts'
import { t } from '../i18n/index.ts'

type ErrorStateProps = {
  title?: string
  message: string
  // Return a promise (for example a query's `refetch()`) to keep the button busy until it settles.
  onRetry?: () => void | Promise<unknown>
  retryLabel?: string
  /** Inside a section: no frame of its own, and a heading below the section's. Implied inside `Section`. */
  inSection?: boolean
}

export function ErrorState({
  title = t({ defaultMessage: "Couldn't load this page" }),
  message,
  onRetry,
  retryLabel = t({ defaultMessage: 'Try again' }),
  inSection,
}: ErrorStateProps) {
  const { Heading, framed } = useStateHeading(inSection)
  return (
    <div className="empty-state" data-tone="danger" data-in-section={framed ? undefined : ''}>
      <Heading>{title}</Heading>
      <p className="muted">{message}</p>
      {onRetry ? (
        <Button onClick={() => onRetry()} pendingAnnouncement={t({ defaultMessage: 'Loading' })}>
          {retryLabel}
        </Button>
      ) : null}
    </div>
  )
}

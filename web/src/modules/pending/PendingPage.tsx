import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import { errorMessage } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { discardPending, sendPending, usePending, type Pending } from '../../shared/bridge/index.ts'
import { formatBytes, formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'
import { useMutation, wentThrough } from '../../shared/query/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { EmptyState, ErrorState, LoadingState, PageHeader, Section } from '../../shared/ui/index.ts'
import { addresses, addressText, attachmentsOf, bodyOf } from './pending.ts'
import './pending.css'

export function PendingPage() {
  const pending = usePending()
  const send = useMutation({ mutationFn: sendPending, meta: { errorToast: true } })
  const discard = useMutation({ mutationFn: discardPending, meta: { errorToast: true } })
  usePageTitle(AREA.pending)

  async function sendOne(message: Pending) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Send this message?' }),
      description: t({ defaultMessage: '“{subject}” goes to {recipients} from {from}.' }, { subject: subjectOf(message), recipients: recipientsOf(message), from: addressText(message.from) }),
      confirmLabel: t({ defaultMessage: 'Send message' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes || !(await wentThrough(send.mutateAsync(message.id)))) return
    toast.success(t({ defaultMessage: 'The message was sent.' }))
  }

  async function discardOne(message: Pending) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Discard this message?' }),
      description: t({ defaultMessage: '“{subject}” is not sent and is deleted. The program that wrote it is not told.' }, { subject: subjectOf(message) }),
      confirmLabel: t({ defaultMessage: 'Discard message' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes || !(await wentThrough(discard.mutateAsync(message.id)))) return
    toast.success(t({ defaultMessage: 'The message was discarded.' }))
  }

  return (
    <>
      <PageHeader title={AREA.pending} description={t({ defaultMessage: 'Messages AI programs wrote and that wait for you to send or discard them.' })} />
      {pending.status === 'pending' ? <LoadingState /> : null}
      {pending.status === 'error' ? <ErrorState title={t({ defaultMessage: 'Couldn’t load the waiting messages' })} message={errorMessage(pending.error)} onRetry={() => pending.refetch()} /> : null}
      {pending.status === 'success' && pending.data.length === 0 ? (
        <EmptyState
          title={t({ defaultMessage: 'No messages are waiting' })}
          description={t({ defaultMessage: 'When “Ask me before sending” is on for an account in a space, messages from programs wait here until you send or discard them. You choose it per account on each space’s page.' })}
          action={<a href={hrefFor('spaces')}>{t({ defaultMessage: 'Go to the spaces' })}</a>}
        />
      ) : null}
      {pending.status === 'success' && pending.data.length > 0 ? (
        <Section title={t({ defaultMessage: '{count, plural, one {# message waits} other {# messages wait}}' }, { count: pending.data.length })}>
          <ul className="record-list pending-list" aria-label={AREA.pending}>
            {pending.data.map((message) => {
              const to = addresses(message.to)
              const cc = addresses(message.cc)
              const bcc = addresses(message.bcc)
              const files = attachmentsOf(message)
              const body = bodyOf(message)
              return (
              <li className="record-row" key={message.id}>
                <div className="record-main">
                  <h3 className="record-title">{subjectOf(message)}</h3>
                  <dl className="pending-facts">
                    <dt>{t({ defaultMessage: 'From' , description: 'Sender of a message'})}</dt>
                    <dd className="record-email">{addressText(message.from)}</dd>
                    <dt>{t({ defaultMessage: 'To', description: 'Recipients of a message' })}</dt>
                    <dd className="record-email">{to.length > 0 ? currentIntl().formatList(to) : t({ defaultMessage: 'nobody' })}</dd>
                    {cc.length > 0 ? (
                      <>
                        <dt>{t({ defaultMessage: 'Copy to', description: 'Copy recipients of a message' })}</dt>
                        <dd className="record-email">{currentIntl().formatList(cc)}</dd>
                      </>
                    ) : null}
                    {bcc.length > 0 ? (
                      <>
                        <dt>{t({ defaultMessage: 'Blind copy to', description: 'Bcc recipients of a message' })}</dt>
                        <dd className="record-email">
                          {currentIntl().formatList(bcc)}
                          <span className="pending-bcc-note muted">{t({ defaultMessage: 'The other recipients don’t see these addresses.' })}</span>
                        </dd>
                      </>
                    ) : null}
                    {files.length > 0 ? (
                      <>
                        <dt>{t({ defaultMessage: 'Attachments' })}</dt>
                        <dd>
                          <ul className="pending-attachments">
                            {files.map((file, index) => (
                              <li key={`${index}:${file.name}`}>
                                <span className="pending-attachment-name">{file.name || t({ defaultMessage: '(no name)', description: 'An attachment without a file name' })}</span>{' '}
                                <span className="muted">{formatBytes(file.size)}</span>
                              </li>
                            ))}
                          </ul>
                        </dd>
                      </>
                    ) : null}
                    <dt>{t({ defaultMessage: 'Space' })}</dt>
                    <dd>{message.space}</dd>
                  </dl>
                  {body.full ? (
                    <pre className="pending-text" role="region" tabIndex={0} aria-label={t({ defaultMessage: 'Text of “{subject}”' }, { subject: subjectOf(message) })}>
                      {body.text || t({ defaultMessage: '(no text)' })}
                    </pre>
                  ) : body.text ? (
                    <p className="pending-preview">{body.text}</p>
                  ) : null}
                  {message.text_cut ? <p className="record-note muted">{t({ defaultMessage: 'The text is longer; only its beginning is shown here. The whole message is sent.' })}</p> : null}
                  {message.has_html ? <p className="record-note muted">{t({ defaultMessage: 'This message also has a formatted version, which is sent along. Only its plain text is shown here.' })}</p> : null}
                  <ul className="record-facts">
                    <li>{t({ defaultMessage: 'Written {when}' }, { when: formatDateTime(message.created_at) })}</li>
                    <li>{t({ defaultMessage: 'Discarded on {when} if you don’t answer' }, { when: formatDateTime(message.expires_at) })}</li>
                  </ul>
                </div>
                <div className="record-actions">
                  <Button data-variant="solid" onClick={() => sendOne(message)}>
                    {t({ defaultMessage: 'Send' })}
                    <span className="visually-hidden"> {subjectOf(message)}</span>
                  </Button>
                  <Button data-variant="destructive" onClick={() => discardOne(message)}>
                    {t({ defaultMessage: 'Discard' })}
                    <span className="visually-hidden"> {subjectOf(message)}</span>
                  </Button>
                </div>
              </li>
              )
            })}
          </ul>
        </Section>
      ) : null}
    </>
  )
}

function subjectOf(message: Pending): string {
  return message.subject.trim() || t({ defaultMessage: '(no subject)' })
}

// Everyone the message goes to, Bcc included: the person decides on all of them.
function recipientsOf(message: Pending): string {
  const all = [...addresses(message.to), ...addresses(message.cc), ...addresses(message.bcc)]
  return all.length > 0 ? currentIntl().formatList(all) : t({ defaultMessage: 'nobody' })
}

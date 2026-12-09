import { Button } from '@ui-sdk/react/button'
import { useState } from 'react'
import { errorMessage } from '../shared/api/index.ts'
import { answerConsent, consentKey, getConsent, type ConsentRequest } from '../shared/bridge/index.ts'
import { usePageTitle } from '../shared/hooks/index.ts'
import { FormattedMessage, LanguageSwitch, t } from '../shared/i18n/index.ts'
import { useMutation, useQuery } from '../shared/query/index.ts'
import { narrowed, rightKeys, rightText } from '../shared/spaces/index.ts'
import { CheckboxChoice, ErrorState, LoadingState } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'

// Asks the signed-in person whether a program may use a space, and lets them narrow what it may do. The answer
// sends the browser back to the program.
export function ConsentScreen({ id }: { id: string }) {
  usePageTitle(t({ defaultMessage: 'Connect a program' }))
  const request = useQuery({ queryKey: consentKey(id), queryFn: () => getConsent(id) })
  return (
    <div className="gate">
      <div className="gate-card connect-card">
        <div className="gate-head">
          <Brand />
        </div>
        {request.status === 'pending' ? <LoadingState /> : null}
        {request.status === 'error' ? <ErrorState title={t({ defaultMessage: 'This request can’t be answered' })} message={errorMessage(request.error)} /> : null}
        {request.status === 'success' ? <ConsentForm id={id} request={request.data} /> : null}
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </div>
    </div>
  )
}

function ConsentForm({ id, request }: { id: string; request: ConsentRequest }) {
  const [readOnly, setReadOnly] = useState(false)
  const [noSend, setNoSend] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const answer = useMutation({ mutationFn: (approve: boolean) => answerConsent(id, { approve, read_only: readOnly, no_send: readOnly || noSend }), meta: { changesNoData: true } })
  const narrowing = { read_only: readOnly, no_send: readOnly || noSend }
  const canSend = request.space.accounts.some((row) => row.send)

  async function decide(approve: boolean) {
    setError(null)
    try {
      const result = await answer.mutateAsync(approve)
      window.location.assign(result.redirect)
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <div className="form">
      <div className="gate-head">
        <h1>{t({ defaultMessage: 'Connect {name}?' }, { name: request.client_name })}</h1>
        <p className="muted">
          <FormattedMessage
            defaultMessage="It wants to use the space <b>{space}</b> for you, until you disconnect it."
            values={{ space: request.space.name, b: (c) => <strong>{c}</strong> }}
          />
        </p>
      </div>
      <ul className="connect-facts">
        <li>
          {request.client_uri ? (
            <FormattedMessage
              defaultMessage="The program calls itself <b>{name}</b> ({site}). This name is not checked."
              values={{ name: request.client_name, site: request.client_uri, b: (c) => <strong>{c}</strong> }}
            />
          ) : (
            <FormattedMessage defaultMessage="The program calls itself <b>{name}</b>. This name is not checked." values={{ name: request.client_name, b: (c) => <strong>{c}</strong> }} />
          )}
        </li>
        <li>
          <FormattedMessage defaultMessage="After you answer, you go back to <b>{host}</b>." values={{ host: request.redirect_host, b: (c) => <strong>{c}</strong> }} />
        </li>
      </ul>
      <section className="consent-accounts" aria-label={t({ defaultMessage: 'What it may do' })}>
        <h2>{t({ defaultMessage: 'What it may do' })}</h2>
        {request.space.accounts.length === 0 ? <p className="muted">{t({ defaultMessage: 'The space has no accounts yet, so the program can’t do anything until you add one.' })}</p> : null}
        <ul className="consent-list">
          {request.space.accounts.map((row) => (
            <li key={row.account_id}>
              <strong className="record-email">{row.address}</strong>
              <span className="muted">{rightKeys(narrowed(row, narrowing)).map(rightText).join(' · ')}</span>
            </li>
          ))}
        </ul>
      </section>
      <CheckboxChoice
        label={t({ defaultMessage: 'Only read' })}
        description={t({ defaultMessage: 'It can read mail, calendars and contacts, but change and send nothing.' })}
        checked={readOnly}
        onCheckedChange={setReadOnly}
      />
      {canSend ? (
        <CheckboxChoice
          label={t({ defaultMessage: 'Never send' })}
          description={t({ defaultMessage: 'Everything the space allows, except sending mail.' })}
          checked={readOnly || noSend}
          disabled={readOnly}
          onCheckedChange={setNoSend}
        />
      ) : null}
      {error ? (
        <p className="form-error" role="alert">
          {error}
        </p>
      ) : null}
      <div className="form-actions">
        <Button disabled={answer.isPending} onClick={() => decide(false)}>
          {t({ defaultMessage: 'Deny' })}
        </Button>
        <Button data-variant="solid" disabled={answer.isPending} onClick={() => decide(true)}>
          {t({ defaultMessage: 'Allow' })}
        </Button>
      </div>
    </div>
  )
}

import type { Pins, TestPart, TestResults } from '../../shared/bridge/index.ts'
import { formatDate } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { checkText } from '../../shared/servertexts/index.ts'
import { CheckboxChoice, StatusBadge } from '../../shared/ui/index.ts'
import { formatFingerprint, needsTrust, pinOf, testParts } from './accountForm.ts'
import { partText } from './words.ts'

type Props = {
  results: TestResults
  hosts: Record<TestPart, string>
  pins: Partial<Pins>
  // Trusts (fingerprint) or stops trusting ("") the certificate of a part.
  onTrust: (pin: keyof Pins, fingerprint: string) => void
}

// The result of a connection test, part by part, in words; a certificate nobody vouches for can be trusted here.
export function TestResultsList({ results, hosts, pins, onTrust }: Props) {
  return (
    <ul className="record-list test-results" aria-label={t({ defaultMessage: 'Result of the connection test' })}>
      {testParts(results).map((part) => {
        const result = results[part]
        if (!result) return null
        const pin = pinOf(part)
        const cert = result.cert
        return (
          <li className="record-row" key={part}>
            <div className="record-main">
              <h3 className="record-title">
                {partText(part)} <StatusBadge tone={result.ok ? 'positive' : 'warning'}>{result.ok ? t({ defaultMessage: 'Works' }) : t({ defaultMessage: 'Doesn’t work' })}</StatusBadge>
              </h3>
              <p className="record-note muted record-email">{hosts[part]}</p>
              {result.ok ? (
                result.folders !== undefined ? (
                  <p className="record-note">{t({ defaultMessage: 'Signed in and found {count, plural, one {# folder} other {# folders}}.' }, { count: result.folders })}</p>
                ) : (
                  <p className="record-note">{t({ defaultMessage: 'Signed in.' })}</p>
                )
              ) : (
                <p className="record-note">{checkText(result.code, t({ defaultMessage: 'The connection failed.' }))}</p>
              )}
              {!result.ok && result.detail ? <p className="record-note muted">{t({ defaultMessage: 'The server said: {detail}' }, { detail: result.detail })}</p> : null}
              {needsTrust(result) && cert ? (
                <div className="cert">
                  <p className="record-note">
                    {t({ defaultMessage: 'Trust this certificate only if it is your own server’s, or your provider confirms the fingerprint.' })}
                  </p>
                  <dl className="cert-facts">
                    <dt>{t({ defaultMessage: 'Fingerprint' })}</dt>
                    <dd>
                      <code>{formatFingerprint(cert.fingerprint)}</code>
                    </dd>
                    <dt>{t({ defaultMessage: 'Issued for' })}</dt>
                    <dd>{cert.subject}</dd>
                    <dt>{t({ defaultMessage: 'Valid until' })}</dt>
                    <dd>{formatDate(cert.not_after)}</dd>
                  </dl>
                  <CheckboxChoice
                    label={t({ defaultMessage: 'I trust this certificate' })}
                    description={t({ defaultMessage: 'OwnBridge will accept exactly this certificate for this server, and no other. Test again afterwards.' })}
                    checked={pins[pin] === cert.fingerprint}
                    onCheckedChange={(on) => onTrust(pin, on ? cert.fingerprint : '')}
                  />
                </div>
              ) : null}
            </div>
          </li>
        )
      })}
    </ul>
  )
}

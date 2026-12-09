import type { Pins, Protocol, TestPart, TestResults } from '../../shared/bridge/index.ts'
import { formatDate } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { checkText } from '../../shared/servertexts/index.ts'
import { CheckboxChoice, StatusBadge } from '../../shared/ui/index.ts'
import { formatFingerprint, needsTrust, optionalPart, pinOf, testParts } from './accountForm.ts'
import { foundText, partText } from './words.ts'

type Props = {
  results: TestResults
  hosts: Record<TestPart, string>
  pins: Partial<Pins>
  // How the account's mail is reached: decides which parts are optional.
  protocol?: Protocol
  // Trusts (fingerprint) or stops trusting ("") the certificate of a part.
  onTrust: (pin: keyof Pins, fingerprint: string) => void
}

// The result of a connection test, part by part, in words; a certificate nobody vouches for can be trusted here.
export function TestResultsList({ results, hosts, pins, protocol = 'imap', onTrust }: Props) {
  return (
    <ul className="record-list test-results" aria-label={t({ defaultMessage: 'Result of the connection test' })}>
      {testParts(results).map((part) => {
        const result = results[part]
        if (!result) return null
        const pin = pinOf(part)
        const cert = result.cert
        // An optional part that fails only means the account lacks it.
        const optional = !result.ok && optionalPart(part, protocol)
        return (
          <li className="record-row" key={part}>
            <div className="record-main">
              <h3 className="record-title">
                {partText(part)}{' '}
                <StatusBadge tone={result.ok ? 'positive' : optional ? 'neutral' : 'warning'}>
                  {result.ok ? t({ defaultMessage: 'Works' }) : optional ? t({ defaultMessage: 'Not available' }) : t({ defaultMessage: 'Doesn’t work' })}
                </StatusBadge>
              </h3>
              <p className="record-note muted record-email">{hosts[part]}</p>
              {result.ok ? (
                result.folders !== undefined ? (
                  <p className="record-note">{foundText(part, result.folders)}</p>
                ) : (
                  <p className="record-note">{t({ defaultMessage: 'Signed in.' })}</p>
                )
              ) : (
                <p className="record-note">{checkText(result.code, t({ defaultMessage: 'The connection failed.' }))}</p>
              )}
              {optional ? (
                <p className="record-note muted">
                  {part === 'sieve'
                    ? t({ defaultMessage: 'Optional. Without it, AI programs can’t read or set the out-of-office reply.' })
                    : t({ defaultMessage: 'Optional. Mail goes through the incoming and outgoing mail servers.' })}
                </p>
              ) : null}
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

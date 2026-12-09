import type { Capabilities } from '../../shared/bridge/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { StatusBadge } from '../../shared/ui/index.ts'
import { capabilityItems } from './words.ts'

// What the account's servers offer besides mail, as the last connection test found it.
export function CapabilitiesList({ capabilities }: { capabilities: Capabilities | undefined }) {
  return (
    <ul className="record-list capabilities" aria-label={t({ defaultMessage: 'What the mail server offers' })}>
      {capabilityItems(capabilities).map((item) => (
        <li className="record-row" key={item.key}>
          <div className="record-main">
            <h3 className="record-title">
              {item.label}{' '}
              <StatusBadge tone={item.on ? 'positive' : 'neutral'}>{item.on ? t({ defaultMessage: 'Available' }) : t({ defaultMessage: 'Not available' })}</StatusBadge>
            </h3>
          </div>
        </li>
      ))}
    </ul>
  )
}

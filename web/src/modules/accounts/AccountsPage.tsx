import { Button } from '@ui-sdk/react/button'
import { errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { useAccounts } from '../../shared/bridge/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { EmptyState, ErrorState, LoadingState, PageHeader, Section, StatusBadge } from '../../shared/ui/index.ts'
import type { ModuleProps } from '../types.ts'
import './accounts.css'
import { AccountPage } from './AccountPage.tsx'
import { AddAccountPage } from './AddAccountPage.tsx'
import { accountProblem, accountState } from './words.ts'

export function AccountsPage({ segments }: ModuleProps) {
  if (segments[0] === 'new') return <AddAccountPage />
  if (segments[0]) return <AccountPage id={segments[0]} />
  return <AccountsList />
}

function AccountsList() {
  const accounts = useAccounts()
  usePageTitle(AREA.accounts)
  const add = (
    <Button data-variant="solid" render={<a href={hrefFor('accounts', 'new')} />}>
      {ADD.account}
    </Button>
  )
  return (
    <>
      <PageHeader title={AREA.accounts} description={t({ defaultMessage: 'The mail accounts OwnBridge connects to for you, with their calendars and contacts.' })} actions={add} />
      {accounts.status === 'pending' ? <LoadingState /> : null}
      {accounts.status === 'error' ? <ErrorState title={t({ defaultMessage: 'Couldn’t load the accounts' })} message={errorMessage(accounts.error)} onRetry={() => accounts.refetch()} /> : null}
      {accounts.status === 'success' && accounts.data.length === 0 ? (
        <EmptyState
          title={t({ defaultMessage: 'No accounts yet' })}
          description={t({ defaultMessage: 'Add the mail account you want AI programs to work with: from your provider or your own server.' })}
          action={add}
        />
      ) : null}
      {accounts.status === 'success' && accounts.data.length > 0 ? (
        <Section title={t({ defaultMessage: 'Your accounts' })}>
          <ul className="record-list" aria-label={AREA.accounts}>
            {accounts.data.map((account) => {
              const state = accountState(account)
              const problem = accountProblem(account)
              return (
                <li className="record-row" key={account.id}>
                  <div className="record-main">
                    <h3 className="record-title record-email">
                      <a href={hrefFor('accounts', account.id)}>{account.name}</a> <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
                    </h3>
                    <ul className="record-facts">
                      {account.name !== account.address ? <li className="record-email">{account.address}</li> : null}
                      {account.checked_at ? <li>{t({ defaultMessage: 'Tested {when}' }, { when: formatDateTime(account.checked_at) })}</li> : null}
                      {account.dav.calendar_url || account.dav.contacts_url ? <li>{t({ defaultMessage: 'With calendars and contacts' })}</li> : null}
                    </ul>
                    {problem ? <p className="record-note">{problem}</p> : null}
                  </div>
                  <div className="record-actions">
                    <Button render={<a href={hrefFor('accounts', account.id)} />}>
                      {t({ defaultMessage: 'Open' })}
                      <span className="visually-hidden"> {account.name}</span>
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

import { Button } from '@ui-sdk/react/button'
import { useState } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { activityKey, listActivity } from '../../shared/bridge/index.ts'
import { formatDateTime, isoTimestamp } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { keepPreviousData, useQuery } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState, PageHeader, Section } from '../../shared/ui/index.ts'
import { actionText } from './actions.ts'

const PAGE = 100

export function ActivityPage() {
  const [limit, setLimit] = useState(PAGE)
  const activity = useQuery({ queryKey: activityKey(limit), queryFn: () => listActivity(limit), placeholderData: keepPreviousData })
  usePageTitle(AREA.activity)
  return (
    <>
      <PageHeader title={AREA.activity} description={t({ defaultMessage: 'What you and your programs did, newest first. Mail content and passwords are never recorded.' })} />
      {activity.status === 'pending' ? <LoadingState /> : null}
      {activity.status === 'error' ? <ErrorState title={t({ defaultMessage: 'Couldn’t load the activity' })} message={errorMessage(activity.error)} onRetry={() => activity.refetch()} /> : null}
      {activity.status === 'success' && activity.data.length === 0 ? <EmptyState title={t({ defaultMessage: 'Nothing happened yet' })} /> : null}
      {activity.status === 'success' && activity.data.length > 0 ? (
        <Section title={t({ defaultMessage: 'Latest' })}>
          <ul className="record-list" aria-label={AREA.activity}>
            {activity.data.map((entry) => (
              <li className="record-row" key={entry.id}>
                <div className="record-main">
                  <h3 className="record-title">
                    {actionText(entry.action)}
                    {entry.target ? <span className="muted record-email"> · {entry.target}</span> : null}
                  </h3>
                  <ul className="record-facts">
                    <li>
                      <time dateTime={isoTimestamp(entry.at)}>{formatDateTime(entry.at)}</time>
                    </li>
                    {entry.actor ? <li className="record-email">{entry.actor}</li> : null}
                    {entry.detail ? <li>{entry.detail}</li> : null}
                  </ul>
                </div>
              </li>
            ))}
          </ul>
          {activity.data.length >= limit ? (
            <div className="form-actions">
              <Button disabled={activity.isFetching} onClick={() => setLimit(limit + PAGE)}>
                {t({ defaultMessage: 'Show more' })}
              </Button>
            </div>
          ) : null}
        </Section>
      ) : null}
    </>
  )
}

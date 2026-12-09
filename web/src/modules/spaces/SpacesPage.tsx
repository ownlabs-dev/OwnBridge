import { Button } from '@ui-sdk/react/button'
import { errorMessage } from '../../shared/api/index.ts'
import { ADD, AREA } from '../../shared/areas/index.ts'
import { useSpaces } from '../../shared/bridge/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { CopyField, EmptyState, ErrorState, LoadingState, PageHeader, Section, StatusBadge } from '../../shared/ui/index.ts'
import type { ModuleProps } from '../types.ts'
import { NewSpacePage } from './NewSpacePage.tsx'
import { SpacePage } from './SpacePage.tsx'
import { listedSpaces } from './spaces.ts'

export function SpacesPage({ segments }: ModuleProps) {
  if (segments[0] === 'new') return <NewSpacePage />
  if (segments[0]) return <SpacePage id={segments[0]} />
  return <SpacesList />
}

function SpacesList() {
  const spaces = useSpaces()
  usePageTitle(AREA.spaces)
  return (
    <>
      <PageHeader
        title={AREA.spaces}
        description={t({ defaultMessage: 'Each space has its own address for AI programs and decides what they may do with its accounts.' })}
        actions={
          <Button data-variant="solid" render={<a href={hrefFor('spaces', 'new')} />}>
            {ADD.space}
          </Button>
        }
      />
      {spaces.status === 'pending' ? <LoadingState /> : null}
      {spaces.status === 'error' ? <ErrorState title={t({ defaultMessage: 'Couldn’t load the spaces' })} message={errorMessage(spaces.error)} onRetry={() => spaces.refetch()} /> : null}
      {spaces.status === 'success' && listedSpaces(spaces.data).length === 0 ? (
        <EmptyState title={t({ defaultMessage: 'No spaces yet' })} description={t({ defaultMessage: 'Create a space to give AI programs some of your accounts.' })} />
      ) : null}
      {spaces.status === 'success' && listedSpaces(spaces.data).length > 0 ? (
        <Section title={t({ defaultMessage: 'Your spaces' })}>
          <ul className="record-list" aria-label={AREA.spaces}>
            {listedSpaces(spaces.data).map((space) => (
              <li className="record-row" key={space.id}>
                <div className="record-main">
                  <h3 className="record-title">
                    <a href={hrefFor('spaces', space.id)}>{space.name}</a> {space.kind === 'all' ? <StatusBadge tone="neutral">{t({ defaultMessage: 'Every account' })}</StatusBadge> : null}
                  </h3>
                  <CopyField value={space.url} what={t({ defaultMessage: 'address of {name}' }, { name: space.name })} />
                  <ul className="record-facts">
                    <li>{t({ defaultMessage: '{count, plural, =0 {No accounts} one {# account} other {# accounts}}' }, { count: space.accounts.length })}</li>
                    <li>{t({ defaultMessage: '{count, plural, =0 {No connected programs} one {# connected program} other {# connected programs}}' }, { count: space.accesses })}</li>
                  </ul>
                </div>
                <div className="record-actions">
                  <Button render={<a href={hrefFor('spaces', space.id)} />}>
                    {t({ defaultMessage: 'Open' })}
                    <span className="visually-hidden"> {space.name}</span>
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </Section>
      ) : null}
    </>
  )
}

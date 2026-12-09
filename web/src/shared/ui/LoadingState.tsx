import { t } from '../i18n/index.ts'

export function LoadingState({ label = t({ defaultMessage: 'Loading…' }) }: { label?: string }) {
  return (
    <div className="loading-state" role="status">
      <span className="spinner" aria-hidden="true" />
      {label}
    </div>
  )
}

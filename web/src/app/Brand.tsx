import { t } from '../shared/i18n/index.ts'

// OwnBridge's mark: a rounded square holding a bridge (a deck and an arch), drawn in the text colour so it follows
// the theme. The same shape as public/favicon.svg.
export function BrandMark() {
  return (
    <svg className="brand-mark" viewBox="0 0 32 32" aria-hidden="true" fill="currentColor">
      <path
        fillRule="evenodd"
        d="M11 2h10a9 9 0 0 1 9 9v10a9 9 0 0 1-9 9H11a9 9 0 0 1-9-9V11a9 9 0 0 1 9-9Zm-4 20h3v-3a6 6 0 0 1 12 0v3h3v-9H7v9Zm0-11h18V9H7v2Z"
      />
    </svg>
  )
}

// The product's name with its mark, on the sign-in screens and in the phone's top bar.
export function Brand({ href }: { href?: string }) {
  const content = (
    <>
      <BrandMark />
      <span className="brand-name">{t({ defaultMessage: 'OwnBridge', description: 'The product name' })}</span>
    </>
  )
  return href ? (
    <a className="brand" href={href}>
      {content}
    </a>
  ) : (
    <span className="brand">{content}</span>
  )
}

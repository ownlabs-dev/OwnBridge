import { toast } from '@ui-sdk/react/toast'
import { t } from '../i18n/index.ts'

export async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(t({ defaultMessage: 'Copied.' }))
  } catch {
    toast.error(t({ defaultMessage: "Couldn't copy. Select the text and copy it yourself." }))
  }
}

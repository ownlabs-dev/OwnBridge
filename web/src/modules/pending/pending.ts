import type { Pending, PendingAddress, PendingAttachment } from '../../shared/bridge/index.ts'

// Reading a waiting message as the server sends it, old form or new: every field after the subject may be missing.

// An address as a person reads it: "Ann Example <ann@example.com>", or the address alone.
export function addressText(address: PendingAddress): string {
  if (typeof address === 'string') return address
  const name = address.name?.trim()
  return name ? `${name} <${address.email}>` : address.email
}

export function addresses(list: PendingAddress[] | null | undefined): string[] {
  return (list ?? []).map(addressText).filter((text) => text !== '')
}

export function attachmentsOf(message: Pending): PendingAttachment[] {
  return message.attachments ?? []
}

// The text to show: the full text when the server sends it, else the start of it.
export function bodyOf(message: Pending): { text: string; full: boolean } {
  if (typeof message.text === 'string') return { text: message.text, full: true }
  return { text: message.preview ?? '', full: false }
}

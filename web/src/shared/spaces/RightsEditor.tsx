import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useId, useState, type FormEvent } from 'react'
import type { Account, SpaceAccount } from '../bridge/index.ts'
import { t } from '../i18n/index.ts'
import { SelectChoice, StatusBadge, SwitchChoice } from '../ui/index.ts'
import {
  addRecipients,
  LEVELS,
  problemsOf,
  removeRecipient,
  SEND_MODES,
  sendMode,
  withAccount,
  withoutAccount,
  withRow,
  withSendMode,
  type Draft,
} from './rights.ts'
import { levelText, sendModeText } from './words.ts'

type Props = {
  draft: Draft
  onChange: (draft: Draft) => void
  // Every account of the person, for names and for adding one.
  accounts: Account[]
  // The accounts saved in the space: the ones added since show who else will reach them.
  savedIds: string[]
  // How many programs and access keys use the space.
  accesses: number
  // The space of one account: its account can be neither added nor removed.
  fixed?: boolean
}

// The rights of every account in a space, one block per account, and adding or removing accounts. Changes stay
// in the draft until the page saves them.
export function RightsEditor({ draft, onChange, accounts, savedIds, accesses, fixed }: Props) {
  const nameOf = (row: SpaceAccount) => accounts.find((account) => account.id === row.account_id)?.name ?? row.address
  const missing = accounts.filter((account) => !draft.accounts.some((row) => row.account_id === account.id))

  return (
    <div className="rights">
      {!fixed && draft.accounts.length > 1 ? (
        <SelectChoice
          label={t({ defaultMessage: 'Default account' })}
          description={t({ defaultMessage: 'Used when a program doesn’t say which account it means.' })}
          value={draft.default_account_id ?? draft.accounts[0].account_id}
          options={draft.accounts.map((row) => ({ value: row.account_id, label: nameOf(row) }))}
          onValueChange={(id) => onChange({ ...draft, default_account_id: id })}
        />
      ) : null}
      {draft.accounts.length === 0 ? <p className="muted">{t({ defaultMessage: 'No accounts are in this space yet. Programs connected to it can’t do anything until you add one.' })}</p> : null}
      <ul className="rights-list">
        {draft.accounts.map((row) => (
          <AccountRights
            key={row.account_id}
            row={row}
            name={nameOf(row)}
            isDefault={!fixed && draft.accounts.length > 1 && draft.default_account_id === row.account_id}
            added={!savedIds.includes(row.account_id)}
            accesses={accesses}
            fixed={fixed}
            onChange={(next) => onChange(withRow(draft, next))}
            onRemove={() => onChange(withoutAccount(draft, row.account_id))}
          />
        ))}
      </ul>
      {!fixed && missing.length > 0 ? <AddAccount accounts={missing} onAdd={(account) => onChange(withAccount(draft, account))} /> : null}
    </div>
  )
}

function AddAccount({ accounts, onAdd }: { accounts: Account[]; onAdd: (account: Account) => void }) {
  const [chosen, setChosen] = useState(accounts[0].id)
  const account = accounts.find((candidate) => candidate.id === chosen) ?? accounts[0]
  return (
    <div className="rights-add">
      <SelectChoice
        label={t({ defaultMessage: 'Add an account to this space' })}
        value={account.id}
        options={accounts.map((candidate) => ({ value: candidate.id, label: candidate.name === candidate.address ? candidate.address : `${candidate.name} (${candidate.address})` }))}
        onValueChange={setChosen}
      />
      <Button onClick={() => onAdd(account)}>{t({ defaultMessage: 'Add to space' })}</Button>
    </div>
  )
}

type RowProps = {
  row: SpaceAccount
  name: string
  isDefault: boolean
  added: boolean
  accesses: number
  fixed?: boolean
  onChange: (row: SpaceAccount) => void
  onRemove: () => void
}

function AccountRights({ row, name, isDefault, added, accesses, fixed, onChange, onRemove }: RowProps) {
  const headingId = useId()
  const mode = sendMode(row)
  const problems = problemsOf(row)
  return (
    <li className="rights-account" aria-labelledby={headingId}>
      <div className="rights-head">
        <div className="rights-name">
          <h3 id={headingId}>{name}</h3>
          {name !== row.address ? <span className="muted record-email">{row.address}</span> : null}
          {isDefault ? <StatusBadge tone="neutral">{t({ defaultMessage: 'Default' })}</StatusBadge> : null}
        </div>
        {fixed ? null : (
          <Button data-variant="ghost" onClick={onRemove}>
            {t({ defaultMessage: 'Remove from space' })}
            <span className="visually-hidden"> {row.address}</span>
          </Button>
        )}
      </div>
      {added && accesses > 0 ? (
        <p className="notice" data-tone="warning" role="status">
          {t(
            { defaultMessage: '{count, plural, one {# connected program} other {# connected programs}} will also be able to use this account once you save.' },
            { count: accesses },
          )}
        </p>
      ) : null}
      <div className="rights-grid">
        <div className="rights-group">
          <h4>{t({ defaultMessage: 'Mail' })}</h4>
          <p className="rights-always">
            <span>{t({ defaultMessage: 'Read mail' })}</span>
            <span className="muted">{t({ defaultMessage: 'Always' })}</span>
          </p>
          <SwitchChoice
            label={t({ defaultMessage: 'Write drafts' })}
            description={t({ defaultMessage: 'Save and delete drafts in the drafts folder.' })}
            checked={row.drafts}
            onCheckedChange={(drafts) => onChange({ ...row, drafts })}
          />
          <SwitchChoice
            label={t({ defaultMessage: 'Organise mail' })}
            description={t({ defaultMessage: 'Mark, move and delete messages; create, rename and delete folders.' })}
            checked={row.organise}
            onCheckedChange={(organise) => onChange({ ...row, organise })}
          />
        </div>
        <div className="rights-group">
          <h4>{t({ defaultMessage: 'Sending' })}</h4>
          <SelectChoice
            label={t({ defaultMessage: 'Send mail' })}
            value={mode}
            options={SEND_MODES.map((value) => ({ value, label: sendModeText(value) }))}
            onValueChange={(next) => onChange(withSendMode(row, next))}
          />
          <SwitchChoice
            label={t({ defaultMessage: 'Ask me before sending' })}
            description={t({ defaultMessage: 'Every message waits under Waiting messages until you send or discard it. Unanswered messages are discarded after 24 hours.' })}
            checked={row.send && row.confirm}
            disabled={!row.send}
            onCheckedChange={(confirm) => onChange({ ...row, confirm })}
          />
          {mode === 'allowlist' ? (
            <RecipientsEditor list={row.allowed_recipients} empty={problems.includes('allowlist_empty')} onChange={(allowed_recipients) => onChange({ ...row, allowed_recipients })} />
          ) : null}
        </div>
        <div className="rights-group">
          <h4>{t({ defaultMessage: 'Calendars and contacts' })}</h4>
          <SelectChoice
            label={t({ defaultMessage: 'Calendars' })}
            value={row.calendar}
            options={LEVELS.map((value) => ({ value, label: levelText(value) }))}
            onValueChange={(calendar) => onChange({ ...row, calendar })}
          />
          <SelectChoice
            label={t({ defaultMessage: 'Contacts' })}
            value={row.contacts}
            options={LEVELS.map((value) => ({ value, label: levelText(value) }))}
            onValueChange={(contacts) => onChange({ ...row, contacts })}
          />
        </div>
      </div>
    </li>
  )
}

function RecipientsEditor({ list, empty, onChange }: { list: string[]; empty: boolean; onChange: (list: string[]) => void }) {
  const [typed, setTyped] = useState('')
  const [error, setError] = useState<string | null>(null)

  function add(event?: FormEvent) {
    event?.preventDefault()
    const result = addRecipients(list, typed)
    if (result.error === 'invalid') {
      setError(t({ defaultMessage: 'Enter addresses like ann@example.com, or a whole domain like @example.com.' }))
      return
    }
    if (result.error === 'duplicate') {
      setError(t({ defaultMessage: 'That is on the list already.' }))
      return
    }
    onChange(result.list)
    setTyped('')
    setError(null)
  }

  return (
    <div className="recipients">
      <Field name="recipients" invalid={error ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Allowed recipients' })}</FieldLabel>
        <div className="recipients-input">
          <Input
            value={typed}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder={t({ defaultMessage: 'ann@example.com or @example.com' })}
            onValueChange={(value) => {
              setTyped(value)
              setError(null)
            }}
            onKeyDown={(event) => {
              if (event.key === 'Enter') add(event)
            }}
          />
          <Button onClick={() => add()}>{t({ defaultMessage: 'Add', description: 'Adds a recipient to the list' })}</Button>
        </div>
        <FieldDescription>{t({ defaultMessage: 'Addresses, or a whole domain with @ in front. Programs may send only to these.' })}</FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      {empty ? (
        <p className="notice" data-tone="warning">
          {t({ defaultMessage: 'The list is empty, so programs can’t send to anyone yet.' })}
        </p>
      ) : null}
      {list.length > 0 ? (
        <ul className="recipient-chips" aria-label={t({ defaultMessage: 'Allowed recipients' })}>
          {list.map((pattern) => (
            <li key={pattern} className="recipient-chip">
              <span>{pattern}</span>
              <button
                type="button"
                className="recipient-remove"
                aria-label={t({ defaultMessage: 'Remove {pattern}', description: 'Removes an allowed recipient from the list' }, { pattern })}
                onClick={() => onChange(removeRecipient(list, pattern))}
              >
                ×
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}

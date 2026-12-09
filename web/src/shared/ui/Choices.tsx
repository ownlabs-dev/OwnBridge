import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import type { ReactNode } from 'react'

type Toggle = {
  label: string
  description?: ReactNode
  checked: boolean
  disabled?: boolean
  onCheckedChange: (checked: boolean) => void
}

// A setting that is on or off, with its label and an explanation beside the switch.
export function SwitchChoice({ label, description, checked, disabled, onCheckedChange }: Toggle) {
  return (
    <Field className="choice" disabled={disabled}>
      <Switch checked={checked} disabled={disabled} onCheckedChange={(next) => onCheckedChange(next === true)}>
        <SwitchThumb />
      </Switch>
      <div className="choice-text">
        <FieldLabel>{label}</FieldLabel>
        {description ? <FieldDescription>{description}</FieldDescription> : null}
      </div>
    </Field>
  )
}

// One of several things to pick (or a yes/no inside a form that is saved as a whole).
export function CheckboxChoice({ label, description, checked, disabled, onCheckedChange }: Toggle) {
  return (
    <Field className="choice" disabled={disabled}>
      <Checkbox checked={checked} disabled={disabled} onCheckedChange={(next) => onCheckedChange(next === true)}>
        <CheckboxIndicator />
      </Checkbox>
      <div className="choice-text">
        <FieldLabel>{label}</FieldLabel>
        {description ? <FieldDescription>{description}</FieldDescription> : null}
      </div>
    </Field>
  )
}

type Option<T extends string> = { value: T; label: string }

type SelectChoiceProps<T extends string> = {
  label: string
  description?: ReactNode
  value: T
  options: Option<T>[]
  disabled?: boolean
  onValueChange: (value: T) => void
}

// One of a few values, picked from a list.
export function SelectChoice<T extends string>({ label, description, value, options, disabled, onValueChange }: SelectChoiceProps<T>) {
  return (
    <Field className="select-choice" disabled={disabled}>
      <FieldLabel>{label}</FieldLabel>
      <Select
        items={options}
        value={value}
        disabled={disabled}
        onValueChange={(next) => {
          const option = options.find((candidate) => candidate.value === next)
          if (option) onValueChange(option.value)
        }}
      >
        <SelectTrigger>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {options.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {description ? <FieldDescription>{description}</FieldDescription> : null}
    </Field>
  )
}

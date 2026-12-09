import { commandName } from './rights.ts'

// The commands that add a space's address with a key to a program. Technical on purpose: people paste them.
export function claudeCommand(name: string, url: string, key: string): string {
  return `claude mcp add --transport http ${commandName(name)} ${url} --header "Authorization: Bearer ${key}"`
}

export function headerLine(key: string): string {
  return `Authorization: Bearer ${key}`
}

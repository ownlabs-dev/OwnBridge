// The id of a program's request to connect, from #/connect/<id>.
export function consentId(segments: string[]): string | null {
  return segments[0] === 'connect' && segments[1] ? segments[1] : null
}

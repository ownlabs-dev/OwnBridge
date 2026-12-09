// Helpers for tests that render to markup (react-dom/server): what a person reads on the page.

const ENTITIES: Record<string, string> = { '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#x27;': "'", '&nbsp;': ' ' }

/** The text of rendered markup, tags dropped and spaces collapsed, as a person reads it. */
export function textOf(html: string): string {
  return html
    .replace(/<[^>]+>/g, ' ')
    .replace(/&(amp|lt|gt|quot|#x27|nbsp);/g, (entity) => ENTITIES[entity])
    .replace(/\s+/g, ' ')
    .trim()
}

/** The labels of the buttons in rendered markup, without the words only screen readers hear. */
export function buttonsOf(html: string): string[] {
  return [...html.matchAll(/<button[^>]*>([\s\S]*?)<\/button>/g)].map((match) =>
    textOf(match[1].replace(/<span class="visually-hidden">[\s\S]*?<\/span>/g, '')),
  )
}

export type HeaderRow = [name: string, value: string]
export const MAX_UPSTREAM_HEADERS = 64

const token = /^[!#$%&'*+.^_`|~0-9a-z-]+$/i
const control = /[\x00-\x1f\x7f]/
const encoder = new TextEncoder()

// Match the server's ASCII-space trimming, preserving non-ASCII values.
function trimSpaces(text: string): string {
  let start = 0, end = text.length
  while (text[start] === ' ') start++
  while (text[end - 1] === ' ') end--
  return text.slice(start, end)
}

// Keep incomplete and duplicate rows in the editor. Building a map first would
// silently replace values before we have a chance to report a duplicate.
export function prepareUpstreamHeaders(rows: HeaderRow[], saved: Record<string, string>) {
  const previous = new Map(Object.entries(saved).map(([name, value]) => [name.toLowerCase(), value]))
  const seen = new Set<string>()
  const entries: HeaderRow[] = []
  let changed = previous.size !== rows.length

  for (const [index, [rawName, rawValue]] of rows.entries()) {
    const name = trimSpaces(rawName)
    const value = trimSpaces(rawValue)
    const key = name.toLowerCase()
    if (index >= MAX_UPSTREAM_HEADERS) return { error: 'tooMany', index }
    if (control.test(rawName) || !token.test(name) || name.length > 128) return { error: 'invalidName', index }
    if (seen.has(key)) return { error: 'duplicate', index }
    if (!value || control.test(rawValue) || encoder.encode(value).length > 8192) return { error: 'invalidValue', index }
    seen.add(key)
    entries.push([name, value])
    if (previous.get(key) !== value) changed = true
  }
  // Omit unchanged headers from unrelated settings saves. An empty object is
  // an explicit request to clear every previously configured override.
  return { overrides: changed ? Object.fromEntries(entries) : undefined }
}

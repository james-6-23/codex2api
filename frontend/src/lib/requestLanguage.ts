// Tells the backend which UI language is active so server-generated error and
// status messages come back translated. The header is only attached to
// same-origin requests; third-party URLs are never touched.
export const REQUEST_LANGUAGE_HEADER = 'X-Codex-Lang'

export function isSameOriginRequest(input: RequestInfo | URL, origin: string): boolean {
  const raw = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
  try {
    return new URL(raw, origin).origin === origin
  } catch {
    return false
  }
}

export function withRequestLanguage(
  input: RequestInfo | URL,
  init: RequestInit | undefined,
  language: string,
  origin: string,
): RequestInit | undefined {
  if (!language || !isSameOriginRequest(input, origin)) return init
  const base = init?.headers ?? (typeof Request !== 'undefined' && input instanceof Request ? input.headers : undefined)
  const headers = new Headers(base)
  if (headers.has(REQUEST_LANGUAGE_HEADER)) return init
  headers.set(REQUEST_LANGUAGE_HEADER, language)
  return { ...init, headers }
}

export function installRequestLanguage(getLanguage: () => string): void {
  if (typeof window === 'undefined' || typeof window.fetch !== 'function') return
  const nativeFetch = window.fetch.bind(window)
  window.fetch = (input: RequestInfo | URL, init?: RequestInit) =>
    nativeFetch(input, withRequestLanguage(input, init, getLanguage(), window.location.origin))
}

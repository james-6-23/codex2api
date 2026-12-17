export const MAX_IP_ALLOW_RULES = 128

export function ipAllowFromAPIKey(rules?: string[]): string {
  return (rules ?? []).join('\n')
}

function splitIPAllow(value: string): string[] {
  return value.split(/[,，\r\n]/).map((rule) => rule.trim()).filter(Boolean)
}

export function ipAllowChanged(value: string, original: string): boolean {
  if (value.trim() === original) return false
  // A change of separators alone must not resubmit a stale list. Keep invalid
  // separator-only input dirty so that saving it shows an error.
  const rules = splitIPAllow(value)
  return !rules.length || ipAllowFromAPIKey(rules) !== original
}

export function ipAllowToPayload(
  value: string,
  previous?: string[] | string,
  translate: (key: string, options?: Record<string, unknown>) => string = (key) => key,
): string[] | undefined {
  // Omit unchanged rules on unrelated edits. Only an explicitly cleared field removes a restriction.
  const original = typeof previous === 'string' ? previous : ipAllowFromAPIKey(previous)
  if (!ipAllowChanged(value, original)) return undefined
  if (!value.trim()) return []

  // Keep IPv6 intact. The server validates addresses and canonicalizes CIDRs.
  const rules = splitIPAllow(value)
  if (!rules.length) throw new Error(translate('apiKeys.limits.ipAllowInvalid'))
  if (rules.length > MAX_IP_ALLOW_RULES) {
    throw new Error(translate('apiKeys.limits.ipAllowTooMany', { max: MAX_IP_ALLOW_RULES }))
  }
  return rules
}

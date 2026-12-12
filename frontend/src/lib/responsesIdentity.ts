import type { AccountRow } from '../types'

type ResponsesIdentitySettings = Pick<
  AccountRow,
  'responses_identity_mode' | 'codex_client_metadata_mode' | 'codex_passthrough_mode'
>

/** Keep legacy defaults and preserve inactive Codex options when editing Standard API accounts. */
export function responsesIdentitySettingsFromAccount(
  account: ResponsesIdentitySettings = {},
): Required<ResponsesIdentitySettings> {
  return {
    responses_identity_mode: account.responses_identity_mode ?? 'codex',
    codex_client_metadata_mode: account.codex_client_metadata_mode ?? 'auto',
    codex_passthrough_mode: account.codex_passthrough_mode ?? 'off',
  }
}

export function isCustomResponsesRelay(baseURL: string): boolean {
  try {
    const { hostname, protocol } = new URL(baseURL)
    const host = hostname.replace(/\.+$/, '')
    return (protocol === 'http:' || protocol === 'https:') && !!host &&
      !/(^|\.)(openai|chatgpt)\.com$/.test(host)
  } catch {
    return false
  }
}

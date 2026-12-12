import assert from 'node:assert/strict'
import test from 'node:test'

import { responsesIdentitySettingsFromAccount, isCustomResponsesRelay } from './responsesIdentity.ts'

test('new and legacy account forms retain the Codex-compatible defaults', () => {
  const expected = {
    responses_identity_mode: 'codex',
    codex_client_metadata_mode: 'auto',
    codex_passthrough_mode: 'off',
  }
  assert.deepEqual(responsesIdentitySettingsFromAccount(), expected)
  assert.deepEqual(responsesIdentitySettingsFromAccount({}), expected)
  assert.deepEqual(
    responsesIdentitySettingsFromAccount({ codex_passthrough_mode: 'always' }),
    { ...expected, codex_passthrough_mode: 'always' },
  )
})

test('Standard API settings survive save and reload without clearing inactive Codex options', () => {
  const saved = {
    responses_identity_mode: 'api',
    codex_client_metadata_mode: 'always',
    codex_passthrough_mode: 'auto',
  }
  const form = responsesIdentitySettingsFromAccount(saved)
  const payload = JSON.parse(JSON.stringify(form))
  const reloaded = responsesIdentitySettingsFromAccount(payload)
  assert.deepEqual(reloaded, saved)
  assert.deepEqual(saved, payload)

  const codexForm = { ...reloaded, responses_identity_mode: 'codex' }
  assert.deepEqual(
    responsesIdentitySettingsFromAccount(JSON.parse(JSON.stringify(codexForm))),
    { ...saved, responses_identity_mode: 'codex' },
  )
})

test('relay billing override only appears for custom HTTP(S) hosts', () => {
  for (const url of ['', 'not a URL', 'https://API.OpenAI.com.:443/v1', 'https://eu.api.openai.com', 'https://chatgpt.com/backend-api', 'ftp://relay.example']) {
    assert.equal(isCustomResponsesRelay(url), false, url)
  }
  assert.equal(isCustomResponsesRelay('https://relay.example/v1'), true)
  assert.equal(isCustomResponsesRelay('http://localhost:3000'), true)
})

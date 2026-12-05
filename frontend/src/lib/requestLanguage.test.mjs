import test from 'node:test'
import assert from 'node:assert/strict'
import { REQUEST_LANGUAGE_HEADER, isSameOriginRequest, withRequestLanguage } from './requestLanguage.ts'

const ORIGIN = 'https://panel.example.com'

test('same-origin detection covers relative and absolute URLs', () => {
  assert.equal(isSameOriginRequest('/api/admin/health', ORIGIN), true)
  assert.equal(isSameOriginRequest(`${ORIGIN}/v1/models`, ORIGIN), true)
  assert.equal(isSameOriginRequest(new URL('/api/x', ORIGIN), ORIGIN), true)
  assert.equal(isSameOriginRequest('https://api.github.com/repos', ORIGIN), false)
})

test('adds the language header to same-origin requests and keeps existing headers', () => {
  const init = withRequestLanguage('/api/admin/accounts', { method: 'POST', headers: { 'X-Admin-Key': 'k' } }, 'en', ORIGIN)
  const headers = new Headers(init.headers)
  assert.equal(headers.get(REQUEST_LANGUAGE_HEADER), 'en')
  assert.equal(headers.get('X-Admin-Key'), 'k')
  assert.equal(init.method, 'POST')
})

test('never sends the header to third-party origins or overrides an explicit value', () => {
  const external = { headers: { Accept: 'application/json' } }
  assert.equal(withRequestLanguage('https://api.github.com/x', external, 'en', ORIGIN), external)
  const explicit = { headers: { [REQUEST_LANGUAGE_HEADER]: 'ja' } }
  assert.equal(withRequestLanguage('/api/admin/x', explicit, 'en', ORIGIN), explicit)
})

import assert from 'node:assert/strict'
import test from 'node:test'
import { ipAllowChanged, ipAllowFromAPIKey, ipAllowToPayload, MAX_IP_ALLOW_RULES } from './apiKeyIPAllow.ts'

test('IP allowlist accepts comma-separated addresses and multiline IPv4/IPv6 CIDRs', () => {
  const rules = ['192.0.2.10', '198.51.100.0/24', '2001:db8::1', '2001:db8:42::/48']
  assert.deepEqual(ipAllowToPayload(' 192.0.2.10, 198.51.100.0/24\r\n\n2001:db8::1，2001:db8:42::/48, '), rules)
  assert.equal(ipAllowFromAPIKey(rules), rules.join('\n'))
})

test('unrelated edits omit the allowlist and clearing an existing restriction sends []', () => {
  const previous = ['192.0.2.10', '2001:db8::/48']
  const patch = (value) => JSON.stringify({ ip_allow: previous, ...{ ip_allow: ipAllowToPayload(value, previous) } })
  assert.equal(ipAllowFromAPIKey(undefined), '')
  assert.equal(ipAllowToPayload(''), undefined)
  assert.equal(patch(ipAllowFromAPIKey(previous)), '{}')
  assert.equal(patch('192.0.2.10， 2001:db8::/48,\n'), '{}')
  assert.equal(patch('  \n'), '{"ip_allow":[]}')
  assert.equal(patch('203.0.113.0/24'), '{"ip_allow":["203.0.113.0/24"]}')
})

test('IP allowlist edit detection distinguishes formatting, removal, and malformed input', () => {
  const original = '192.0.2.1\n2001:db8::/48'
  assert.equal(ipAllowChanged('192.0.2.1, 2001:db8::/48', original), false)
  assert.equal(ipAllowChanged('192.0.2.1', original), true)
  assert.equal(ipAllowChanged('\n', original), true)
  assert.equal(ipAllowChanged(' ,，', ''), true)
  assert.equal(ipAllowChanged(' ', ''), false)
})

test('invalid input cannot silently clear all rules or discard an address before server validation', () => {
  assert.throws(() => ipAllowToPayload(' ,，\n', ['192.0.2.1']), /ipAllowInvalid/)
  assert.deepEqual(ipAllowToPayload('::1, invalid'), ['::1', 'invalid'])
})

test('IP allowlist accepts 128 entries and rejects an oversized list without truncating it', () => {
  assert.equal(MAX_IP_ALLOW_RULES, 128)
  const rules = Array.from({ length: MAX_IP_ALLOW_RULES }, (_, i) => `192.0.2.${i + 1}`)
  assert.deepEqual(ipAllowToPayload(rules.join('\n')), rules)
  assert.throws(() => ipAllowToPayload([...rules, '::1'].join(',')), /ipAllowTooMany/)
})

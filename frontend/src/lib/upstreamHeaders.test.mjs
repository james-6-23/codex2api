import assert from 'node:assert/strict'
import test from 'node:test'
import { prepareUpstreamHeaders } from './upstreamHeaders.ts'

test('upstream headers keep the full map on edits, clear explicitly and omit unchanged settings', () => {
  const saved = { 'X-Pool': 'blue', 'X-Region': 'east' }
  const unchanged = [['x-REGION', 'east '], [' X-Pool ', 'blue']]
  assert.equal(prepareUpstreamHeaders(unchanged, saved).overrides, undefined)
  assert.deepEqual(prepareUpstreamHeaders([...unchanged, [' X-Extra ', '  a:b c ']], saved).overrides,
    { 'x-REGION': 'east', 'X-Pool': 'blue', 'X-Extra': 'a:b c' })
  assert.deepEqual(prepareUpstreamHeaders([['X-Pool', 'red']], saved).overrides, { 'X-Pool': 'red' })
  assert.deepEqual(prepareUpstreamHeaders([], saved).overrides, {})
  assert.equal(prepareUpstreamHeaders([], {}).overrides, undefined)
  assert.equal(prepareUpstreamHeaders([['X-A', '\u00a0a']], { 'X-A': '\u00a0a' }).overrides, undefined)
})

test('upstream header editor rejects case-insensitive duplicates before building a map', () => {
  for (const duplicate of ['X-Name', 'x-naME ']) {
    assert.deepEqual(prepareUpstreamHeaders([['X-Name', 'a'], [duplicate, 'b']], {}), {
      error: 'duplicate', index: 1,
    })
  }
})

test('upstream header editor checks HTTP names, controls and byte limits', () => {
  for (const name of ['', 'X A', 'X:A', 'X-A\r', 'X-A\t', 'X'.repeat(129)]) {
    assert.equal(prepareUpstreamHeaders([[name, 'value']], {}).error, 'invalidName')
  }
  for (const value of ['  ', 'a\nb', '\tvalue', 'a\x7f', 'a\0', '界'.repeat(2731)]) {
    assert.equal(prepareUpstreamHeaders([['X-A', value]], {}).error, 'invalidValue')
  }
  const rows = Array.from({ length: 64 }, (_, i) => ['X-' + i, 'value'])
  rows[0] = ['X'.repeat(128), 'a'.repeat(8192)]
  assert.equal(prepareUpstreamHeaders(rows, {}).error, undefined)
  assert.equal(prepareUpstreamHeaders([...rows, ['X-65', 'v']], {}).error, 'tooMany')
})

import assert from 'node:assert/strict'
import test from 'node:test'
import { syncedModelDraft } from './codexModelAllowlists.ts'

test('preview keeps local and manual models while merging the fetched list', () => {
  assert.deepEqual(syncedModelDraft(['manual'], ['manual', 'draft'], ['MANUAL', 'new'], false),
    ['manual', 'draft', 'new'])
})

test('a persisted sync removes revoked models and reapplies only pending edits', () => {
  const original = ['revoked', 'untouched', 'removed locally']
  const draft = ['revoked', 'untouched', 'new local']
  const fetched = ['new upstream', 'UNTOUCHED', 'REMOVED LOCALLY']
  assert.deepEqual(syncedModelDraft(original, draft, fetched, true),
    ['new upstream', 'UNTOUCHED', 'new local'])
  assert.deepEqual(syncedModelDraft(original, original, fetched, true), fetched)
})

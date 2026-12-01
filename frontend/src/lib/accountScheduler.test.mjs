import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { api } from '../api.ts'
import { saveAccountScheduler, schedulerAPIKeyOptions } from './accountScheduler.ts'

const accounts = readFileSync(new URL('../pages/Accounts.tsx', import.meta.url), 'utf8')
const originalKeyIDs = [3, 7]
const listedKey = { id: 7, name: 'Listed key', key: 'masked-fixture' }

function editor(t, overrides = {}) {
  // Run the page's real Save handlers and API serializer without loading React/TSX.
  assert.match(accounts, /onClick=\{\(\) => void handleSaveAccountEditor\(\)\}/)
  const handlers = accounts.match(/(  const handleSaveScheduler = async \(\) => \{[\s\S]+?)\n  const reloadGroups =/)
  assert.ok(handlers, 'the Accounts save handlers must be present')
  const writes = []
  const closed = []
  const submitting = []
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null } })
  t.after(() => {
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else delete globalThis.localStorage
  })
  t.mock.method(globalThis, 'fetch', async (url, { method, body }) => {
    assert.equal(url, '/api/admin/accounts/42/scheduler')
    assert.equal(method, 'PATCH')
    writes.push(JSON.parse(body))
    return Response.json({})
  })
  const save = runInNewContext(`${handlers[1]}\nhandleSaveAccountEditor`, {
    api, saveAccountScheduler, originalAPIKeyIDs: originalKeyIDs,
    editingAccount: { id: 42, allowed_api_key_ids: originalKeyIDs }, editTab: 'scheduler',
    editSubmitting: false, schedulerEditorRequest: { current: 0 },
    apiKeys: [listedKey], editAPIKeyDraft: null,
    // Kept to exercise the unmodified baseline handler with the same fixture.
    allowedAPIKeySelection: [listedKey.id],
    scoreInputInvalid: false, concurrencyInputInvalid: false,
    editAutoPause5hThresholdInvalid: false, editAutoPause7dThresholdInvalid: false,
    editDispatchCountLimitInvalid: false, editSchedulerPriorityInvalid: false,
    scoreMode: 'default', concurrencyMode: 'default', skipWarmTier: false, keepConcurrencyOnDegrade: false,
    editProxyUrl: '', editTags: [], editGroupIds: [],
    editAutoPause5hThresholdInput: '', editAutoPause7dThresholdInput: '',
    editAutoPause5hDisabled: false, editAutoPause7dDisabled: false,
    editIgnoreUsageLimitStatusMode: 'inherit', editDispatchCountLimitInput: '', editSchedulerPriorityInput: '12',
    editCustomHeadersText: '', parseCustomHeadersText: () => ({ ok: true, value: {} }),
    isOAuthAccount: () => false, isCodexOfficialAccount: () => false,
    accountGroupChanges: () => ({}), percentThresholdInputToRatio: () => null,
    dispatchCountLimitInputToValue: () => null, schedulerPriorityInputToValue: Number,
    t: key => key, getErrorMessage: String,
    showToast: (msg, type) => { if (type === 'error') assert.fail(msg) },
    confirm: async () => assert.fail('unexpected clear confirmation'),
    setEditSubmitting: value => submitting.push(value),
    reload: async () => {}, reloadGroups: async () => {}, closeSchedulerEditor: value => closed.push(value),
    ...overrides,
  })
  return { save, writes, closed, submitting }
}

test('Accounts priority save omits untouched allowlists with unavailable or incomplete directories', async t => {
  for (const [name, apiKeys] of [['unavailable', null], ['incomplete', [listedKey]], ['empty', []]]) {
    await t.test(name, async t => {
      const { save, writes } = editor(t, { apiKeys, allowedAPIKeySelection: apiKeys?.map(key => key.id) ?? [] })
      await save()
      assert.equal(writes.length, 1)
      assert.equal(writes[0].scheduler_priority, 12)
      assert.equal(Object.hasOwn(writes[0], 'allowed_api_key_ids'), false)
    })
  }
})

test('Accounts offers all saved IDs after the directory arrives and omits unchanged selections', async t => {
  assert.deepEqual(schedulerAPIKeyOptions([listedKey], originalKeyIDs), [listedKey, { id: 3 }])
  const { save, writes } = editor(t, { editAPIKeyDraft: [7, 3] })
  await save()
  assert.equal(writes.length, 1)
  assert.equal(Object.hasOwn(writes[0], 'allowed_api_key_ids'), false)
})

test('Accounts preserves an unlisted key when another key is explicitly removed', async t => {
  const { save, writes } = editor(t, { editAPIKeyDraft: [3] })
  await save()
  assert.deepEqual(writes.map(write => write.allowed_api_key_ids), [[3]])
})

test('Accounts writes no PATCH while confirming or on cancel; confirmation explicitly sends []', async t => {
  const firstConfirmation = Promise.withResolvers()
  const confirmed = []
  const { save, writes, closed, submitting } = editor(t, {
    editAPIKeyDraft: [],
    confirm: options => {
      confirmed.push(options.description)
      return confirmed.length === 1 ? firstConfirmation.promise : Promise.resolve(true)
    },
  })
  const pending = save()
  assert.deepEqual(confirmed, ['accounts.allowedAPIKeysClearConfirm'])
  assert.deepEqual(writes, [])
  assert.deepEqual(submitting, [true])
  firstConfirmation.resolve(false)
  await pending
  assert.deepEqual(writes, [])
  assert.deepEqual(closed, [])
  assert.deepEqual(submitting, [true, false])

  await save()
  assert.equal(confirmed.length, 2)
  assert.deepEqual(writes.map(write => write.allowed_api_key_ids), [[]])
  assert.deepEqual(closed, [true])
})

import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { chromium } from 'playwright'

const root = fileURLToPath(new URL('../', import.meta.url))
const entry = 'virtual:account-scheduler-test'
let browser, script, css

before(async () => {
  const result = await build({
    configFile: false, root, logLevel: 'silent',
    plugins: [react(), tailwindcss(), {
      name: 'account-scheduler-test', enforce: 'pre',
      resolveId(id) { if (id === entry) return '\0' + entry },
      load(id) {
        if (id !== '\0' + entry) return
        const fromRoot = file => JSON.stringify(path.join(root, 'src', file))
        return `import React from 'react'; import {createRoot} from 'react-dom/client';
          import {MemoryRouter} from 'react-router-dom';
          import Accounts from ${fromRoot('pages/Accounts.tsx')};
          import {ToastProvider} from ${fromRoot('components/ToastProvider.tsx')};
          import {VisibleChannelsProvider} from ${fromRoot('visibleChannels.tsx')};
          import ${fromRoot('i18n.ts')}; import ${fromRoot('index.css')};
          const h = React.createElement;
          createRoot(document.getElementById('root')).render(h(MemoryRouter, null,
            h(VisibleChannelsProvider, null, h(ToastProvider, null, h(Accounts)))));`
      },
    }],
    resolve: { alias: { '@': path.join(root, 'src') } },
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, minify: false, rolldownOptions: { input: entry }, lib: { entry, formats: ['iife'], name: 'AccountSchedulerTest' } },
  })
  const bundle = Array.isArray(result) ? result[0] : result
  script = bundle.output.find(item => item.type === 'chunk').code
  css = bundle.output.filter(item => item.type === 'asset' && item.fileName.endsWith('.css')).map(item => item.source).join('\n')
  browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_PATH || undefined, args: ['--no-sandbox'] })
})
after(async () => { await browser?.close() })

async function fixture(t, directory = 'ready') {
  const page = await browser.newPage({ viewport: { width: 1500, height: 1000 } })
  page.setDefaultTimeout(5000)
  t.after(() => page.close())
  const errors = [], writes = []
  page.on('pageerror', error => errors.push(error.message))
  t.after(() => assert.deepEqual(errors, []))
  const row = { id: 42, email: 'scheduler@example.test', name: 'Scheduler fixture', status: 'active', enabled: true,
    health_tier: 'healthy', group_ids: [], tags: [], created_at: '2026-01-01T00:00:00Z' }
  const keys = [{ id: 7, name: 'Listed key', key: 'masked-fixture' }]
  const pendingKeys = Promise.withResolvers()
  t.after(() => pendingKeys.resolve())
  await page.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== 'http://accounts.test') return route.abort()
    switch (url.pathname) {
      case '/': return route.fulfill({ contentType: 'text/html', body: '<!doctype html><div id="root"></div>' })
      case '/api/admin/accounts': return route.fulfill({ json: { accounts: [row], total: 1, page: 1, page_size: 20,
        stats_state: 'ready', summary: { total: 1, normal: 1, healthy: 1 }, facets: { tags: [], email_domains: [] } } })
      case '/api/admin/accounts/42': return route.fulfill({ json: { ...row, allowed_api_key_ids: [3, 7], detail_loaded: true } })
      case '/api/admin/accounts/42/scheduler':
        assert.equal(route.request().method(), 'PATCH')
        writes.push(route.request().postDataJSON())
        return route.fulfill({ json: {} })
      case '/api/admin/keys':
        if (directory === 'failed') return route.fulfill({ status: 503, json: {} })
        if (directory === 'late') await pendingKeys.promise
        return route.fulfill({ json: { keys } })
      case '/api/admin/settings/visible-channels': return route.fulfill({ json: { channels: ['codex'] } })
      case '/api/admin/account-groups': return route.fulfill({ json: { groups: [] } })
      case '/api/admin/proxies': return route.fulfill({ json: { proxies: [] } })
      case '/api/admin/accounts/page-stats': return route.fulfill({ json: { stats: {} } })
      case '/api/admin/accounts/live': return route.fulfill({ json: { accounts: {} } })
      default: return route.fulfill({ json: {} })
    }
  })
  await page.goto('http://accounts.test/')
  await page.evaluate(() => {
    localStorage.setItem('lang', 'zh')
    localStorage.setItem('codex2api:accounts:view-mode', 'table')
    localStorage.setItem('codex2api:accounts:page-mode', 'pool')
    localStorage.setItem('codex2api:accounts:analysis-visible', 'false')
  })
  await page.addStyleTag({ content: css })
  await page.addScriptTag({ content: script })
  await page.getByTitle('编辑配置', { exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '编辑账号配置' })
  await dialog.waitFor()
  return { page, dialog, writes, releaseKeys: pendingKeys.resolve }
}

const picker = dialog => dialog.getByRole('button', { name: /已选 2 个 Token/ })
const save = dialog => dialog.getByRole('button', { name: '保存', exact: true }).click()

for (const directory of ['failed', 'late', 'ready']) {
  test(`Accounts priority save preserves restrictions with a ${directory} key directory`, async t => {
    const { dialog, writes, releaseKeys } = await fixture(t, directory)
    if (directory !== 'ready') assert.equal(await picker(dialog).isDisabled(), true)
    await dialog.getByPlaceholder('留空为默认 0', { exact: true }).fill('12')
    if (directory === 'late') releaseKeys()
    if (directory !== 'failed') {
      await picker(dialog).click()
      assert.equal(await dialog.getByRole('button', { name: 'API Key #3', exact: true }).getAttribute('aria-pressed'), 'true')
      assert.equal(await dialog.getByRole('button', { name: /Listed key/ }).getAttribute('aria-pressed'), 'true')
    }
    await save(dialog)
    await dialog.waitFor({ state: 'hidden' })
    assert.equal(writes.length, 1)
    assert.equal(writes[0].scheduler_priority, 12)
    assert.equal(Object.hasOwn(writes[0], 'allowed_api_key_ids'), false)
  })
}

test('Accounts removes a listed key without dropping a saved ID omitted by the directory', async t => {
  const { dialog, writes } = await fixture(t)
  await picker(dialog).click()
  await dialog.getByRole('button', { name: /Listed key/ }).click()
  await save(dialog)
  await dialog.waitFor({ state: 'hidden' })
  assert.deepEqual(writes.map(write => write.allowed_api_key_ids), [[3]])
})

test('Accounts cancels a pending clear without writing, then sends [] on explicit confirmation', async t => {
  const { page, dialog, writes } = await fixture(t)
  await picker(dialog).click()
  await dialog.getByRole('button', { name: /Listed key/ }).click()
  await dialog.getByRole('button', { name: 'API Key #3', exact: true }).click()
  const confirmation = page.getByRole('dialog', { name: '允许调用 Token' })
  await save(dialog)
  await confirmation.getByText(/将清空此账号的白名单/).waitFor()
  assert.deepEqual(writes, [])
  await confirmation.getByRole('button', { name: '取消', exact: true }).click()
  await confirmation.waitFor({ state: 'hidden' })
  assert.deepEqual(writes, [])
  await save(dialog)
  await confirmation.getByRole('button', { name: '保存', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })
  assert.deepEqual(writes.map(write => write.allowed_api_key_ids), [[]])
})

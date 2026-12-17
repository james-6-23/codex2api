import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { mkdir, mkdtemp } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { chromium } from 'playwright'

const root = fileURLToPath(new URL('../', import.meta.url))
let browser, script, css, artifactDir

before(async () => {
  artifactDir = process.env.KEY_USAGE_TEST_ARTIFACT_DIR || await mkdtemp(path.join(tmpdir(), 'codex2api-card-review-'))
  await mkdir(artifactDir, { recursive: true })
  const result = await build({ configFile: false, root, logLevel: 'silent', plugins: [react(), tailwindcss(), {
    name: 'portal-harness', enforce: 'pre',
    resolveId(id) { if (id === 'virtual:portal-harness') return '\0portal-harness' },
    load(id) {
      if (id !== '\0portal-harness') return
      return `import React from 'react'; import {createRoot} from 'react-dom/client';
        import Accounts from ${JSON.stringify(path.join(root, 'src/components/KeyUsageAccounts.tsx'))};
        import Permissions from ${JSON.stringify(path.join(root, 'src/components/KeyUsageAccountPermissions.tsx'))};
        import APIKeys from ${JSON.stringify(path.join(root, 'src/pages/APIKeys.tsx'))};
        import {ToastProvider} from ${JSON.stringify(path.join(root, 'src/components/ToastProvider.tsx'))};
        import {VisibleChannelsProvider} from ${JSON.stringify(path.join(root, 'src/visibleChannels.tsx'))};
        import {MemoryRouter} from 'react-router-dom';
        import ${JSON.stringify(path.join(root, 'src/i18n.ts'))}; import ${JSON.stringify(path.join(root, 'src/index.css'))};
        createRoot(document.getElementById('root')).render(window.__keyEditor
          ? React.createElement(MemoryRouter,null,React.createElement(VisibleChannelsProvider,null,React.createElement(ToastProvider,null,React.createElement(APIKeys))))
          : React.createElement(React.Fragment,null,
          React.createElement(Permissions), React.createElement(Accounts,{apiKey:'fixture-key'})));`
    },
  }], resolve: { alias: { '@': path.join(root, 'src') } }, define: { 'process.env.NODE_ENV': '"production"' }, build: { write: false, minify: false, rollupOptions: { input: 'virtual:portal-harness' }, lib: { entry: 'virtual:portal-harness', formats: ['iife'], name: 'PortalHarness' } } })
  const bundle = Array.isArray(result) ? result[0] : result
  script = bundle.output.find(item => item.type === 'chunk').code
  css = bundle.output.filter(item => item.type === 'asset' && item.fileName.endsWith('.css')).map(item => item.source).join('\n')
  browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_PATH || undefined, args: ['--no-sandbox'] })
})
after(async () => { await browser?.close() })

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`admin weekly reset retries one operation and refreshes quota usage (${viewport.width}px)`, async t => {
    const page = await browser.newPage({ viewport })
    page.setDefaultTimeout(5000)
    const errors = []
    page.on('pageerror', error => errors.push(error.message))
    t.after(() => assert.deepEqual(errors, []))
    t.after(() => page.close())
    await page.route('http://portal.test/**', route => route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' }))
    await page.goto('http://portal.test/')
    await page.evaluate(() => {
      localStorage.setItem('lang', 'zh')
      window.__keyEditor = true
      window.__weeklyResets = []
      window.__keyReads = 0
      let resetComplete = false
      const pendingReset = new Promise(resolve => { window.__failWeeklyReset = resolve })
      window.fetch = async (url, options = {}) => {
        const path = String(url)
        let body = {}
        if (path === '/api/admin/keys') {
          window.__keyReads += 1
          body = { keys: [{
            id: 10, name: 'weekly-limited', key: 'sk-fixture', status: 'active',
            quota_limit: 1000, quota_used: 600, total_used: 600, allowed_group_ids: [],
            limits: { cost_limit_7d: 120, cost_limit_30d: 480 },
            window_usage: { cost_5h: 0, cost_7d: resetComplete ? 0 : 120, cost_30d: resetComplete ? 360 : 480 },
            created_at: '2026-01-01T00:00:00Z',
          }, {
            id: 11, name: 'weekly-only', key: 'sk-other-fixture', status: 'active',
            quota_limit: 0, quota_used: 0, total_used: 0, allowed_group_ids: [],
            limits: { cost_limit_7d: 120 }, created_at: '2026-01-01T00:00:00Z',
          }] }
        } else if (path === '/api/admin/account-groups') body = { groups: [] }
        else if (path === '/api/admin/models') body = { models: ['gpt-5.5'] }
        else if (path === '/api/admin/settings') body = { public_key_usage_page_enabled: true }
        else if (path === '/api/admin/settings/visible-channels') body = { channels: ['codex', 'claude', 'antigravity', 'grok', 'kiro', 'opencode'] }
        else if (path === '/api/admin/prompt-filter/newapi-bindings') body = { bindings: [] }
        else if (path === '/api/admin/keys-concurrency') body = { concurrency: {} }
        else if (path === '/api/admin/keys/10/reset-weekly-quota' && options.method === 'POST') {
          const payload = JSON.parse(options.body)
          window.__weeklyResets.push(payload)
          if (window.__weeklyResets.length === 1) {
            await pendingReset
            return new Response(JSON.stringify({ error: 'temporary failure' }), { status: 500 })
          }
          resetComplete = true
          body = { message: 'ok', request_id: payload.request_id, reset_at: new Date().toISOString(), exempted_cost: 120, replayed: true }
        } else throw new Error(`Unexpected request: ${options.method || 'GET'} ${path}`)
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
    })
    await page.addStyleTag({ content: css })
    await page.addScriptTag({ content: script })
    const reset = page.getByRole('button', { name: '赠送重置', exact: true })
    await reset.waitFor()
    assert.equal(await reset.count(), 1, 'keys without a monthly cost limit must not offer this action')
    await reset.click()
    await page.getByRole('dialog').getByText(/最多免计 \$120\.00/).waitFor()
    await page.getByRole('dialog').getByText(/下次固定重置时间不变/).waitFor()
    await page.getByRole('button', { name: '取消', exact: true }).click()
    assert.equal(await page.evaluate(() => window.__weeklyResets.length), 0)
    await reset.click()
    await page.getByRole('button', { name: '重置并免计', exact: true }).click()
    await page.waitForFunction(() => window.__weeklyResets.length === 1)
    assert.equal(await reset.isDisabled(), true)
    assert.equal(await page.getByRole('button', { name: '重置全部额度', exact: true }).isDisabled(), true)
    await page.evaluate(() => window.__failWeeklyReset())
    await page.getByText(/7天额度重置失败/).waitFor()
    await reset.click()
    await page.getByRole('button', { name: '重置并免计', exact: true }).click()
    await page.getByText('7天额度已重置，本次30天费用免计 $120.00', { exact: true }).waitFor()
    await page.getByText('$360.00/$480.00', { exact: true }).filter({ visible: true }).waitFor()
    assert.deepEqual(await page.evaluate(() => window.__weeklyResets[0]), await page.evaluate(() => window.__weeklyResets[1]))
    assert.match(await page.evaluate(() => window.__weeklyResets[0].request_id), /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i)
    assert.equal(await page.evaluate(() => window.__keyReads), 2, 'success must fetch authoritative usage')
    await page.screenshot({ path: path.join(artifactDir, `weekly-reset-${viewport.width}.png`), fullPage: true })
  })
}

test('key editor isolates IP changes from concurrent quota edits and untouched expiry seconds', async t => {
  const page = await browser.newPage()
  t.after(() => page.close())
  page.setDefaultTimeout(5000)
  const writes = []
  const key = {
    id: 10, name: 'ip-test', key: 'sk-fixture', status: 'active',
    quota_limit: 0, quota_used: 0, total_used: 0, allowed_group_ids: [],
    expires_at: '2099-01-01T12:00:55Z', created_at: '2026-01-01T00:00:00Z',
    limits: { ip_allow: ['192.0.2.1'], rpm: 0, allow_live: true },
  }
  await page.route('http://portal.test/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (path === '/') return route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' })
    if (path === '/api/admin/keys') return route.fulfill({ json: { keys: [key] } })
    if (path === '/api/admin/keys/10' && request.method() === 'PATCH') {
      const patch = request.postDataJSON()
      writes.push(patch)
      const { limits, ...fields } = patch
      Object.assign(key, fields)
      if (limits) key.limits = { ...key.limits, ...limits }
      return route.fulfill({ json: { limits: key.limits } })
    }
    return route.fulfill({ json: { groups: [], models: [], channels: ['codex'], bindings: [], concurrency: {} } })
  })
  await page.goto('http://portal.test/')
  await page.evaluate(() => {
    localStorage.setItem('lang', 'zh')
    window.__keyEditor = true
  })
  await page.addStyleTag({ content: css })
  await page.addScriptTag({ content: script })
  const dialog = page.getByRole('dialog')
  const ip = dialog.getByRole('textbox', { name: '来源 IP 白名单' })
  const save = dialog.getByRole('button', { name: '保存', exact: true })
  const open = async () => {
    await page.getByRole('button', { name: '编辑', exact: true }).click()
    await dialog.getByRole('tab', { name: '高级限额' }).click()
    await ip.waitFor()
  }
  const submit = async () => {
    const loaded = page.waitForResponse(response => response.url() === 'http://portal.test/api/admin/keys')
    await save.click()
    await loaded
    await dialog.waitFor({ state: 'hidden' })
  }
  await open()
  assert.equal(await ip.inputValue(), '192.0.2.1')
  key.quota_limit = 18
  key.limits.rpm = 60
  await ip.fill('192.0.2.5, 2001:db8::/64')
  await submit()
  assert.deepEqual(writes[0], { limits: { ip_allow: ['192.0.2.5', '2001:db8::/64'] } })
  assert.equal(key.quota_limit, 18)
  assert.equal(key.limits.rpm, 60)
  assert.equal(key.expires_at, '2099-01-01T12:00:55Z')

  await open()
  assert.equal(await ip.inputValue(), '192.0.2.5\n2001:db8::/64')
  await ip.fill('192.0.2.5， 2001:db8::/64')
  assert.equal(await save.isDisabled(), true)
  await ip.fill('')
  await submit()
  assert.deepEqual(writes[1], { limits: { ip_allow: [] } })

  await open()
  key.limits.ip_allow = ['198.51.100.8']
  const rpm = dialog.getByRole('spinbutton', { name: '每分钟请求', exact: true })
  await rpm.fill('15')
  await submit()
  assert.equal(writes[2].limits.rpm, 15)
  assert.equal(writes[2].limits.allow_live, true)
  assert.equal('ip_allow' in writes[2].limits, false)
  assert.deepEqual(key.limits.ip_allow, ['198.51.100.8'])
  assert.equal(key.expires_at, '2099-01-01T12:00:55Z')

  await open()
  await ip.fill('203.0.113.1')
  await rpm.fill('30')
  await submit()
  assert.equal(writes[3].limits.rpm, 30)
  assert.deepEqual(writes[3].limits.ip_allow, ['203.0.113.1'])
  assert.equal('expires_at' in writes[3], false)

  await open()
  await ip.fill('203.0.113.2')
  await dialog.getByRole('tab', { name: '基本设置' }).click()
  await dialog.getByRole('textbox', { name: '名称', exact: true }).fill('renamed')
  await submit()
  assert.deepEqual(writes[4], { name: 'renamed', limits: { ip_allow: ['203.0.113.2'] } })
})

test('key permissions retain an in-flight save across edit tabs', async t => {
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  t.after(() => assert.deepEqual(errors, []))
  t.after(() => page.close())
  await page.route('http://portal.test/**', route => route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' }))
  await page.goto('http://portal.test/')
  await page.evaluate(() => {
    localStorage.setItem('lang', 'zh')
    window.__keyEditor = true
    window.__policyReads = 0
    window.__policyWrites = []
    let policy = { view_enabled: true, reset_enabled: true }
    const pendingSave = new Promise(resolve => { window.__completeSave = resolve })
    window.fetch = async (url, options = {}) => {
      const path = String(url)
      let body = {}
      if (path === '/api/admin/keys') body = { keys: [{
        id: 10, name: 'fixture-key', key: 'sk-fixture', status: 'active',
        quota_limit: 0, quota_used: 0, total_used: 0, allowed_group_ids: [], limits: {},
        created_at: '2026-01-01T00:00:00Z',
      }] }
      else if (path === '/api/admin/account-groups') body = { groups: [] }
      else if (path === '/api/admin/models') body = { models: ['gpt-5.5'] }
      else if (path === '/api/admin/settings') body = { public_key_usage_page_enabled: true }
      else if (path === '/api/admin/settings/visible-channels') body = { channels: ['codex', 'claude', 'antigravity', 'grok', 'kiro', 'opencode'] }
      else if (path === '/api/admin/prompt-filter/newapi-bindings') body = { bindings: [] }
      else if (path === '/api/admin/keys-concurrency') body = { concurrency: {} }
      else if (path === '/api/admin/keys/10/model-request-usage') body = { model_request_usage: [] }
      else if (path === '/api/admin/key-usage-account-permissions/10') {
        if (options.method === 'PUT') {
          const next = JSON.parse(options.body)
          window.__policyWrites.push(next)
          if (window.__policyWrites.length === 1) await pendingSave
          policy = next
        } else window.__policyReads += 1
        body = policy
      } else throw new Error(`Unexpected request: ${options.method || 'GET'} ${path}`)
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
  })
  await page.addStyleTag({ content: css })
  await page.addScriptTag({ content: script })
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('tab', { name: '自助权限', exact: true }).click()
  const view = dialog.getByRole('switch', { name: '继承全局账号查看权限', exact: true })
  const reset = dialog.getByRole('switch', { name: '继承全局重置卡权限', exact: true })
  await view.click()
  await page.waitForFunction(() => window.__policyWrites.length === 1)
  await dialog.getByRole('tab', { name: '高级限额', exact: true }).click()
  assert.equal(await view.isVisible(), false)
  await dialog.getByRole('tab', { name: '自助权限', exact: true }).click()
  await view.waitFor()
  assert.equal(await view.isDisabled(), true, 'tab changes must preserve the pending save')
  assert.equal(await reset.isDisabled(), true)
  assert.equal(await page.evaluate(() => window.__policyReads), 1, 'tab changes must not reload stale permissions')
  await page.evaluate(() => window.__completeSave())
  await dialog.getByText('已保存', { exact: true }).waitFor()
  assert.equal(await view.isChecked(), false)
  await reset.click()
  await page.waitForFunction(() => window.__policyWrites.length === 2)
  assert.deepEqual(await page.evaluate(() => window.__policyWrites), [
    { view_enabled: false, reset_enabled: true },
    { view_enabled: false, reset_enabled: false },
  ])
})

test('portal keeps groups read-only, scopes reauthorization and confirms reset credits on HTTP', async t => {
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  t.after(() => assert.deepEqual(errors, []))
  t.after(() => page.close())
  await page.route('http://portal.test/**', route => route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' }))
  await page.goto('http://portal.test/')
  await page.evaluate(() => {
    localStorage.setItem('lang', 'zh')
    Object.defineProperty(crypto, 'randomUUID', { value: undefined, configurable: true })
    window.__calls = []
    window.fetch = async (url, options = {}) => {
      const path = String(url)
      const headers = new Headers(options.headers)
      window.__calls.push({ path, method: options.method || 'GET', auth: headers.get('Authorization'), idempotency: headers.get('Idempotency-Key'), body: options.body })
      let body = { view_enabled: true, reset_enabled: true }
      if (path === '/api/key-usage/accounts') body = { accounts: [
        { id: 1, name: '账号甲', email: 'a@example.test', plan_type: 'free', status: 'active', group_ids: [1], updated_at: '2026-11-15T12:00:00Z', usage_updated_at_7d: '2026-11-17T12:00:00Z', usage_percent_5h: null, usage_percent_7d: 10, long_window_seconds: 2592000, requests_5h: 12, requests_7d: 301, user_billed_5h: 0.43, user_billed_7d: 8.24, health_tier: 'healthy', active_requests: 1, dynamic_concurrency_limit: 4, created_at: '2026-01-02T12:00:00Z', reset_credits: 2, reset_allowed: true, reauth_allowed: true },
        { id: 2, name: '账号乙', email: '', plan_type: 'pro_lite', status: 'rate_limited', limit_reason: 'window_5h', recovery_at: new Date(Date.now()+3600000).toISOString(), using_credits: true, subscription: {plan: 'pro_lite', business_status: 'active', expires_at: '2030-01-15T12:00:00Z', days_remaining: 15, sync_state: 'confirmed'}, group_ids: [2], usage_percent_spark: 0, usage_percent_5h: 60, usage_percent_7d: null, reset_credits: 0, reset_allowed: true },
        { id: 3, name: '账号丙', email: '', plan_type: 'pro_max', status: 'active', group_ids: [1], usage_percent_spark: null, usage_percent_5h: null, usage_percent_7d: null, reset_credits: 1, reset_allowed: false, reauth_allowed: true },
      ], groups: [{ id: 1, name: '一组' }, { id: 2, name: '二组' }], reset_enabled: true }
      if (options.method === 'PUT') body = JSON.parse(options.body)
      if (path === '/api/key-usage/accounts/3/reauth/start') body = { session_id: 'session-3', auth_url: 'https://example.invalid/fixture' }
      if (path === '/api/key-usage/accounts/3/reauth/complete') body = { message: 'ok' }
      if (path.endsWith('/reset-credits')) body = { message: 'ok', usage_refreshed: true }
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
  })
  await page.addStyleTag({ content: css })
  await page.addScriptTag({ content: script })
  await page.getByText('账号甲').waitFor()
  await page.getByRole('progressbar', { name: '30d' }).waitFor()
  assert.equal(await page.getByRole('progressbar', { name: '30d' }).getAttribute('aria-valuenow'), '10')
  assert.equal(await page.locator('.codex-account-card').count(), 3)
  const firstCard = page.getByRole('article', { name: '账号甲' })
  assert.match(await firstCard.innerText(), /此 Key 请求数/)
  assert.match(await firstCard.innerText(), /7d: 301/)
  assert.match(await firstCard.innerText(), /7d: \$8\.24/)
  assert.equal(await firstCard.locator('[data-health="healthy"]').count(), 1)
  assert.equal(await firstCard.locator('time[datetime="2026-01-02T12:00:00Z"]').count(), 1)
  assert.equal(await page.getByRole('article', { name: '账号丙' }).getByRole('button', { name: '使用重置卡' }).count(), 0)
  assert.equal(await page.getByRole('article', { name: '账号乙' }).getByRole('button', { name: '重新授权', exact: true }).isDisabled(), true)
  const thirdCard = page.getByRole('article', { name: '账号丙' })
  assert.equal(await firstCard.locator('.account-usage-track[aria-label="5h"]').count(), 0, 'do not invent a 5h quota for monthly-only accounts')
  const secondCard = page.getByRole('article', {name: '账号乙'})
  assert.match(await secondCard.locator('[data-subscription-status=active]').innerText(), /2030-01-1[56] 续费/)
  assert.equal(await secondCard.getByLabel('使用积分', {exact:true}).count(), 1)
  assert.equal(await firstCard.locator('time[datetime="2026-11-15T12:00:00Z"]').count(), 1)
  assert.equal(await firstCard.locator('time[datetime="2026-11-17T12:00:00Z"]').count(), 1)
  assert.equal(await secondCard.getByRole('progressbar', {name: /^spark$/i}).getAttribute('aria-valuenow'), '0')
  assert.equal(await thirdCard.getByRole('progressbar', {name: /^spark$/i}).count(), 0, 'unknown is not zero')
  // Inspect the balance without granting redemption or making any write.
  const countWrites = () => page.evaluate(() => window.__calls.filter(call => call.method === 'POST').length)
  const writesBefore = await countWrites()
  await thirdCard.getByRole('button', {name: '剩余主动重置次数：1'}).click()
  await page.getByRole('dialog').getByText('可用重置卡', {exact: true}).waitFor()
  assert.equal(await page.getByRole('dialog').getByRole('button', {name: '使用重置卡'}).isDisabled(), true)
  assert.equal(await countWrites(), writesBefore)
  await page.keyboard.press('Escape')
  assert.equal(await page.getByRole('article', {name: '账号乙'}).getByRole('button', {name: /剩余主动重置次数/}).count(), 0)
  await thirdCard.getByRole('button', { name: '重新授权', exact: true }).click()
  const reauth = page.getByRole('dialog')
  assert.equal(await reauth.getByRole('combobox').count(), 0, 'no editable group or proxy')
  await page.evaluate(() => {
    const fetch = window.fetch
    window.fetch = (url, opts) => {
      if (!String(url).endsWith('/reauth/start')) return fetch(url, opts)
      window.fetch = fetch
      window.__stalledSignal = opts.signal
      return new Promise(resolve => { window.__lateStart = () => resolve(new Response(JSON.stringify({ session_id: 'stale', auth_url: 'https://example.invalid/stale' }))) })
    }
  })
  await reauth.getByRole('button', { name: '生成授权链接' }).click()
  await page.waitForFunction(() => !!window.__lateStart)
  await page.keyboard.press('Escape')
  await reauth.waitFor({state: 'hidden'})
  assert.equal(await page.evaluate(() => window.__stalledSignal.aborted), true)
  await thirdCard.getByRole('button', { name: '重新授权', exact: true }).click()
  await page.evaluate(() => window.__lateStart())
  await reauth.getByRole('button', { name: '生成授权链接' }).click()
  await reauth.getByRole('link').waitFor()
  await page.evaluate(() => {
    document.execCommand = cmd => {
      const input = document.activeElement
      if (cmd !== 'copy' || !(input instanceof HTMLTextAreaElement) || !input.closest('[role="dialog"]')) return false
      window.__copied = input.value.slice(input.selectionStart, input.selectionEnd)
      return true
    }
  })
  await reauth.getByRole('button', {name: '复制', exact: true}).click()
  assert.equal(await page.evaluate(() => window.__copied), 'https://example.invalid/fixture')
  assert.equal(await reauth.locator('textarea').count(), 0)
  await reauth.getByRole('textbox').fill('http://localhost/fixture?state=fixture-state&code=fixture-code')
  await reauth.getByRole('button', { name: '更新授权参数' }).click()
  await reauth.getByText('OAuth 授权参数已更新', { exact: true }).waitFor()
  const [start, complete] = (await page.evaluate(() => window.__calls)).filter(call => call.path.includes('/reauth/'))
  assert.equal(start.path, '/api/key-usage/accounts/3/reauth/start')
  assert.equal(complete.path, '/api/key-usage/accounts/3/reauth/complete')
  assert.equal(complete.auth, 'Bearer fixture-key')
  assert.deepEqual(JSON.parse(complete.body), { session_id: 'session-3', state: 'fixture-state', code: 'fixture-code' })
  await page.keyboard.press('Escape')
  await thirdCard.getByRole('button', { name: '重新授权', exact: true }).click()
  await reauth.getByRole('button', { name: '生成授权链接' }).click()
  await reauth.getByRole('textbox').fill('http://localhost/fixture?state=missing-code')
  await reauth.getByRole('button', { name: '更新授权参数' }).click()
  await reauth.getByRole('alert').waitFor()
  assert.equal(await reauth.getByRole('textbox').inputValue(), 'http://localhost/fixture?state=missing-code')
  assert.equal(await page.evaluate(() => window.__calls.filter(call => call.path.endsWith('/reauth/complete')).length), 1)
  await page.evaluate(() => {
    const fetch = window.fetch
    window.fetch = (url, opts) => {
      if (!String(url).endsWith('/reauth/complete')) return fetch(url, opts)
      window.fetch = fetch
      return Promise.resolve(new Response(JSON.stringify({message: 'fixture exchange failed'}), {status: 502}))
    }
  })
  await reauth.getByRole('textbox').fill('http://localhost/fixture?state=fixture-state&code=used-code')
  await reauth.getByRole('button', { name: '更新授权参数' }).click()
  await reauth.getByRole('button', { name: '生成授权链接' }).waitFor()
  assert.equal(await reauth.getByRole('textbox').count(), 0)
  await page.keyboard.press('Escape')
  // A committed write with a delayed runtime reload is not a retryable OAuth failure.
  await page.evaluate(() => {
    const fetch = window.fetch
    window.fetch = (url, opts) => String(url).endsWith('/reauth/complete')
      ? Promise.resolve(new Response(JSON.stringify({id: 3, reload_pending: true}))) : fetch(url, opts)
  })
  await thirdCard.getByRole('button', { name: '重新授权', exact: true }).click()
  await reauth.getByRole('button', { name: '生成授权链接' }).click()
  await reauth.getByRole('textbox').fill('http://localhost/fixture?state=second-state&code=second-code')
  await reauth.getByRole('button', { name: '更新授权参数' }).click()
  await reauth.getByText(/授权已保存，但账号尚未重新加载/).waitFor()
  assert.equal(await reauth.getByRole('textbox').count(), 0)
  await page.keyboard.press('Escape')
  await firstCard.getByRole('button', { name: '详情' }).click()
  const details = page.getByRole('dialog', { name: 'a@example.test' })
  await details.getByRole('progressbar', { name: '30d' }).waitFor()
  assert.match(await details.innerText(), /7d: \$8\.24/)
  assert.match(await details.innerText(), /一组/)
  assert.match(await details.innerText(), /1 \/ 4/)
  await page.keyboard.press('Escape')
  assert.equal(await page.getByText('解除待核实').count(), 0)
  await page.getByRole('switch').first().click()
  await page.getByText('已保存', { exact: true }).waitFor()
  const saved = (await page.evaluate(() => window.__calls)).find(call => call.method === 'PUT')
  assert.deepEqual(JSON.parse(saved.body), { view_enabled: false, reset_enabled: true })
  await page.getByLabel('分组', { exact: true }).click()
  await page.getByRole('option', { name: '二组' }).click()
  assert.equal(await page.getByText('账号甲').count(), 0)
  assert.equal(await page.getByText('账号乙').count(), 1)
  await page.getByLabel('分组', { exact: true }).click()
  await page.getByRole('option', { name: '一组' }).click()
  await firstCard.getByRole('button', {name: '剩余主动重置次数：2'}).click()
  await page.getByRole('dialog', {name:'a@example.test'}).getByRole('button', { name: '使用重置卡' }).click()
  await page.getByRole('dialog').getByRole('button', { name: '使用重置卡' }).click()
  await page.getByText('重置请求已完成').waitFor()
  const calls = await page.evaluate(() => window.__calls)
  assert.deepEqual(calls.filter(call => call.path.startsWith('/api/admin/') && !call.path.includes('/key-usage-account-permissions/')), [], 'account cards must not call management endpoints')
  const reset = calls.find(call => call.method === 'POST' && call.path.endsWith('/reset-credits'))
  assert.equal(reset.path, '/api/key-usage/accounts/1/reset-credits')
  assert.equal(reset.auth, 'Bearer fixture-key')
  assert.match(reset.idempotency, /^[0-9a-f-]{36}$/)
  await page.screenshot({ path: path.join(artifactDir, 'account-cards-desktop.png'), fullPage: true })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.setViewportSize({ width: 390, height: 844 })
  const actions = await firstCard.locator('footer button').evaluateAll(buttons => buttons.map(button => {
    const {top, width, height} = button.getBoundingClientRect()
    return {top, width, height}
  }))
  assert.equal(actions.length, 2)
  assert.ok(actions.every(item => item.top === actions[0].top && Math.abs(item.width - actions[0].width) <= 1 && item.height >= 44), JSON.stringify(actions))
  await page.screenshot({ path: path.join(artifactDir, 'account-cards-mobile.png'), fullPage: true })
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
  await page.evaluate(() => document.documentElement.classList.add('dark'))
  await page.screenshot({ path: path.join(artifactDir, 'account-cards-dark.png'), fullPage: true })
  console.log('Card screenshots:', artifactDir)
})

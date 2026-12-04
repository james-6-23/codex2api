import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import {
  SUPPORTED_LANGUAGES,
  getLanguageOption,
  isSupportedLanguage,
  normalizeAppLanguage,
  resolveInitialLanguage,
} from './i18nLanguages.ts'

const PLACEHOLDER_RE = /\{\{[^{}]+\}\}/g

function flatten(obj, prefix = '') {
  const out = {}
  for (const [k, v] of Object.entries(obj)) {
    const nk = prefix ? `${prefix}.${k}` : k
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      Object.assign(out, flatten(v, nk))
    } else {
      out[nk] = v
    }
  }
  return out
}

function placeholders(text) {
  return [...String(text).matchAll(PLACEHOLDER_RE)].map((m) => m[0]).sort()
}

test('language normalization and initial detection support zh, zh-TW, en, and ja', () => {
  assert.deepEqual(
    SUPPORTED_LANGUAGES.map((l) => l.code),
    ['zh', 'zh-TW', 'en', 'ja'],
  )
  assert.equal(isSupportedLanguage('ja'), true)
  assert.equal(isSupportedLanguage('zh-TW'), true)
  assert.equal(isSupportedLanguage('fr'), false)

  assert.equal(normalizeAppLanguage('zh-CN'), 'zh')
  assert.equal(normalizeAppLanguage('zh-Hans'), 'zh')
  assert.equal(normalizeAppLanguage('zh-TW'), 'zh-TW')
  assert.equal(normalizeAppLanguage('zh-Hant-HK'), 'zh-TW')
  assert.equal(normalizeAppLanguage('ja-JP'), 'ja')
  assert.equal(normalizeAppLanguage('ja'), 'ja')
  assert.equal(normalizeAppLanguage('en-US'), 'en')
  assert.equal(normalizeAppLanguage('de-DE'), 'en')

  assert.equal(resolveInitialLanguage('ja', 'zh-CN'), 'ja')
  assert.equal(resolveInitialLanguage('zh-TW', 'en-US'), 'zh-TW')
  assert.equal(resolveInitialLanguage(null, 'ja-JP'), 'ja')
  assert.equal(resolveInitialLanguage('unknown', 'zh-HK'), 'zh-TW')
  assert.equal(getLanguageOption('ja').htmlLang, 'ja')
  assert.equal(getLanguageOption('zh').htmlLang, 'zh-CN')
})

test('all four locale packs have 100% key and placeholder parity with zh.json', () => {
  const zh = flatten(JSON.parse(readFileSync(new URL('../locales/zh.json', import.meta.url), 'utf8')))
  const zhKeys = Object.keys(zh)

  for (const lang of ['zh-TW', 'ja']) {
    const data = flatten(JSON.parse(readFileSync(new URL(`../locales/${lang}.json`, import.meta.url), 'utf8')))
    const missing = zhKeys.filter((k) => typeof data[k] !== 'string' || data[k].length === 0)
    assert.deepEqual(missing.slice(0, 10), [], `${lang}.json is missing ${missing.length} keys`)

    const badPlaceholders = []
    for (const k of zhKeys) {
      if (JSON.stringify(placeholders(data[k])) !== JSON.stringify(placeholders(zh[k]))) {
        badPlaceholders.push(`${k}: expected ${placeholders(zh[k]).join(',')} got ${placeholders(data[k]).join(',')}`)
      }
    }
    assert.deepEqual(badPlaceholders.slice(0, 10), [], `${lang}.json has ${badPlaceholders.length} placeholder mismatches`)
  }

  const en = flatten(JSON.parse(readFileSync(new URL('../locales/en.json', import.meta.url), 'utf8')))
  for (const ns of ['channelMonitor.', 'intelligenceCheck.']) {
    const nsKeys = zhKeys.filter((k) => k.startsWith(ns))
    assert.ok(nsKeys.length > 0, `expected keys under ${ns}`)
    for (const k of nsKeys) {
      assert.equal(typeof en[k], 'string', `en.json missing ${k}`)
      assert.ok(en[k].length > 0, `en.json empty ${k}`)
      assert.deepEqual(placeholders(en[k]), placeholders(zh[k]), `en.json placeholder mismatch on ${k}`)
    }
  }
})

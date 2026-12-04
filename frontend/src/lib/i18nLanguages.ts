export type AppLanguage = 'zh' | 'zh-TW' | 'en' | 'ja'

export interface LanguageOption {
  code: AppLanguage
  label: string
  shortLabel: string
  htmlLang: string
}

export const LANG_STORAGE_KEY = 'lang'

export const SUPPORTED_LANGUAGES: readonly LanguageOption[] = [
  { code: 'zh', label: '简体中文', shortLabel: '简', htmlLang: 'zh-CN' },
  { code: 'zh-TW', label: '繁體中文', shortLabel: '繁', htmlLang: 'zh-TW' },
  { code: 'en', label: 'English', shortLabel: 'EN', htmlLang: 'en' },
  { code: 'ja', label: '日本語', shortLabel: '日', htmlLang: 'ja' },
]

export function isSupportedLanguage(value: unknown): value is AppLanguage {
  return value === 'zh' || value === 'zh-TW' || value === 'en' || value === 'ja'
}

export function normalizeAppLanguage(value: string | null | undefined): AppLanguage {
  if (!value) return 'en'
  const raw = value.trim()
  if (isSupportedLanguage(raw)) return raw
  const lower = raw.toLowerCase()
  if (
    lower.startsWith('zh-hant') ||
    lower.startsWith('zh-tw') ||
    lower.startsWith('zh-hk') ||
    lower.startsWith('zh-mo')
  ) {
    return 'zh-TW'
  }
  if (lower.startsWith('zh')) return 'zh'
  if (lower.startsWith('ja')) return 'ja'
  return 'en'
}

export function resolveInitialLanguage(
  stored?: string | null,
  browserLanguage?: string | null,
): AppLanguage {
  if (isSupportedLanguage(stored)) return stored
  return normalizeAppLanguage(browserLanguage)
}

export function getLanguageOption(code: string | null | undefined): LanguageOption {
  const normalized = normalizeAppLanguage(code)
  return SUPPORTED_LANGUAGES.find((item) => item.code === normalized) ?? SUPPORTED_LANGUAGES[0]
}

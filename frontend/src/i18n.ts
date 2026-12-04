import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import {
  LANG_STORAGE_KEY,
  getLanguageOption,
  normalizeAppLanguage,
  resolveInitialLanguage,
  type AppLanguage,
} from './lib/i18nLanguages'

type LocaleBundle = Record<string, unknown>

const LOCALE_LOADERS: Record<AppLanguage, () => Promise<{ default: LocaleBundle }>> = {
  zh: () => import('./locales/zh.json'),
  'zh-TW': () => import('./locales/zh-TW.json'),
  en: () => import('./locales/en.json'),
  ja: () => import('./locales/ja.json'),
}

const loadedLocales = new Set<AppLanguage>()
const inFlightLoads = new Map<AppLanguage, Promise<void>>()

function syncDocumentLang(lang: AppLanguage) {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = getLanguageOption(lang).htmlLang
  }
}

function readStoredLanguage(): string | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage.getItem(LANG_STORAGE_KEY) : null
  } catch {
    return null
  }
}

export async function ensureLanguageLoaded(rawLang: string): Promise<AppLanguage> {
  const lang = normalizeAppLanguage(rawLang)
  if (loadedLocales.has(lang)) return lang
  let pending = inFlightLoads.get(lang)
  if (!pending) {
    pending = LOCALE_LOADERS[lang]()
      .then((mod) => {
        i18n.addResourceBundle(lang, 'translation', mod.default, true, true)
        loadedLocales.add(lang)
      })
      .finally(() => {
        inFlightLoads.delete(lang)
      })
    inFlightLoads.set(lang, pending)
  }
  await pending
  return lang
}

export async function setAppLanguage(rawLang: string): Promise<AppLanguage> {
  const lang = await ensureLanguageLoaded(rawLang)
  try {
    localStorage.setItem(LANG_STORAGE_KEY, lang)
  } catch {
    // ignore unavailable storage
  }
  syncDocumentLang(lang)
  if (i18n.language !== lang) {
    await i18n.changeLanguage(lang)
  }
  return lang
}

const initialLang = resolveInitialLanguage(
  readStoredLanguage(),
  typeof navigator !== 'undefined' ? navigator.language : 'zh',
)

i18n.use(initReactI18next).init({
  resources: {},
  lng: initialLang,
  fallbackLng: {
    'zh-TW': ['zh'],
    default: ['en', 'zh'],
  },
  interpolation: {
    escapeValue: false,
  },
  react: {
    useSuspense: false,
  },
})

syncDocumentLang(initialLang)

// If any caller invokes i18n.changeLanguage directly, make sure the bundle is loaded too.
i18n.on('languageChanged', (next) => {
  const lang = normalizeAppLanguage(next)
  syncDocumentLang(lang)
  if (!loadedLocales.has(lang)) {
    void ensureLanguageLoaded(lang).then(() => {
      if (i18n.language === lang) {
        i18n.emit('loaded', { [lang]: { translation: true } })
      }
    })
  }
})

export const i18nReady: Promise<void> = ensureLanguageLoaded(initialLang).then(() => {
  // Emit a change trigger after the initial async bundle lands so any tree
  // mounted synchronously (e.g. standalone browser test harnesses) re-renders immediately.
  return i18n.changeLanguage(initialLang).then(() => undefined)
})

export default i18n

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldAlert, X } from 'lucide-react'
import { api } from '../api'
import { normalizeAppLanguage } from '../lib/i18nLanguages'

const DISMISS_STORAGE_KEY = 'codex2api_security_banner_dismissed_at'
const DISMISS_TTL_MS = 24 * 60 * 60 * 1000 // 用户手动关闭后 24h 内不再骚扰

const COPY = {
  zh: {
    title: '安全提示：尚未配置对外 API Key',
    body: '默认情况下，/v1/* 接口在创建第一把 API Key 之前会拒绝所有请求（503）。请进入「API 密钥」页面创建至少一把 Key，再向客户端分发。（注意：如果服务端启用了 CODEX_ALLOW_ANONYMOUS=true，匿名调用将被放行，仅建议在内网/测试场景使用。）',
    cta: '前往创建',
    dismiss: '我知道了',
  },
  'zh-TW': {
    title: '安全提示：尚未設定對外 API Key',
    body: '預設情況下，/v1/* 介面在建立第一把 API Key 之前會拒絕所有請求（503）。請前往「API 金鑰」頁面建立至少一把 Key，再分發給用戶端。（注意：若伺服器啟用了 CODEX_ALLOW_ANONYMOUS=true，匿名呼叫將被放行，僅建議於內網／測試環境使用。）',
    cta: '前往建立',
    dismiss: '我知道了',
  },
  en: {
    title: 'Security notice: no public API key has been configured',
    body: 'By default, /v1/* requests are refused (503) until at least one API key is created. Open the API Keys page to create one before exposing this service. (Note: when the server is started with CODEX_ALLOW_ANONYMOUS=true, anonymous traffic is allowed — recommended for internal/testing scenarios only.)',
    cta: 'Create API key',
    dismiss: 'Dismiss',
  },
  ja: {
    title: 'セキュリティ通知：公開用 API Key が未設定です',
    body: 'デフォルトでは、最初の API Key が作成されるまで /v1/* へのすべてのリクエストは拒否（503）されます。クライアントへ配布する前に「API キー」画面で少なくとも 1 つ作成してください。（注：CODEX_ALLOW_ANONYMOUS=true で起動した場合は匿名アクセスが許可されます。社内・テスト環境のみでの利用を推奨します。）',
    cta: '作成へ進む',
    dismiss: '閉じる',
  },
} as const

export default function SecurityBanner() {
  const { i18n } = useTranslation()
  const [keyCount, setKeyCount] = useState<number | null>(null)
  const [dismissed, setDismissed] = useState(() => {
    const ts = Number(localStorage.getItem(DISMISS_STORAGE_KEY) ?? '0')
    return ts > 0 && Date.now() - ts < DISMISS_TTL_MS
  })

  const refresh = useCallback(async () => {
    try {
      const res = await api.getAPIKeys({ view: 'lite' })
      setKeyCount((res.keys ?? []).length)
    } catch {
      setKeyCount(null) // 401/网络异常时不显示，避免登录前打扰
    }
  }, [])

  useEffect(() => {
    void refresh()
    const timer = window.setInterval(() => {
      void refresh()
    }, 60_000)
    return () => window.clearInterval(timer)
  }, [refresh])

  if (dismissed) return null
  if (keyCount === null) return null
  if (keyCount > 0) return null

  const lang = normalizeAppLanguage(i18n.language || 'zh')
  const copy = COPY[lang]

  const handleDismiss = () => {
    localStorage.setItem(DISMISS_STORAGE_KEY, String(Date.now()))
    setDismissed(true)
  }

  return (
    <div className="mb-4 flex min-w-0 max-w-full items-start gap-3 overflow-hidden rounded-lg border border-red-500/40 bg-red-500/10 p-4 text-red-700 dark:text-red-200">
      <ShieldAlert className="mt-0.5 size-5 shrink-0" />
      <div className="flex-1 min-w-0">
        <p className="text-sm font-bold">{copy.title}</p>
        <p className="mt-1 break-words text-sm leading-relaxed [overflow-wrap:anywhere]">{copy.body}</p>
        <div className="mt-2 flex flex-wrap items-center gap-2">
          <a
            href="/admin/api-keys"
            className="inline-flex items-center rounded-md bg-red-600 px-3 py-1.5 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-red-500"
          >
            {copy.cta}
          </a>
          <button
            onClick={handleDismiss}
            className="inline-flex items-center rounded-md border border-red-500/40 px-3 py-1.5 text-xs font-semibold text-red-700 transition-colors hover:bg-red-500/10 dark:text-red-200"
          >
            {copy.dismiss}
          </button>
        </div>
      </div>
      <button
        onClick={handleDismiss}
        className="text-red-700/80 hover:text-red-700 dark:text-red-200/80 dark:hover:text-red-200"
        aria-label="dismiss"
      >
        <X className="size-4" />
      </button>
    </div>
  )
}

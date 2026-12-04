import type { PropsWithChildren, ReactNode } from 'react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ArrowRight,
  CheckCircle2,
  CircleAlert,
  Database,
  Eye,
  EyeOff,
  KeyRound,
  MonitorCheck,
  RefreshCw,
  Server,
  ShieldCheck,
} from 'lucide-react'
import { ADMIN_AUTH_REQUIRED_EVENT, api, getAdminKey, setAdminKey } from '../api'
import { useBranding } from '../branding'
import AuthGatewayBackdrop from './AuthGatewayBackdrop'
import AuthRoutingHero from './AuthRoutingHero'
import { normalizeAppLanguage } from '../lib/i18nLanguages'
import type { SetupHintsResponse, SystemSettings } from '../types'

type AuthStatus =
  | 'checking'
  | 'need_bootstrap'
  | 'setup_review'
  | 'setup_complete'
  | 'need_login'
  | 'authenticated'
type SetupCheckStatus = 'success' | 'warning' | 'error'

type BootstrapSetupInfo = SetupHintsResponse

interface BootstrapStatusResponse {
  needs_bootstrap?: boolean
  source?: string
  setup?: BootstrapSetupInfo
}

interface SetupCheck {
  id: string
  label: string
  detail: string
  status: SetupCheckStatus
}

const MIN_SECRET_LEN = 8
const MAX_SECRET_LEN = 256
const BOOTSTRAP_TOKEN_LOG_COMMAND = 'docker compose logs codex2api | grep "bootstrap token"'
const SETUP_SERVICE_URL_KEY = 'codex2api:first_setup_service_url'
const SETUP_REVIEW_DONE_KEY = 'codex2api:first_setup_review_done_v1'

const COPY = {
  zh: {
    bootstrapTitle: '首次配置',
    bootstrapSubtitle: '完成入口、管理密钥、数据与请求监控配置后再进入后台。',
    reviewSubtitle: '管理密钥已配置，确认入口、数据与请求监控设置后进入后台。',
    serviceTitle: '服务地址',
    serviceLabel: '客户端 Base URL',
    serviceDesc: '用于 OpenAI / Anthropic 兼容客户端连接。',
    adminEntry: '后台入口',
    apiEntry: 'API 入口',
    secretTitle: '管理密钥',
    configuredSecret: '已通过当前管理密钥登录',
    bootstrapHint: `至少 ${MIN_SECRET_LEN} 位，保存后用于登录后台和调用 /api/admin/*。`,
    tokenLabel: '初始化令牌',
    tokenHint: '服务启动时打印在日志中，用于确认操作者是部署者本人；重启服务会生成新令牌。Docker 部署可执行：',
    secretLabel: '管理密钥',
    confirmLabel: '再次输入确认',
    dataTitle: '数据目录',
    databaseLabel: '数据库',
    cacheLabel: '缓存',
    imageDirLabel: '图片目录',
    monitorTitle: '请求监控',
    monitorEnabled: '记录全部请求',
    monitorDisabled: '关闭请求日志',
    monitorDesc: '开启后写入 usage_logs，用于趋势、成本、API Key 和错误分析。',
    submit: '保存并检测',
    reviewAction: '确认并检测',
    submitting: '正在保存…',
    completeTitle: '检测结果',
    completeSubtitle: '以下结果来自刚刚保存后的运行状态。',
    enterAdmin: '进入后台',
    checkAgain: '重新检测',
    checkService: '服务地址',
    checkSecret: '管理密钥',
    checkSettings: '系统设置',
    checkHealth: '服务健康',
    checkData: '数据目录',
    checkMonitoring: '请求监控',
    saved: '已保存',
    healthOk: '服务可用，账号池 {{available}}/{{total}} 可用',
    healthWarn: '健康接口返回异常',
    settingsSaved: '系统设置已应用',
    dataReady: '数据位置已识别',
    monitoringFull: '已开启完整请求日志',
    monitoringOff: '已关闭请求日志',
    monitoringErrors: '仅记录错误请求',
    unknown: '未检测到',
    errTokenEmpty: '请填写服务日志中的初始化令牌',
    errEmpty: '管理密钥不能为空',
    errTooShort: `管理密钥至少 ${MIN_SECRET_LEN} 位`,
    errTooLong: `管理密钥不可超过 ${MAX_SECRET_LEN} 个字符`,
    errMismatch: '两次输入不一致',
    errServer: '初始化失败，请稍后再试',
    loginSubtitle: '请输入管理密钥登录',
    loginPlaceholder: '请输入 ADMIN_SECRET',
    loginError: '密钥错误，请重新输入',
    loginThrottled: '登录失败次数过多，已暂时锁定，请 {{minutes}} 分钟后再试',
    loginThrottledNoTime: '登录失败次数过多，已暂时锁定，请稍后再试',
    loginButton: '登录',
    loadingText: '加载中…',
  },
  en: {
    bootstrapTitle: 'First-run setup',
    bootstrapSubtitle: 'Set the entry URL, admin secret, data paths, and request monitoring before opening the dashboard.',
    reviewSubtitle: 'The admin secret is already configured. Confirm the entry URL, data paths, and request monitoring before opening the dashboard.',
    serviceTitle: 'Service URL',
    serviceLabel: 'Client base URL',
    serviceDesc: 'Used by OpenAI / Anthropic compatible clients.',
    adminEntry: 'Admin entry',
    apiEntry: 'API entry',
    secretTitle: 'Admin secret',
    configuredSecret: 'Signed in with the current admin secret',
    bootstrapHint: `At least ${MIN_SECRET_LEN} characters. Used for dashboard login and /api/admin/* calls.`,
    tokenLabel: 'Bootstrap token',
    tokenHint: 'Printed in the service log at startup to prove you operate this deployment; restarting the service issues a new one. For Docker deployments run:',
    secretLabel: 'Admin secret',
    confirmLabel: 'Confirm secret',
    dataTitle: 'Data paths',
    databaseLabel: 'Database',
    cacheLabel: 'Cache',
    imageDirLabel: 'Image directory',
    monitorTitle: 'Request monitoring',
    monitorEnabled: 'Record all requests',
    monitorDisabled: 'Disable request logs',
    monitorDesc: 'When enabled, usage_logs powers trends, cost, API key, and error analysis.',
    submit: 'Save and check',
    reviewAction: 'Confirm and check',
    submitting: 'Saving…',
    completeTitle: 'Check results',
    completeSubtitle: 'These results came from the saved runtime state.',
    enterAdmin: 'Open dashboard',
    checkAgain: 'Run checks again',
    checkService: 'Service URL',
    checkSecret: 'Admin secret',
    checkSettings: 'System settings',
    checkHealth: 'Service health',
    checkData: 'Data paths',
    checkMonitoring: 'Request monitoring',
    saved: 'Saved',
    healthOk: 'Service reachable, {{available}}/{{total}} accounts available',
    healthWarn: 'Health endpoint returned an unexpected state',
    settingsSaved: 'System settings applied',
    dataReady: 'Data locations detected',
    monitoringFull: 'Full request logging is enabled',
    monitoringOff: 'Request logging is disabled',
    monitoringErrors: 'Only failed requests are recorded',
    unknown: 'Not detected',
    errTokenEmpty: 'Enter the bootstrap token from the service log',
    errEmpty: 'Admin secret cannot be empty',
    errTooShort: `Admin secret must be at least ${MIN_SECRET_LEN} characters`,
    errTooLong: `Admin secret must not exceed ${MAX_SECRET_LEN} characters`,
    errMismatch: 'The two entries do not match',
    errServer: 'Initialization failed, please retry',
    loginSubtitle: 'Enter your admin secret to sign in',
    loginPlaceholder: 'Enter ADMIN_SECRET',
    loginError: 'Invalid secret, please try again',
    loginThrottled: 'Too many failed attempts. Sign-in is temporarily locked; try again in {{minutes}} min',
    loginThrottledNoTime: 'Too many failed attempts. Sign-in is temporarily locked; please try again later',
    loginButton: 'Sign in',
    loadingText: 'Loading…',
  },
  'zh-TW': {
    bootstrapTitle: '首次設定',
    bootstrapSubtitle: '完成入口、管理金鑰、資料與請求監控設定後再進入後台。',
    reviewSubtitle: '管理金鑰已設定，確認入口、資料與請求監控設定後進入後台。',
    serviceTitle: '服務位址',
    serviceLabel: '用戶端 Base URL',
    serviceDesc: '用於 OpenAI / Anthropic 相容用戶端連線。',
    adminEntry: '後台入口',
    apiEntry: 'API 入口',
    secretTitle: '管理金鑰',
    configuredSecret: '已透過目前管理金鑰登入',
    bootstrapHint: `至少 ${MIN_SECRET_LEN} 位，儲存後用於登入後台和呼叫 /api/admin/*。`,
    tokenLabel: '初始化權杖',
    tokenHint: '服務啟動時會列印在日誌中，用於確認操作者是部署者本人；重啟服務會產生新權杖。Docker 部署可執行：',
    secretLabel: '管理金鑰',
    confirmLabel: '再次輸入確認',
    dataTitle: '資料目錄',
    databaseLabel: '資料庫',
    cacheLabel: '快取',
    imageDirLabel: '圖片目錄',
    monitorTitle: '請求監控',
    monitorEnabled: '記錄全部請求',
    monitorDisabled: '關閉請求日誌',
    monitorDesc: '開啟後寫入 usage_logs，用於趨勢、成本、API Key 和錯誤分析。',
    submit: '儲存並檢測',
    reviewAction: '確認並檢測',
    submitting: '正在儲存…',
    completeTitle: '檢測結果',
    completeSubtitle: '以下結果來自剛剛儲存後的執行狀態。',
    enterAdmin: '進入後台',
    checkAgain: '重新檢測',
    checkService: '服務位址',
    checkSecret: '管理金鑰',
    checkSettings: '系統設定',
    checkHealth: '服務健康',
    checkData: '資料目錄',
    checkMonitoring: '請求監控',
    saved: '已儲存',
    healthOk: '服務可用，帳號池 {{available}}/{{total}} 可用',
    healthWarn: '健康介面回傳異常',
    settingsSaved: '系統設定已套用',
    dataReady: '資料位置已識別',
    monitoringFull: '已開啟完整請求日誌',
    monitoringOff: '已關閉請求日誌',
    monitoringErrors: '僅記錄錯誤請求',
    unknown: '未偵測到',
    errTokenEmpty: '請填寫服務日誌中的初始化權杖',
    errEmpty: '管理金鑰不可為空',
    errTooShort: `管理金鑰至少 ${MIN_SECRET_LEN} 位`,
    errTooLong: `管理金鑰不可超過 ${MAX_SECRET_LEN} 個字元`,
    errMismatch: '兩次輸入不一致',
    errServer: '初始化失敗，請稍後再試',
    loginSubtitle: '請輸入管理金鑰登入',
    loginPlaceholder: '請輸入 ADMIN_SECRET',
    loginError: '金鑰錯誤，請重新輸入',
    loginThrottled: '登入失敗次數過多，已暫時鎖定，請 {{minutes}} 分鐘後再試',
    loginThrottledNoTime: '登入失敗次數過多，已暫時鎖定，請稍後再試',
    loginButton: '登入',
    loadingText: '載入中…',
  },
  ja: {
    bootstrapTitle: '初期セットアップ',
    bootstrapSubtitle: '管理画面を開く前に、接続先 URL、管理シークレット、データパス、リクエスト監視を設定します。',
    reviewSubtitle: '管理シークレットは設定済みです。接続先 URL、データパス、リクエスト監視を確認して管理画面へ進みます。',
    serviceTitle: 'サービス URL',
    serviceLabel: 'クライアント Base URL',
    serviceDesc: 'OpenAI / Anthropic 互換クライアントの接続に使用します。',
    adminEntry: '管理画面入口',
    apiEntry: 'API 入口',
    secretTitle: '管理シークレット',
    configuredSecret: '現在の管理シークレットでログイン済み',
    bootstrapHint: `${MIN_SECRET_LEN} 文字以上。管理画面のログインおよび /api/admin/* 呼び出しに使用します。`,
    tokenLabel: 'ブートストラップトークン',
    tokenHint: 'サービス起動時にログへ出力され、デプロイ管理者であることを確認します。再起動ごとに再発行されます。Docker 環境では次を実行：',
    secretLabel: '管理シークレット',
    confirmLabel: '確認のため再入力',
    dataTitle: 'データパス',
    databaseLabel: 'データベース',
    cacheLabel: 'キャッシュ',
    imageDirLabel: '画像ディレクトリ',
    monitorTitle: 'リクエスト監視',
    monitorEnabled: '全リクエストを記録',
    monitorDisabled: 'リクエストログを無効化',
    monitorDesc: '有効にすると usage_logs に記録され、推移・コスト・API Key・エラー分析に利用されます。',
    submit: '保存して診断',
    reviewAction: '確認して診断',
    submitting: '保存中…',
    completeTitle: '診断結果',
    completeSubtitle: '保存直後のランタイム状態から取得した結果です。',
    enterAdmin: '管理画面へ',
    checkAgain: '再診断',
    checkService: 'サービス URL',
    checkSecret: '管理シークレット',
    checkSettings: 'システム設定',
    checkHealth: 'サービス稼働',
    checkData: 'データパス',
    checkMonitoring: 'リクエスト監視',
    saved: '保存済み',
    healthOk: 'サービス稼働中（利用可能アカウント {{available}}/{{total}}）',
    healthWarn: 'ヘルスチェックが異常な状態を返しました',
    settingsSaved: 'システム設定を適用しました',
    dataReady: 'データ保存先を確認しました',
    monitoringFull: '全リクエストログが有効です',
    monitoringOff: 'リクエストログは無効です',
    monitoringErrors: 'エラーリクエストのみ記録',
    unknown: '未検出',
    errTokenEmpty: 'サービスログに出力されたブートストラップトークンを入力してください',
    errEmpty: '管理シークレットは空にできません',
    errTooShort: `管理シークレットは ${MIN_SECRET_LEN} 文字以上必要です`,
    errTooLong: `管理シークレットは ${MAX_SECRET_LEN} 文字以内にしてください`,
    errMismatch: '入力したシークレットが一致しません',
    errServer: '初期化に失敗しました。しばらくしてから再試行してください',
    loginSubtitle: '管理シークレットを入力してログイン',
    loginPlaceholder: 'ADMIN_SECRET を入力',
    loginError: 'シークレットが正しくありません。再入力してください',
    loginThrottled: 'ログイン失敗が多すぎます。一時ロック中のため {{minutes}} 分後に再試行してください',
    loginThrottledNoTime: 'ログイン失敗が多すぎます。一時ロック中のためしばらくしてから再試行してください',
    loginButton: 'ログイン',
    loadingText: '読み込み中…',
  },
} as const

function browserOrigin() {
  return typeof window === 'undefined' ? '' : window.location.origin
}

function initialServiceURL() {
  if (typeof window === 'undefined') return ''
  return window.localStorage.getItem(SETUP_SERVICE_URL_KEY) || browserOrigin()
}

function shouldShowSetupReview() {
  if (typeof window === 'undefined') return false
  return window.localStorage.getItem(SETUP_REVIEW_DONE_KEY) !== '1'
}

function markSetupReviewDone() {
  if (typeof window === 'undefined') return
  window.localStorage.setItem(SETUP_REVIEW_DONE_KEY, '1')
}

function cleanServiceURL(value: string) {
  return value.trim().replace(/\/+$/, '')
}

function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error || '')
}

function interpolate(template: string, values: Record<string, string | number>) {
  return Object.entries(values).reduce(
    (result, [key, value]) => result.replace(`{{${key}}}`, String(value)),
    template
  )
}

function setupDataDetail(settings: SystemSettings | null, setup: BootstrapSetupInfo | null, unknown: string) {
  const databaseLabel = settings?.database_label || setup?.database?.label || setup?.database?.driver || unknown
  const databaseLocation = setup?.database?.location
  const imageDir = setup?.data?.image_local_dir || unknown
  const imageBackend = settings?.image_storage_backend || setup?.data?.image_storage_backend || 'local'
  const parts = [
    databaseLocation ? `${databaseLabel}: ${databaseLocation}` : databaseLabel,
    `Images: ${imageBackend}${imageDir ? ` (${imageDir})` : ''}`,
  ]
  return parts.join(' · ')
}

function setupMonitoringDetail(
  mode: string,
  copy: { monitoringOff: string; monitoringErrors: string; monitoringFull: string }
) {
  if (mode === 'off') return copy.monitoringOff
  if (mode === 'errors') return copy.monitoringErrors
  return copy.monitoringFull
}

function AuthBackdrop() {
  return <AuthGatewayBackdrop />
}

function PanelShell({
  children,
  siteName,
  logoSrc,
  subtitle,
}: {
  children: ReactNode
  siteName: string
  logoSrc: string
  subtitle: string
}) {
  return (
    <div className="relative flex min-h-dvh items-center justify-center bg-background px-4 py-10">
      <AuthBackdrop />
      <div className="relative z-10 w-full max-w-[920px]">
        <div className="mb-7 text-center">
          <div className="auth-glass-hub mx-auto mb-4 inline-flex size-[72px] items-center justify-center rounded-[22px] p-2">
            <img src={logoSrc} alt={siteName} className="relative z-10 size-full rounded-[15px] object-cover shadow-sm" />
          </div>
          <h1 className="text-[28px] font-bold tracking-tight text-foreground">{siteName}</h1>
          <p className="mx-auto mt-1.5 max-w-lg text-sm leading-relaxed text-muted-foreground">{subtitle}</p>
        </div>
        {children}
      </div>
    </div>
  )
}

function SetupCard({
  icon,
  title,
  children,
}: {
  icon: ReactNode
  title: string
  children: ReactNode
}) {
  return (
    <section className="rounded-2xl border border-border/80 bg-card/90 p-5 shadow-sm backdrop-blur-sm">
      <div className="mb-4 flex items-center gap-2.5">
        <div className="flex size-9 items-center justify-center rounded-xl bg-primary/10 text-primary ring-1 ring-primary/15">
          {icon}
        </div>
        <h2 className="text-base font-bold text-foreground">{title}</h2>
      </div>
      {children}
    </section>
  )
}

function InfoTile({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0 rounded-md border border-border bg-muted/25 px-3 py-2.5">
      <div className="text-[11px] font-bold uppercase text-muted-foreground">{label}</div>
      <div className="mt-1 break-words font-mono text-[13px] text-foreground">{value}</div>
    </div>
  )
}

function CheckRow({ check }: { check: SetupCheck }) {
  const tone =
    check.status === 'success'
      ? 'text-emerald-600 dark:text-emerald-400'
      : check.status === 'warning'
        ? 'text-amber-600 dark:text-amber-400'
        : 'text-red-600 dark:text-red-400'
  return (
    <div className="flex items-start gap-3 rounded-md border border-border bg-muted/20 p-3">
      {check.status === 'success' ? (
        <CheckCircle2 className={`mt-0.5 size-4 shrink-0 ${tone}`} />
      ) : (
        <CircleAlert className={`mt-0.5 size-4 shrink-0 ${tone}`} />
      )}
      <div className="min-w-0">
        <div className="text-sm font-semibold text-foreground">{check.label}</div>
        <div className="mt-0.5 break-words text-xs leading-relaxed text-muted-foreground">{check.detail}</div>
      </div>
    </div>
  )
}

export default function AuthGate({ children }: PropsWithChildren) {
  const { t, i18n } = useTranslation()
  const lang = normalizeAppLanguage(i18n.language || 'zh')
  const copy = COPY[lang]
  const { siteName, siteLogo, defaultLogo } = useBranding()
  const logoSrc = siteLogo || defaultLogo

  const [status, setStatus] = useState<AuthStatus>('checking')
  const [inputKey, setInputKey] = useState('')
  const [showKey, setShowKey] = useState(false)
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  const [bootstrapSetup, setBootstrapSetup] = useState<BootstrapSetupInfo | null>(null)
  const [bsServiceUrl, setBsServiceUrl] = useState(initialServiceURL)
  const [bsMonitoringEnabled, setBsMonitoringEnabled] = useState(true)
  const [bsToken, setBsToken] = useState('')
  const [bsSecret, setBsSecret] = useState('')
  const [bsConfirm, setBsConfirm] = useState('')
  const [bsError, setBsError] = useState('')
  const [bsSubmitting, setBsSubmitting] = useState(false)
  const [setupChecks, setSetupChecks] = useState<SetupCheck[]>([])

  const loadSetupReview = useCallback(async () => {
    try {
      const setup = await api.getSetupHints()
      setBootstrapSetup(setup)
      if (setup.service_url) {
        setBsServiceUrl((current) => current || setup.service_url || browserOrigin())
      }
      if (setup.usage?.log_mode) {
        setBsMonitoringEnabled(setup.usage.log_mode !== 'off')
      }
    } catch {
      setBootstrapSetup(null)
    }
    setStatus('setup_review')
  }, [])

  const checkAuth = useCallback(async () => {
    try {
      const bsRes = await fetch('/api/admin/bootstrap-status')
      if (bsRes.ok) {
        const bs = (await bsRes.json()) as BootstrapStatusResponse
        if (bs.needs_bootstrap) {
          setBootstrapSetup(bs.setup ?? null)
          if (bs.setup?.service_url) {
            setBsServiceUrl((current) => current || bs.setup?.service_url || browserOrigin())
          }
          if (bs.setup?.usage?.log_mode) {
            setBsMonitoringEnabled(bs.setup.usage.log_mode !== 'off')
          }
          setStatus('need_bootstrap')
          return
        }
      }

      const headers: Record<string, string> = {}
      const key = getAdminKey()
      if (key) headers['X-Admin-Key'] = key
      const res = await fetch('/api/admin/health', { headers })
      if (res.status === 401) {
        // 仅 401 才代表密钥确实无效，此时才清除并要求重新登录
        setAdminKey('')
        setStatus('need_login')
      } else if (res.status === 503) {
        setStatus('need_bootstrap')
      } else if (!res.ok) {
        // 5xx/网关错误等多为服务重启或反代瞬时故障，保留密钥不强制登出；
        // 有密钥时乐观地维持登录态（下一轮轮询若返回 401 会纠正），
        // 无密钥则停留在登录页。
        if (key) {
          setStatus('authenticated')
        } else {
          setStatus('need_login')
        }
      } else {
        if (key && shouldShowSetupReview()) {
          await loadSetupReview()
        } else {
          setStatus('authenticated')
        }
      }
    } catch {
      // 网络异常（断网、连接中断、标签页休眠唤醒等）不应清除密钥；
      // 有密钥时乐观维持登录态，无密钥则停留登录页。
      if (getAdminKey()) {
        setStatus('authenticated')
      } else {
        setStatus('need_login')
      }
    }
  }, [loadSetupReview])

  useEffect(() => {
    void checkAuth()
  }, [checkAuth])

  useEffect(() => {
    const timer = window.setInterval(() => {
      void checkAuth()
    }, 30000)

    const handleAuthRequired = () => {
      setError('')
      setInputKey('')
      void checkAuth()
    }

    const handleStorage = (event: StorageEvent) => {
      if (event.key === 'admin_auth_reset_at') {
        handleAuthRequired()
      }
    }

    window.addEventListener(ADMIN_AUTH_REQUIRED_EVENT, handleAuthRequired)
    window.addEventListener('storage', handleStorage)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener(ADMIN_AUTH_REQUIRED_EVENT, handleAuthRequired)
      window.removeEventListener('storage', handleStorage)
    }
  }, [checkAuth])

  const buildSetupChecks = useCallback(async (serviceUrl: string, monitoringEnabled: boolean) => {
    const checks: SetupCheck[] = [
      {
        id: 'service',
        label: copy.checkService,
        status: serviceUrl ? 'success' : 'warning',
        detail: serviceUrl || copy.unknown,
      },
      {
        id: 'secret',
        label: copy.checkSecret,
        status: 'success',
        detail: copy.saved,
      },
    ]

    let settings: SystemSettings | null = null
    try {
      settings = await api.updateSettings({
        usage_log_mode: monitoringEnabled ? 'full' : 'off',
      })
      checks.push({
        id: 'settings',
        label: copy.checkSettings,
        status: 'success',
        detail: copy.settingsSaved,
      })
    } catch (err) {
      checks.push({
        id: 'settings',
        label: copy.checkSettings,
        status: 'warning',
        detail: errorMessage(err) || copy.healthWarn,
      })
    }

    try {
      const health = await api.getHealth()
      const ok = health.status === 'ok'
      checks.push({
        id: 'health',
        label: copy.checkHealth,
        status: ok ? 'success' : 'warning',
        detail: ok
          ? interpolate(copy.healthOk, { available: health.available, total: health.total })
          : copy.healthWarn,
      })
    } catch (err) {
      checks.push({
        id: 'health',
        label: copy.checkHealth,
        status: 'error',
        detail: errorMessage(err) || copy.healthWarn,
      })
    }

    if (!settings) {
      try {
        settings = await api.getSettings()
      } catch {
        settings = null
      }
    }

    checks.push({
      id: 'data',
      label: copy.checkData,
      status: 'success',
      detail: setupDataDetail(settings, bootstrapSetup, copy.unknown),
    })

    const usageMode = settings?.usage_log_mode || (monitoringEnabled ? 'full' : 'off')
    checks.push({
      id: 'monitoring',
      label: copy.checkMonitoring,
      status: usageMode === 'off' ? 'warning' : 'success',
      detail: setupMonitoringDetail(usageMode, copy),
    })

    setSetupChecks(checks)
  }, [bootstrapSetup, copy])

  const handleLogin = async () => {
    if (!inputKey.trim()) {
      setError(t('auth.error'))
      return
    }
    setSubmitting(true)
    setError('')
    try {
      const res = await fetch('/api/admin/health', {
        headers: { 'X-Admin-Key': inputKey.trim() },
      })
      if (res.status === 401) {
        setError(copy.loginError)
      } else if (res.status === 429) {
        // 后端按 IP 锁定：锁定期间不比对密钥，正确密钥也会被拒，不能提示成"密钥错误"。
        const retrySeconds = Number.parseInt(res.headers.get('Retry-After') ?? '', 10)
        setError(
          Number.isFinite(retrySeconds) && retrySeconds > 0
            ? interpolate(copy.loginThrottled, { minutes: Math.ceil(retrySeconds / 60) })
            : copy.loginThrottledNoTime,
        )
      } else if (res.status === 503) {
        setStatus('need_bootstrap')
      } else if (!res.ok) {
        setError(copy.loginError)
      } else {
        setAdminKey(inputKey.trim())
        if (shouldShowSetupReview()) {
          await loadSetupReview()
        } else {
          setStatus('authenticated')
        }
      }
    } catch {
      setError(copy.loginError)
    } finally {
      setSubmitting(false)
    }
  }

  const handleBootstrap = async () => {
    setBsError('')
    const token = bsToken.trim()
    const secret = bsSecret.trim()
    const confirm = bsConfirm.trim()
    const serviceUrl = cleanServiceURL(bsServiceUrl || bootstrapSetup?.service_url || browserOrigin())
    if (!token) {
      setBsError(copy.errTokenEmpty)
      return
    }
    if (!secret) {
      setBsError(copy.errEmpty)
      return
    }
    if (secret.length < MIN_SECRET_LEN) {
      setBsError(copy.errTooShort)
      return
    }
    if (secret.length > MAX_SECRET_LEN) {
      setBsError(copy.errTooLong)
      return
    }
    if (secret !== confirm) {
      setBsError(copy.errMismatch)
      return
    }
    setBsSubmitting(true)
    setSetupChecks([])
    try {
      const res = await fetch('/api/admin/bootstrap', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ admin_secret: secret, bootstrap_token: token }),
      })
      if (!res.ok) {
        const body = (await res.json().catch(() => ({}))) as { error?: string }
        setBsError(body.error || copy.errServer)
        return
      }
      setAdminKey(secret)
      if (typeof window !== 'undefined' && serviceUrl) {
        window.localStorage.setItem(SETUP_SERVICE_URL_KEY, serviceUrl)
      }
      setBsServiceUrl(serviceUrl)
      setBsToken('')
      setBsSecret('')
      setBsConfirm('')
      await buildSetupChecks(serviceUrl, bsMonitoringEnabled)
      markSetupReviewDone()
      setStatus('setup_complete')
    } catch {
      setBsError(copy.errServer)
    } finally {
      setBsSubmitting(false)
    }
  }

  const handleSetupReview = async () => {
    const serviceUrl = cleanServiceURL(bsServiceUrl || bootstrapSetup?.service_url || browserOrigin())
    setBsSubmitting(true)
    setBsError('')
    setSetupChecks([])
    try {
      if (typeof window !== 'undefined' && serviceUrl) {
        window.localStorage.setItem(SETUP_SERVICE_URL_KEY, serviceUrl)
      }
      setBsServiceUrl(serviceUrl)
      await buildSetupChecks(serviceUrl, bsMonitoringEnabled)
      markSetupReviewDone()
      setStatus('setup_complete')
    } catch {
      setBsError(copy.errServer)
    } finally {
      setBsSubmitting(false)
    }
  }

  if (status === 'checking') {
    return (
      <div className="relative flex min-h-dvh items-center justify-center bg-background">
        <AuthBackdrop />
        <div className="relative z-10 text-center">
          <div className="mx-auto mb-3 flex size-12 items-center justify-center rounded-2xl bg-card/80 shadow-sm ring-1 ring-border/80">
            <div className="size-6 animate-spin rounded-full border-[2.5px] border-primary/25 border-t-primary" />
          </div>
          <p className="text-sm text-muted-foreground">{copy.loadingText}</p>
        </div>
      </div>
    )
  }

  if (status === 'need_bootstrap') {
    const serviceUrl = cleanServiceURL(bsServiceUrl || bootstrapSetup?.service_url || browserOrigin())
    const adminUrl = serviceUrl ? `${serviceUrl}/admin/` : bootstrapSetup?.admin_url || copy.unknown
    const apiUrl = serviceUrl ? `${serviceUrl}/v1` : bootstrapSetup?.api_base_url || copy.unknown
    const databaseValue = [
      bootstrapSetup?.database?.label || bootstrapSetup?.database?.driver || copy.unknown,
      bootstrapSetup?.database?.location,
    ].filter(Boolean).join(' · ')
    const cacheValue = bootstrapSetup?.cache?.label || bootstrapSetup?.cache?.driver || copy.unknown
    const imageValue = [
      bootstrapSetup?.data?.image_storage_backend || 'local',
      bootstrapSetup?.data?.image_local_dir || copy.unknown,
    ].filter(Boolean).join(' · ')

    return (
      <PanelShell siteName={siteName} logoSrc={logoSrc} subtitle={copy.bootstrapSubtitle}>
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1.08fr)_minmax(320px,0.92fr)]">
          <div className="space-y-4">
            <SetupCard icon={<Server className="size-4" />} title={copy.serviceTitle}>
              <label className="block text-sm font-semibold text-foreground">{copy.serviceLabel}</label>
              <input
                type="url"
                value={bsServiceUrl}
                onChange={(e) => setBsServiceUrl(e.target.value)}
                className="mt-2 h-10 w-full rounded-md border border-input bg-background px-3.5 font-mono text-[14px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/10"
              />
              <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{copy.serviceDesc}</p>
              <div className="mt-3 grid gap-2 sm:grid-cols-2">
                <InfoTile label={copy.adminEntry} value={adminUrl} />
                <InfoTile label={copy.apiEntry} value={apiUrl} />
              </div>
            </SetupCard>

            <SetupCard icon={<Database className="size-4" />} title={copy.dataTitle}>
              <div className="grid gap-2 sm:grid-cols-3">
                <InfoTile label={copy.databaseLabel} value={databaseValue || copy.unknown} />
                <InfoTile label={copy.cacheLabel} value={cacheValue} />
                <InfoTile label={copy.imageDirLabel} value={imageValue} />
              </div>
            </SetupCard>
          </div>

          <div className="space-y-4">
            <SetupCard icon={<KeyRound className="size-4" />} title={copy.secretTitle}>
              <p className="text-xs leading-relaxed text-muted-foreground">{copy.bootstrapHint}</p>
              <div className="mt-4 space-y-4">
                <div>
                  <label className="mb-2 block text-sm font-semibold text-foreground">{copy.tokenLabel}</label>
                  <input
                    type="text"
                    value={bsToken}
                    onChange={(e) => { setBsToken(e.target.value); setBsError('') }}
                    autoComplete="off"
                    spellCheck={false}
                    className="h-10 w-full rounded-md border border-input bg-background px-3.5 font-mono text-[14px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/10"
                    autoFocus
                  />
                  <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{copy.tokenHint}</p>
                  <code className="mt-1.5 block break-all rounded-md bg-muted/40 px-2.5 py-1.5 font-mono text-[12px] text-foreground">
                    {BOOTSTRAP_TOKEN_LOG_COMMAND}
                  </code>
                </div>

                <div>
                  <label className="mb-2 block text-sm font-semibold text-foreground">{copy.secretLabel}</label>
                  <input
                    type="password"
                    value={bsSecret}
                    onChange={(e) => { setBsSecret(e.target.value); setBsError('') }}
                    className="h-10 w-full rounded-md border border-input bg-background px-3.5 text-[15px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/10"
                  />
                </div>

                <div>
                  <label className="mb-2 block text-sm font-semibold text-foreground">{copy.confirmLabel}</label>
                  <input
                    type="password"
                    value={bsConfirm}
                    onChange={(e) => { setBsConfirm(e.target.value); setBsError('') }}
                    onKeyDown={(e) => { if (e.key === 'Enter') void handleBootstrap() }}
                    className="h-10 w-full rounded-md border border-input bg-background px-3.5 text-[15px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/10"
                  />
                </div>
              </div>
            </SetupCard>

            <SetupCard icon={<MonitorCheck className="size-4" />} title={copy.monitorTitle}>
              <button
                type="button"
                onClick={() => setBsMonitoringEnabled((enabled) => !enabled)}
                className="flex w-full items-center justify-between gap-3 rounded-md border border-border bg-muted/25 px-3 py-3 text-left transition-colors hover:bg-muted/40"
              >
                <span>
                  <span className="block text-sm font-semibold text-foreground">
                    {bsMonitoringEnabled ? copy.monitorEnabled : copy.monitorDisabled}
                  </span>
                  <span className="mt-1 block text-xs leading-relaxed text-muted-foreground">{copy.monitorDesc}</span>
                </span>
                <span
                  className={`relative h-6 w-11 shrink-0 rounded-full transition-colors ${bsMonitoringEnabled ? 'bg-primary' : 'bg-muted-foreground/30'}`}
                  aria-hidden="true"
                >
                  <span
                    className={`absolute top-1 size-4 rounded-full bg-white shadow-sm transition-transform ${bsMonitoringEnabled ? 'translate-x-6' : 'translate-x-1'}`}
                  />
                </span>
              </button>

              {bsError && (
                <div className="mt-4 rounded-md border border-red-500/20 bg-red-500/5 px-3 py-2 text-sm font-medium text-red-500">
                  {bsError}
                </div>
              )}

              <button
                onClick={() => void handleBootstrap()}
                disabled={bsSubmitting}
                className="mt-4 flex h-10 w-full items-center justify-center gap-2 rounded-md bg-primary px-4 text-[15px] font-semibold text-primary-foreground shadow-sm transition-colors hover:bg-primary/90 disabled:opacity-50"
              >
                {bsSubmitting ? <RefreshCw className="size-4 animate-spin" /> : <ShieldCheck className="size-4" />}
                {bsSubmitting ? copy.submitting : copy.submit}
              </button>
            </SetupCard>
          </div>
        </div>
      </PanelShell>
    )
  }

  if (status === 'setup_review') {
    const serviceUrl = cleanServiceURL(bsServiceUrl || bootstrapSetup?.service_url || browserOrigin())
    const adminUrl = serviceUrl ? `${serviceUrl}/admin/` : bootstrapSetup?.admin_url || copy.unknown
    const apiUrl = serviceUrl ? `${serviceUrl}/v1` : bootstrapSetup?.api_base_url || copy.unknown
    const databaseValue = [
      bootstrapSetup?.database?.label || bootstrapSetup?.database?.driver || copy.unknown,
      bootstrapSetup?.database?.location,
    ].filter(Boolean).join(' · ')
    const cacheValue = bootstrapSetup?.cache?.label || bootstrapSetup?.cache?.driver || copy.unknown
    const imageValue = [
      bootstrapSetup?.data?.image_storage_backend || 'local',
      bootstrapSetup?.data?.image_local_dir || copy.unknown,
    ].filter(Boolean).join(' · ')

    return (
      <PanelShell siteName={siteName} logoSrc={logoSrc} subtitle={copy.reviewSubtitle}>
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1.08fr)_minmax(320px,0.92fr)]">
          <div className="space-y-4">
            <SetupCard icon={<Server className="size-4" />} title={copy.serviceTitle}>
              <label className="block text-sm font-semibold text-foreground">{copy.serviceLabel}</label>
              <input
                type="url"
                value={bsServiceUrl}
                onChange={(e) => setBsServiceUrl(e.target.value)}
                className="mt-2 h-10 w-full rounded-md border border-input bg-background px-3.5 font-mono text-[14px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/10"
              />
              <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{copy.serviceDesc}</p>
              <div className="mt-3 grid gap-2 sm:grid-cols-2">
                <InfoTile label={copy.adminEntry} value={adminUrl} />
                <InfoTile label={copy.apiEntry} value={apiUrl} />
              </div>
            </SetupCard>

            <SetupCard icon={<Database className="size-4" />} title={copy.dataTitle}>
              <div className="grid gap-2 sm:grid-cols-3">
                <InfoTile label={copy.databaseLabel} value={databaseValue || copy.unknown} />
                <InfoTile label={copy.cacheLabel} value={cacheValue} />
                <InfoTile label={copy.imageDirLabel} value={imageValue} />
              </div>
            </SetupCard>
          </div>

          <div className="space-y-4">
            <SetupCard icon={<KeyRound className="size-4" />} title={copy.secretTitle}>
              <div className="flex items-start gap-3 rounded-md border border-emerald-500/20 bg-emerald-500/5 p-3">
                <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                <div className="min-w-0">
                  <div className="text-sm font-semibold text-foreground">{copy.saved}</div>
                  <div className="mt-0.5 text-xs leading-relaxed text-muted-foreground">{copy.configuredSecret}</div>
                </div>
              </div>
            </SetupCard>

            <SetupCard icon={<MonitorCheck className="size-4" />} title={copy.monitorTitle}>
              <button
                type="button"
                onClick={() => setBsMonitoringEnabled((enabled) => !enabled)}
                className="flex w-full items-center justify-between gap-3 rounded-md border border-border bg-muted/25 px-3 py-3 text-left transition-colors hover:bg-muted/40"
              >
                <span>
                  <span className="block text-sm font-semibold text-foreground">
                    {bsMonitoringEnabled ? copy.monitorEnabled : copy.monitorDisabled}
                  </span>
                  <span className="mt-1 block text-xs leading-relaxed text-muted-foreground">{copy.monitorDesc}</span>
                </span>
                <span
                  className={`relative h-6 w-11 shrink-0 rounded-full transition-colors ${bsMonitoringEnabled ? 'bg-primary' : 'bg-muted-foreground/30'}`}
                  aria-hidden="true"
                >
                  <span
                    className={`absolute top-1 size-4 rounded-full bg-white shadow-sm transition-transform ${bsMonitoringEnabled ? 'translate-x-6' : 'translate-x-1'}`}
                  />
                </span>
              </button>

              {bsError && (
                <div className="mt-4 rounded-md border border-red-500/20 bg-red-500/5 px-3 py-2 text-sm font-medium text-red-500">
                  {bsError}
                </div>
              )}

              <button
                onClick={() => void handleSetupReview()}
                disabled={bsSubmitting}
                className="mt-4 flex h-10 w-full items-center justify-center gap-2 rounded-md bg-primary px-4 text-[15px] font-semibold text-primary-foreground shadow-sm transition-colors hover:bg-primary/90 disabled:opacity-50"
              >
                {bsSubmitting ? <RefreshCw className="size-4 animate-spin" /> : <ShieldCheck className="size-4" />}
                {bsSubmitting ? copy.submitting : copy.reviewAction}
              </button>
            </SetupCard>
          </div>
        </div>
      </PanelShell>
    )
  }

  if (status === 'setup_complete') {
    return (
      <PanelShell siteName={siteName} logoSrc={logoSrc} subtitle={copy.completeSubtitle}>
        <div className="mx-auto max-w-[640px] rounded-2xl border border-border/80 bg-card/90 p-5 shadow-lg backdrop-blur-sm sm:p-6">
          <div className="mb-4 flex items-center gap-2.5">
            <div className="flex size-9 items-center justify-center rounded-xl bg-emerald-500/10 text-emerald-600 ring-1 ring-emerald-500/20 dark:text-emerald-400">
              <CheckCircle2 className="size-4" />
            </div>
            <h2 className="text-base font-bold text-foreground">{copy.completeTitle}</h2>
          </div>
          <div className="space-y-2">
            {setupChecks.map((check) => (
              <CheckRow key={check.id} check={check} />
            ))}
          </div>
          <button
            onClick={() => {
              markSetupReviewDone()
              setStatus('authenticated')
            }}
            className="mt-5 flex h-11 w-full items-center justify-center gap-2 rounded-xl bg-primary px-4 text-[15px] font-semibold text-primary-foreground shadow-sm transition-colors hover:bg-primary/90"
          >
            {copy.enterAdmin}
            <ArrowRight className="size-4" />
          </button>
        </div>
      </PanelShell>
    )
  }

  if (status === 'need_login') {
    return (
      <div className="relative flex min-h-dvh items-center justify-center bg-background px-4 py-10">
        <AuthBackdrop />
        <div className="relative z-10 mx-auto w-full max-w-[540px]">
          <div className="mb-6 text-center">
            <AuthRoutingHero siteName={siteName} logoSrc={logoSrc} />
            <h1 className="text-[28px] font-bold tracking-tight text-foreground">{siteName}</h1>
            <p className="mt-1.5 text-sm text-muted-foreground">{copy.loginSubtitle}</p>
          </div>

          <div className="auth-login-card relative mx-auto w-full max-w-[420px] overflow-hidden rounded-2xl p-6 sm:p-7">
            {/* Subtle signature 3-tone prism highlight rim along the top edge */}
            <div
              aria-hidden
              className="pointer-events-none absolute inset-x-10 top-0 h-[1.5px] bg-gradient-to-r from-transparent via-sky-400/75 via-50% to-transparent dark:via-cyan-400/80"
            />
            <div className="mb-5 flex items-center justify-between gap-3">
              <div className="flex items-center gap-2.5">
                <div className="flex size-9 items-center justify-center rounded-xl bg-gradient-to-br from-sky-500/12 via-primary/10 to-violet-500/14 text-primary ring-1 ring-primary/15">
                  <KeyRound className="size-4" />
                </div>
                <div>
                  <div className="text-sm font-semibold text-foreground">{t('settings.adminSecret')}</div>
                  <div className="font-mono text-[11px] text-muted-foreground">ADMIN_SECRET</div>
                </div>
              </div>
              <span className="inline-flex items-center gap-1.5 rounded-full border border-border/70 bg-background/70 px-2.5 py-1 font-mono text-[10.5px] font-medium text-muted-foreground backdrop-blur-sm">
                <span className="size-1.5 rounded-full bg-emerald-500 shadow-[0_0_6px_rgba(16,185,129,0.75)]" />
                GATEWAY
              </span>
            </div>
            <div className="space-y-4">
              <div className="relative">
                <KeyRound
                  aria-hidden
                  className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground/75"
                />
                <input
                  type={showKey ? 'text' : 'password'}
                  value={inputKey}
                  onChange={(e) => { setInputKey(e.target.value); setError('') }}
                  onKeyDown={(e) => { if (e.key === 'Enter') void handleLogin() }}
                  placeholder={copy.loginPlaceholder}
                  autoFocus
                  className="h-11 w-full rounded-xl border border-input bg-background/80 pl-10 pr-10 text-[15px] outline-none transition-all focus:border-primary/40 focus:ring-2 focus:ring-primary/15"
                />
                <button
                  type="button"
                  onClick={() => setShowKey((prev) => !prev)}
                  aria-label={showKey ? 'Hide secret' : 'Show secret'}
                  className="absolute right-2.5 top-1/2 flex size-7 -translate-y-1/2 items-center justify-center rounded-lg text-muted-foreground/80 transition-colors hover:bg-muted/70 hover:text-foreground"
                >
                  {showKey ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                </button>
              </div>

              {error && (
                <div className="rounded-lg border border-red-500/20 bg-red-500/8 px-3 py-2 text-sm font-medium text-red-600 dark:text-red-400">
                  {error}
                </div>
              )}

              <button
                onClick={() => void handleLogin()}
                disabled={submitting}
                className="group flex h-11 w-full items-center justify-center gap-2 rounded-xl bg-primary text-[15px] font-semibold text-primary-foreground shadow-sm transition-all hover:bg-primary/90 hover:shadow-md disabled:opacity-50"
              >
                {submitting ? (
                  <RefreshCw className="size-4 animate-spin" />
                ) : (
                  <ArrowRight className="size-4 transition-transform duration-200 group-hover:translate-x-0.5" />
                )}
                {submitting ? copy.loadingText : copy.loginButton}
              </button>
            </div>
          </div>
        </div>
      </div>
    )
  }

  return <>{children}</>
}

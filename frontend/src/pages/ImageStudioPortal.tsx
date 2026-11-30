import { formatImageStudioQuota } from '../lib/imageStudioQuota'
import {
  IMAGE_STYLE_PRESETS,
  aspectFromSize,
  imageQualityOptions,
  normalizeImageQualityForModel,
  sizeForAspect,
} from '../lib/imageStudioModels'
import {
  assetResolution,
  blobToDataURL,
  copyImageBlobToClipboard,
  extractImageFilesFromClipboard,
  imageAssetFormat,
  resolveAssetAspectRatio,
} from '../lib/imageStudioMedia'
import {
  selectImageAssets,
  selectImageJobs,
  type ImageOrientation,
} from '../lib/imageStudioCollections'
import { type FormEvent, type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { NavLink, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  Clock3,
  Columns3,
  Copy,
  Download,
  Expand,
  Eye,
  EyeOff,
  Grid2X2,
  History,
  Image as ImageIcon,
  ImagePlus,
  Images,
  KeyRound,
  Languages,
  Lightbulb,
  Loader2,
  LogIn,
  LogOut,
  Pencil,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import { api } from '../api'
import { useBranding } from '../branding'
import Pagination from '../components/Pagination'
import type { CreateImageJobPayload, ImageAsset, ImageGenerationJob, ImageStudioQuota } from '../types'
import { getErrorMessage } from '../utils/error'
import { formatBeijingTime, formatRelativeTime } from '../utils/time'
import { CinematicThemeSwitcher } from '@/components/ui/cinematic-theme-switcher'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { cn } from '@/lib/utils'
import { SegmentedPillGroup } from '@/components/ui/segmented-pill-group'
import { GlideMenu, PixelLoader, ShimmerText, ValuePill } from '@/components/ui/beautiful'
import { StudioArtwork, type StudioScene } from '@/components/image-studio/StudioArtwork'
import { PortalQuota } from '@/components/image-studio/PortalQuota'
import { ModelTierSelector } from '@/components/image-studio/ModelTierSelector'
import { AspectRatioGrid } from '@/components/image-studio/AspectRatioGrid'
import { StylePresetGrid } from '@/components/image-studio/StylePresetGrid'
import { ReferenceImagePanel } from '@/components/image-studio/ReferenceImagePanel'
import { GalleryReferencePickerDialog } from '@/components/image-studio/GalleryReferencePickerDialog'
import { StudioStageCanvas } from '@/components/image-studio/StudioStageCanvas'
import { StudioFilmstrip } from '@/components/image-studio/StudioFilmstrip'
import { EnhancedLightboxDialog } from '@/components/image-studio/EnhancedLightboxDialog'
import { StudioCollectionSearch } from '@/components/image-studio/StudioCollectionChrome'
import '../components/image-studio/studio-shared.css'
import './image-studio-portal.css'
import './image-studio-collections.css'

const STORAGE_KEY = 'codex2api_image_studio_api_key'
const PORTAL_VIEWS = ['studio', 'history', 'gallery'] as const
type PortalView = (typeof PORTAL_VIEWS)[number]
const PORTAL_JOB_STATUSES = ['queued', 'running', 'succeeded', 'failed'] as const
type PortalJobStatusFilter = 'all' | (typeof PORTAL_JOB_STATUSES)[number]

const FORMAT_OPTIONS = [
  { label: 'PNG', value: 'png' },
  { label: 'JPEG', value: 'jpeg' },
  { label: 'WebP', value: 'webp' },
]
const MAX_INPUT_IMAGES = 4
const HISTORY_PAGE_SIZE = 20
const GALLERY_PAGE_SIZE = 16
const RECENT_JOB_COUNT = 12
const PORTAL_INSPIRATIONS: Array<{ scene: StudioScene; size: string; styleID: string }> = [
  { scene: 'landscape', size: '1536x864', styleID: 'cinematic' },
  { scene: 'product', size: '1024x1024', styleID: 'commerce' },
  { scene: 'architecture', size: '864x1536', styleID: 'wallpaper' },
]

function PortalInspiration({ onSelect }: { onSelect: (scene: StudioScene, size: string, styleID: string) => void }) {
  const { t } = useTranslation()
  return (
    <div className="portal-inspiration animate-image-studio-fade-in">
      <span className="portal-eyebrow"><Lightbulb className="size-3.5" />{t('imageStudioPortal.design.inspirationEyebrow')}</span>
      <h2>{t('imageStudioPortal.design.inspirationTitle')}</h2>
      <p>{t('imageStudioPortal.design.inspirationDesc')}</p>
      <div className="portal-inspiration-grid">
        {PORTAL_INSPIRATIONS.map(({ scene, size, styleID }) => (
          <Button key={scene} type="button" variant="ghost" className="portal-inspiration-card" onClick={() => onSelect(scene, size, styleID)}>
            <div className="portal-inspiration-art">
              <StudioArtwork scene={scene} className="size-full" />
              <span className="portal-inspiration-size">{size.replace('x', '×')}</span>
              <span className="portal-inspiration-arrow"><ArrowUpRight className="size-3.5" /></span>
            </div>
            <span className="portal-inspiration-name">{t(`imageStudioPortal.design.inspiration.${scene}.title`)}</span>
            <span className="portal-inspiration-note">{t(`imageStudioPortal.design.inspiration.${scene}.description`)}</span>
          </Button>
        ))}
      </div>
      <span className="portal-inspiration-caption">{t('imageStudioPortal.design.inspirationCaption')}</span>
    </div>
  )
}

function normalizeView(value?: string): PortalView {
  return PORTAL_VIEWS.includes(value as PortalView) ? (value as PortalView) : 'studio'
}

function readStoredAPIKey(): { key: string; remember: boolean } {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return { key: '', remember: true }
    const parsed = JSON.parse(raw) as { key?: string; remember?: boolean }
    return {
      key: parsed.key?.trim() || '',
      remember: parsed.remember !== false,
    }
  } catch {
    return { key: '', remember: true }
  }
}

function writeStoredAPIKey(key: string, remember: boolean) {
  if (!remember) {
    localStorage.removeItem(STORAGE_KEY)
    return
  }
  localStorage.setItem(STORAGE_KEY, JSON.stringify({ key, remember: true }))
}

function clearStoredAPIKey() {
  localStorage.removeItem(STORAGE_KEY)
}

function maskKey(key: string): string {
  const value = key.trim()
  if (value.length <= 10) return '••••••••'
  return `${value.slice(0, 4)}••••${value.slice(-4)}`
}

function hasServerImageURL(asset: ImageAsset): boolean {
  return Boolean(asset.proxy_url || asset.thumbnail_url)
}

function imageSrc(asset: ImageAsset, localURLs: Record<number, string>): string {
  return asset.proxy_url || localURLs[asset.id] || asset.thumbnail_url || ''
}

function thumbnailSrc(asset: ImageAsset, localURLs: Record<number, string>): string {
  return asset.thumbnail_url || imageSrc(asset, localURLs)
}

async function assetToDataURL(apiKey: string, asset: ImageAsset): Promise<string> {
  if (asset.cache_b64_json) {
    const mime = asset.mime_type?.trim() || 'image/png'
    return `data:${mime};base64,${asset.cache_b64_json}`
  }
  const blob = await api.getPortalImageAssetFile(apiKey, asset.id)
  return blobToDataURL(blob)
}

function parsePortalJobParams(job?: ImageGenerationJob | null): Partial<CreateImageJobPayload> {
  if (!job?.params_json) return {}
  try {
    return JSON.parse(job.params_json) as Partial<CreateImageJobPayload>
  } catch {
    return {}
  }
}

function jobStatusTone(status: string): 'success' | 'danger' | 'info' | 'neutral' {
  switch (status) {
    case 'succeeded':
      return 'success'
    case 'failed':
      return 'danger'
    case 'running':
      return 'info'
    default:
      return 'neutral'
  }
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="flex min-w-0 flex-col gap-1.5">
      <span className="text-xs font-semibold text-muted-foreground">{label}</span>
      {children}
    </label>
  )
}

function PortalTabs({ activeView, className }: { activeView: PortalView; className?: string }) {
  const { t } = useTranslation()
  const tabs = [
    { view: 'studio' as const, label: t('imageStudioPortal.views.studio'), icon: Sparkles, to: '/image-studio/studio' },
    { view: 'history' as const, label: t('imageStudioPortal.views.history'), icon: History, to: '/image-studio/history' },
    { view: 'gallery' as const, label: t('imageStudioPortal.views.gallery'), icon: Images, to: '/image-studio/gallery' },
  ]
  return (
    <GlideMenu
      as="nav"
      className={cn('portal-navigation', className)}
      indicatorClassName="rounded-[9px]"
      aria-label={t('imageStudioPortal.title')}
    >
      {tabs.map((tab) => {
        const Icon = tab.icon
        const active = activeView === tab.view
        return (
          <NavLink
            key={tab.view}
            to={tab.to}
            data-glide-item="true"
            aria-current={active ? 'page' : undefined}
            className="portal-nav-link"
          >
            <Icon className="size-3.5 shrink-0" />
            <span>{tab.label}</span>
          </NavLink>
        )
      })}
    </GlideMenu>
  )
}

export default function ImageStudioPortal() {
  const { t, i18n } = useTranslation()
  const { siteName, siteLogo, defaultLogo } = useBranding()
  const { view } = useParams()
  const navigate = useNavigate()
  const activeView = normalizeView(view)
  const logoSrc = siteLogo || defaultLogo
  const promptRef = useRef<HTMLTextAreaElement>(null)
  const workspaceRef = useRef<HTMLDivElement>(null)
  const [mobilePanel, setMobilePanel] = useState<'compose' | 'canvas'>('compose')
  const [inspirationOpen, setInspirationOpen] = useState(false)

  const selectMobilePanel = (panel: 'compose' | 'canvas') => {
    setMobilePanel(panel)
    window.requestAnimationFrame(() => {
      if (window.matchMedia('(max-width: 1023px)').matches) workspaceRef.current?.scrollIntoView({ block: 'start' })
    })
  }

  const [apiKeyInput, setAPIKeyInput] = useState(() => readStoredAPIKey().key)
  const [remember, setRemember] = useState(() => {
    const stored = readStoredAPIKey()
    return stored.key ? stored.remember : true
  })
  const [activeAPIKey, setActiveAPIKey] = useState(() => readStoredAPIKey().key)
  const [quotaSnapshot, setQuotaSnapshot] = useState<{ key: string; value: ImageStudioQuota } | null>(null)
  const [quotaLoading, setQuotaLoading] = useState(false)
  const [quotaError, setQuotaError] = useState('')
  const quotaRequestRef = useRef(0)
  const quotaRefreshKeyRef = useRef<string | null>(null)
  const quota = quotaSnapshot?.key === activeAPIKey ? quotaSnapshot.value : null
  const quotaReady = quota !== null
  const quotaLocked = quota?.status === 'quota_exhausted' || quota?.status === 'expired'
  const quotaExpired = quota?.status === 'expired'
  const [showKey, setShowKey] = useState(false)
  const [bootstrapping, setBootstrapping] = useState(() => Boolean(readStoredAPIKey().key))
  const [loginError, setLoginError] = useState('')
  const [loginLoading, setLoginLoading] = useState(false)

  const [prompt, setPrompt] = useState('')
  const [model, setModel] = useState('gpt-image-2')
  const [size, setSize] = useState('auto')
  const [quality, setQuality] = useState('auto')
  useEffect(() => { setQuality(current => normalizeImageQualityForModel(current, model)) }, [model])
  const [outputFormat, setOutputFormat] = useState('png')
  const [style, setStyle] = useState('')
  const [stylePresetsOpen, setStylePresetsOpen] = useState(false)
  const [imageToImageMode, setImageToImageMode] = useState(false)
  const [inputImageDataURLs, setInputImageDataURLs] = useState<string[]>([])
  const inputImageDataURLsRef = useRef(inputImageDataURLs)
  inputImageDataURLsRef.current = inputImageDataURLs
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [galleryPickerOpen, setGalleryPickerOpen] = useState(false)
  const [galleryPickerLoading, setGalleryPickerLoading] = useState(false)
  const [galleryPickerConfirming, setGalleryPickerConfirming] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [currentJob, setCurrentJob] = useState<ImageGenerationJob | null>(null)
  const [previewAsset, setPreviewAsset] = useState<ImageAsset | null>(null)
  const [previewPrompt, setPreviewPrompt] = useState('')
  const [toast, setToast] = useState('')
  const [galleryLoading, setGalleryLoading] = useState(false)
  const [gallerySearch, setGallerySearch] = useState('')
  const [galleryOrientation, setGalleryOrientation] = useState<ImageOrientation>('all')
  const [galleryLayout, setGalleryLayout] = useState<'grid' | 'masonry'>('grid')

  const [historyJobs, setHistoryJobs] = useState<ImageGenerationJob[]>([])
  const [historyTotal, setHistoryTotal] = useState(0)
  const [historyPage, setHistoryPage] = useState(1)
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historySearch, setHistorySearch] = useState('')
  const [historyStatusFilter, setHistoryStatusFilter] = useState<PortalJobStatusFilter>('all')

  const [assets, setAssets] = useState<ImageAsset[]>([])
  const [assetTotal, setAssetTotal] = useState(0)
  const [assetPage, setAssetPage] = useState(1)
  const [assetURLs, setAssetURLs] = useState<Record<number, string>>({})
  const assetURLsRef = useRef<Record<number, string>>({})
  const assetURLRequestsRef = useRef<Set<number>>(new Set())

  const showToast = useCallback((message: string) => {
    setToast(message)
    window.setTimeout(() => setToast(''), 3200)
  }, [])

  useEffect(() => {
    if (view && !PORTAL_VIEWS.includes(view as PortalView)) {
      navigate('/image-studio/studio', { replace: true })
    }
  }, [navigate, view])

  const verifyAndEnter = useCallback(async (key: string) => {
    return api.getPortalImageQuota(key)
  }, [])

  const refreshQuota = useCallback(async () => {
    if (!activeAPIKey || quotaRefreshKeyRef.current === activeAPIKey) return
    const requestID = ++quotaRequestRef.current
    quotaRefreshKeyRef.current = activeAPIKey
    setQuotaLoading(true)
    try {
      const value = await api.getPortalImageQuota(activeAPIKey)
      if (requestID !== quotaRequestRef.current) return
      setQuotaSnapshot({ key: activeAPIKey, value })
      setQuotaError('')
    } catch (error) {
      if (requestID === quotaRequestRef.current) setQuotaError(getErrorMessage(error))
    } finally {
      if (requestID === quotaRequestRef.current) {
        quotaRefreshKeyRef.current = null
        setQuotaLoading(false)
      }
    }
  }, [activeAPIKey])

  useEffect(() => {
    if (!activeAPIKey) {
      setBootstrapping(false)
      return
    }
    let cancelled = false
    const requestID = ++quotaRequestRef.current
    quotaRefreshKeyRef.current = null
    setQuotaError('')
    setQuotaLoading(true)
    setBootstrapping(true)
    void verifyAndEnter(activeAPIKey)
      .then(value => {
        if (cancelled || requestID !== quotaRequestRef.current) return
        setQuotaSnapshot({ key: activeAPIKey, value })
        setLoginError('')
      })
      .catch((err) => {
        if (cancelled) return
        clearStoredAPIKey()
        setQuotaSnapshot(null)
        setActiveAPIKey('')
        setLoginError(getErrorMessage(err))
      })
      .finally(() => {
        if (!cancelled) {
          setBootstrapping(false)
          setQuotaLoading(false)
        }
      })
    return () => {
      cancelled = true
      if (requestID === quotaRequestRef.current) quotaRequestRef.current += 1
    }
  }, [activeAPIKey, verifyAndEnter])

  useEffect(() => {
    if (!activeAPIKey || bootstrapping) return
    const refreshWhenVisible = () => {
      if (document.visibilityState === 'visible') void refreshQuota()
    }
    const timer = window.setInterval(refreshWhenVisible, 30000)
    window.addEventListener('focus', refreshWhenVisible)
    document.addEventListener('visibilitychange', refreshWhenVisible)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener('focus', refreshWhenVisible)
      document.removeEventListener('visibilitychange', refreshWhenVisible)
    }
  }, [activeAPIKey, bootstrapping, refreshQuota])

  const settlementRefreshDelay = (quota?.refresh_after_seconds ?? 6) * 1000
  useEffect(() => {
    if (!activeAPIKey || !currentJob || !['succeeded', 'failed'].includes(currentJob.status)) return
    void refreshQuota()
    const timer = window.setTimeout(() => void refreshQuota(), settlementRefreshDelay)
    return () => window.clearTimeout(timer)
  }, [activeAPIKey, currentJob?.id, currentJob?.status, refreshQuota, settlementRefreshDelay])

  const loadHistory = useCallback(
    async (key = activeAPIKey, page = historyPage, pageSize = HISTORY_PAGE_SIZE) => {
      if (!key) return
      setHistoryLoading(true)
      try {
        const res = await api.getPortalImageJobs(key, {
          page,
          pageSize,
        })
        setHistoryJobs(res.jobs ?? [])
        setHistoryTotal(res.total ?? 0)
      } catch (err) {
        showToast(getErrorMessage(err))
      } finally {
        setHistoryLoading(false)
      }
    },
    [activeAPIKey, historyPage, showToast],
  )

  const loadAssets = useCallback(
    async (key = activeAPIKey, page = assetPage) => {
      if (!key) return
      setGalleryLoading(true)
      try {
        const res = await api.getPortalImageAssets(key, {
          page,
          pageSize: GALLERY_PAGE_SIZE,
        })
        setAssets(res.assets ?? [])
        setAssetTotal(res.total ?? 0)
      } catch (err) {
        showToast(getErrorMessage(err))
      } finally {
        setGalleryLoading(false)
      }
    },
    [activeAPIKey, assetPage, showToast],
  )

  useEffect(() => {
    if (!activeAPIKey || bootstrapping || !quotaReady || quotaExpired) return
    if (activeView === 'studio') void loadHistory(activeAPIKey, 1, RECENT_JOB_COUNT)
    if (activeView === 'history') void loadHistory()
    if (activeView === 'gallery') void loadAssets()
  }, [activeAPIKey, activeView, bootstrapping, loadAssets, loadHistory, quotaExpired, quotaReady])

  useEffect(() => {
    if (!currentJob || !['queued', 'running'].includes(currentJob.status) || !activeAPIKey || quotaExpired) return
    let cancelled = false
    let polling = false
    const timer = window.setInterval(async () => {
      if (polling || document.visibilityState !== 'visible') return
      polling = true
      try {
        const res = await api.getPortalImageJob(activeAPIKey, currentJob.id, { includeCache: false })
        if (cancelled) return
        setCurrentJob(res.job)
        if (!['queued', 'running'].includes(res.job.status)) {
          void loadHistory(activeAPIKey, 1)
          void loadAssets(activeAPIKey, 1)
        }
      } catch {
        // keep polling quiet
      } finally {
        polling = false
      }
    }, 2500)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [activeAPIKey, currentJob, loadAssets, loadHistory, quotaExpired])

  useEffect(() => {
    assetURLsRef.current = assetURLs
  }, [assetURLs])

  useEffect(() => {
    return () => {
      Object.values(assetURLsRef.current).forEach((url) => URL.revokeObjectURL(url))
    }
  }, [])

  const visibleAssets = useMemo(() => {
    const historyAssets = activeView === 'studio'
      ? historyJobs.slice(0, RECENT_JOB_COUNT).flatMap(job => job.assets?.slice(0, 1) ?? [])
      : historyJobs.flatMap(job => job.assets ?? [])
    const merged = [...(currentJob?.assets ?? []), ...assets, ...historyAssets]
    const seen = new Set<number>()
    return merged.filter((asset) => {
      if (seen.has(asset.id)) return false
      seen.add(asset.id)
      return true
    })
  }, [activeView, assets, currentJob, historyJobs])

  useEffect(() => {
    if (!activeAPIKey) return
    visibleAssets.forEach((asset) => {
      if (hasServerImageURL(asset)) return
      if (assetURLsRef.current[asset.id] || assetURLRequestsRef.current.has(asset.id)) return
      if (asset.cache_b64_json) {
        try {
          const binary = atob(asset.cache_b64_json)
          const bytes = new Uint8Array(binary.length)
          for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
          const blob = new Blob([bytes], {
            type: asset.mime_type || 'image/png',
          })
          const url = URL.createObjectURL(blob)
          setAssetURLs((prev) => {
            const next = { ...prev, [asset.id]: url }
            assetURLsRef.current = next
            return next
          })
          return
        } catch {
          // fall through
        }
      }
      assetURLRequestsRef.current.add(asset.id)
      void api.getPortalImageAssetFile(activeAPIKey, asset.id)
        .then((blob) => {
          const url = URL.createObjectURL(blob)
          setAssetURLs((prev) => {
            if (prev[asset.id]) {
              URL.revokeObjectURL(url)
              return prev
            }
            const next = { ...prev, [asset.id]: url }
            assetURLsRef.current = next
            return next
          })
        })
        .catch(() => undefined)
        .finally(() => {
          assetURLRequestsRef.current.delete(asset.id)
        })
    })
  }, [activeAPIKey, visibleAssets])

  const handleLogin = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const trimmed = apiKeyInput.trim()
    if (!trimmed) {
      setLoginError(t('imageStudioPortal.keyRequired'))
      return
    }
    setLoginLoading(true)
    setLoginError('')
    try {
      await verifyAndEnter(trimmed)
      setActiveAPIKey(trimmed)
      writeStoredAPIKey(trimmed, remember)
    } catch (err) {
      setLoginError(getErrorMessage(err))
    } finally {
      setLoginLoading(false)
    }
  }

  const handleLogout = () => {
    quotaRequestRef.current += 1
    quotaRefreshKeyRef.current = null
    setQuotaSnapshot(null)
    setQuotaError('')
    clearStoredAPIKey()
    setActiveAPIKey('')
    setAPIKeyInput('')
    setCurrentJob(null)
    setHistoryJobs([])
    setAssets([])
    setLoginError('')
  }

  const appendInputImages = useCallback((files: FileList | File[], options?: { autoSwitch?: boolean; toastOnSwitch?: boolean }) => {
    const list = Array.from(files).filter((file) => file.type.startsWith('image/'))
    if (list.length === 0) return
    const remaining = MAX_INPUT_IMAGES - inputImageDataURLsRef.current.length
    if (remaining <= 0) {
      showToast(t('images.maxInputImages', { max: MAX_INPUT_IMAGES }))
      return
    }
    const filesToRead = list.slice(0, remaining)
    void Promise.all(
      filesToRead.map(
        (file) =>
          new Promise<string>((resolve, reject) => {
            const reader = new FileReader()
            reader.onload = () => resolve(reader.result as string)
            reader.onerror = () => reject(new Error('read failed'))
            reader.readAsDataURL(file)
          }),
      ),
    ).then((urls) => {
      if (urls.length > 0) {
        setInputImageDataURLs((current) => [...current, ...urls].slice(0, MAX_INPUT_IMAGES))
        if (options?.autoSwitch) setImageToImageMode(true)
        if (options?.toastOnSwitch) showToast(t('images.workspace.pastedReference', { count: urls.length }))
      }
    })
  }, [showToast, t])

  useEffect(() => {
    if (!activeAPIKey || activeView !== 'studio') return
    const handlePaste = (event: ClipboardEvent) => {
      if (galleryPickerOpen || previewAsset) return
      const files = extractImageFilesFromClipboard(event.clipboardData)
      if (files.length === 0) return
      event.preventDefault()
      appendInputImages(files, { autoSwitch: true, toastOnSwitch: true })
    }
    window.addEventListener('paste', handlePaste)
    return () => window.removeEventListener('paste', handlePaste)
  }, [activeAPIKey, activeView, appendInputImages, galleryPickerOpen, previewAsset])

  const changeGenerationModel = (nextModel: string) => {
    setModel(nextModel)
    setSize((current) => sizeForAspect(nextModel, aspectFromSize(current)))
  }

  const openGalleryPicker = async () => {
    if (!activeAPIKey) return
    if (inputImageDataURLs.length >= MAX_INPUT_IMAGES) {
      showToast(t('images.maxInputImages', { max: MAX_INPUT_IMAGES }))
      return
    }
    setGalleryPickerOpen(true)
    setGalleryPickerLoading(true)
    try {
      const res = await api.getPortalImageAssets(activeAPIKey, {
        page: 1,
        pageSize: 48,
      })
      setAssets(res.assets ?? [])
      setAssetTotal(res.total ?? 0)
      setAssetPage(1)
    } catch (err) {
      showToast(getErrorMessage(err))
    } finally {
      setGalleryPickerLoading(false)
    }
  }

  const confirmGalleryPicker = async (selectedAssets: ImageAsset[]) => {
    if (!activeAPIKey || selectedAssets.length === 0) {
      setGalleryPickerOpen(false)
      return
    }
    setGalleryPickerConfirming(true)
    try {
      const remaining = MAX_INPUT_IMAGES - inputImageDataURLsRef.current.length
      const toAdd = selectedAssets.slice(0, remaining)
      const urls: string[] = []
      for (const asset of toAdd) {
        urls.push(await assetToDataURL(activeAPIKey, asset))
      }
      if (urls.length > 0) {
        setInputImageDataURLs((current) => [...current, ...urls].slice(0, MAX_INPUT_IMAGES))
        setImageToImageMode(true)
        showToast(t('imageStudioPortal.galleryImagesAdded', { count: urls.length }))
      }
      setGalleryPickerOpen(false)
    } catch (err) {
      showToast(getErrorMessage(err))
    } finally {
      setGalleryPickerConfirming(false)
    }
  }

  const createPayload = (): CreateImageJobPayload => {
    const payload: CreateImageJobPayload = {
      prompt: prompt.trim(),
      model,
      output_format: outputFormat,
    }
    if (size !== 'auto') payload.size = size
    if (quality !== 'auto') payload.quality = quality
    if (style.trim()) payload.style = style.trim()
    if (imageToImageMode && inputImageDataURLs.length > 0) {
      payload.input_images = inputImageDataURLs
    }
    return payload
  }

  const submitJob = async () => {
    if (!activeAPIKey) return
    if (quotaLocked) {
      showToast(t(`imageStudioPortal.quota.${quota.status}`))
      return
    }
    const payload = createPayload()
    const isEdit = Boolean(payload.input_images?.length)
    if (!payload.prompt) {
      showToast(t('images.promptRequired'))
      return
    }
    if (imageToImageMode && !payload.input_images?.length) {
      showToast(t('images.inputImageRequired'))
      return
    }
    setSubmitting(true)
    try {
      const res = isEdit
        ? await api.createPortalImageEditJob(activeAPIKey, payload)
        : await api.createPortalImageJob(activeAPIKey, payload)
      setCurrentJob(res.job)
      setInspirationOpen(false)
      selectMobilePanel('canvas')
      showToast(t('images.jobCreated'))
      setHistoryPage(1)
      void loadHistory(activeAPIKey, 1)
    } catch (err) {
      showToast(getErrorMessage(err))
      void refreshQuota()
    } finally {
      setSubmitting(false)
    }
  }

  const deleteJob = async (job: ImageGenerationJob) => {
    if (!activeAPIKey) return
    try {
      await api.deletePortalImageJob(activeAPIKey, job.id)
      if (currentJob?.id === job.id) setCurrentJob(null)
      showToast(t('images.jobDeleted'))
      void loadHistory()
      void loadAssets()
    } catch (err) {
      showToast(getErrorMessage(err))
    }
  }

  const deleteAsset = async (asset: ImageAsset) => {
    if (!activeAPIKey) return
    try {
      await api.deletePortalImageAsset(activeAPIKey, asset.id)
      showToast(t('images.assetDeleted'))
      void loadAssets()
    } catch (err) {
      showToast(getErrorMessage(err))
    }
  }

  const downloadAsset = async (asset: ImageAsset) => {
    if (!activeAPIKey) return
    try {
      const blob = await api.getPortalImageAssetFile(activeAPIKey, asset.id, true)
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = asset.filename || `image-${asset.id}.png`
      a.click()
      URL.revokeObjectURL(url)
    } catch (err) {
      showToast(getErrorMessage(err))
    }
  }

  const promptForAsset = useCallback((asset: ImageAsset) => {
    if (currentJob?.id === asset.job_id) return currentJob.prompt
    const fromHistory = historyJobs.find((job) => job.id === asset.job_id)
    if (fromHistory) return fromHistory.prompt
    return asset.revised_prompt || ''
  }, [currentJob, historyJobs])

  const openPreview = useCallback((asset: ImageAsset, promptText?: string) => {
    setPreviewAsset(asset)
    setPreviewPrompt(promptText ?? promptForAsset(asset))
  }, [promptForAsset])

  const closePreview = useCallback(() => {
    setPreviewAsset(null)
    setPreviewPrompt('')
  }, [])

  const copyAssetImage = async (asset: ImageAsset) => {
    if (!activeAPIKey) return
    try {
      const blob = await api.getPortalImageAssetFile(activeAPIKey, asset.id)
      await copyImageBlobToClipboard(blob)
      showToast(t('images.workspace.imageCopied'))
    } catch (err) {
      showToast(getErrorMessage(err))
    }
  }

  const continueEditFromAsset = async (asset: ImageAsset, promptText?: string) => {
    if (!activeAPIKey) return
    try {
      const dataURL = await assetToDataURL(activeAPIKey, asset)
      const nextPrompt = (promptText ?? promptForAsset(asset)).trim()
      const nextModel = asset.model || model
      setImageToImageMode(true)
      setInputImageDataURLs([dataURL])
      if (nextPrompt) setPrompt(nextPrompt)
      if (nextModel) {
        setModel(nextModel)
        setSize(current => sizeForAspect(nextModel, aspectFromSize(current)))
      }
      setInspirationOpen(false)
      setMobilePanel('compose')
      closePreview()
      navigate('/image-studio/studio')
      showToast(t('images.workspace.loadedAsReference'))
      window.requestAnimationFrame(() => promptRef.current?.focus({ preventScroll: true }))
    } catch (err) {
      showToast(getErrorMessage(err))
    }
  }

  const fillFormFromJob = (job: ImageGenerationJob) => {
    const params = parsePortalJobParams(job)
    const nextModel = params.model || job.assets?.[0]?.model || model
    setPrompt(job.prompt || '')
    setModel(nextModel)
    setSize(sizeForAspect(nextModel, aspectFromSize(params.size || 'auto')))
    setQuality(params.quality || 'auto')
    setOutputFormat(params.output_format || 'png')
    setStyle(params.style || '')
    setInspirationOpen(false)
    setMobilePanel('compose')
    navigate('/image-studio/studio')
    showToast(t('images.workspace.filledFromJob'))
    window.requestAnimationFrame(() => promptRef.current?.focus({ preventScroll: true }))
  }

  const copyPreviewPrompt = async (text: string) => {
    const value = text.trim()
    if (!value) {
      showToast(t('imageStudioPortal.noPromptToCopy'))
      return
    }
    try {
      await navigator.clipboard.writeText(value)
      showToast(t('common.copied'))
    } catch {
      showToast(t('common.copyFailed'))
    }
  }

  const usePromptInStudio = (text: string) => {
    setPrompt(text)
    setMobilePanel('compose')
    closePreview()
    navigate('/image-studio/studio')
    showToast(t('imageStudioPortal.promptFilled'))
  }

  const applyInspiration = (scene: StudioScene, presetSize: string, styleID: string) => {
    setPrompt(t(`imageStudioPortal.design.inspiration.${scene}.prompt`))
    setSize(sizeForAspect(model, aspectFromSize(presetSize)))
    setStyle(IMAGE_STYLE_PRESETS.find((preset) => preset.id === styleID)?.value || '')
    setImageToImageMode(false)
    setInspirationOpen(false)
    setMobilePanel('compose')
    window.requestAnimationFrame(() => {
      promptRef.current?.focus({ preventScroll: true })
      if (window.matchMedia('(max-width: 1023px)').matches) workspaceRef.current?.scrollIntoView({ block: 'start' })
    })
  }

  const openInspiration = () => {
    setInspirationOpen(true)
    selectMobilePanel('canvas')
  }

  const filteredAssets = useMemo(
    () =>
      selectImageAssets(
        assets,
        { query: gallerySearch, orientation: galleryOrientation },
        promptForAsset,
      ),
    [assets, galleryOrientation, gallerySearch, promptForAsset],
  )

  const filteredHistoryJobs = useMemo(
    () =>
      selectImageJobs(historyJobs, {
        query: historySearch,
        status: historyStatusFilter,
      }),
    [historyJobs, historySearch, historyStatusFilter],
  )

  const previewAssets = useMemo(() => {
    if (activeView === 'gallery') return filteredAssets
    if (activeView === 'history') return filteredHistoryJobs.flatMap((job) => job.assets ?? [])
    return currentJob?.assets ?? []
  }, [activeView, currentJob, filteredAssets, filteredHistoryJobs])

  const previewIndex = previewAsset
    ? previewAssets.findIndex((asset) => asset.id === previewAsset.id)
    : -1

  const navigatePreview = (direction: -1 | 1) => {
    const next = previewAssets[previewIndex + direction]
    if (previewIndex >= 0 && next) {
      setPreviewAsset(next)
      setPreviewPrompt(promptForAsset(next))
    }
  }

  const statusLabel = (status: string) => {
    const key = `images.status.${status}`
    const translated = t(key)
    return translated === key ? status : translated
  }

  const toolbar = (
    <div className="portal-toolbar">
      <Button
        variant="outline"
        size="icon-sm"
        onClick={() => i18n.changeLanguage(i18n.language === 'zh' ? 'en' : 'zh')}
        title={i18n.language === 'zh' ? 'English' : '中文'}
      >
        <Languages className="size-4" />
      </Button>
      <CinematicThemeSwitcher size="compact" />
    </div>
  )

  if (bootstrapping) {
    return (
      <div className="portal-login-shell">
        <div aria-hidden="true" className="portal-login-grid" />
        <div className="relative flex flex-col items-center gap-4">
          <div className="portal-busy-loader-shell">
            <PixelLoader mode="orbit" size="lg" />
          </div>
          <ShimmerText className="text-sm font-medium">{t('common.loading')}</ShimmerText>
        </div>
      </div>
    )
  }

  if (!activeAPIKey) {
    return (
      <div className="portal-login-shell">
        <div aria-hidden="true" className="portal-login-grid" />
        <div className="absolute right-4 top-4 z-10">{toolbar}</div>
        <div className="portal-login-card animate-image-studio-fade-in">
          <div className="portal-login-showcase" aria-hidden="true">
            <div className="portal-login-art"><StudioArtwork scene="landscape" /></div>
            <div className="portal-login-art"><StudioArtwork scene="product" /></div>
            <div className="portal-login-art"><StudioArtwork scene="architecture" /></div>
          </div>
          <div className="p-7 sm:p-8">
            <div className="mb-6 flex flex-col items-center text-center">
              <div className="relative -mt-12 mb-3">
                <div className="absolute -inset-2 rounded-2xl bg-primary/15 blur-lg" />
                <img
                  src={logoSrc}
                  alt={siteName}
                  className="relative size-14 rounded-2xl border-2 border-card object-cover shadow-lg ring-1 ring-border/70"
                />
              </div>
              <span className="portal-eyebrow mb-2">
                <Sparkles className="size-3" />
                {siteName}
              </span>
              <h1 className="text-xl font-semibold tracking-tight text-foreground">
                {t('imageStudioPortal.loginTitle')}
              </h1>
              <p className="mt-1.5 max-w-sm text-[13px] leading-relaxed text-muted-foreground">
                {t('imageStudioPortal.loginSubtitle')}
              </p>
            </div>
            <form onSubmit={handleLogin} className="space-y-4">
              <div className="relative">
                <KeyRound className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  type={showKey ? 'text' : 'password'}
                  value={apiKeyInput}
                  onChange={(event) => setAPIKeyInput(event.target.value)}
                  placeholder={t('imageStudioPortal.keyPlaceholder')}
                  className="h-11 rounded-xl pl-10 pr-10 font-mono text-[13px]"
                  autoComplete="off"
                  autoFocus
                />
                <button
                  type="button"
                  className="absolute right-2 top-1/2 inline-flex size-7 -translate-y-1/2 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                  onClick={() => setShowKey((v) => !v)}
                >
                  {showKey ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                </button>
              </div>
              <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-border/60 bg-muted/25 px-3 py-2.5 select-none transition-colors hover:border-border">
                <input
                  type="checkbox"
                  checked={remember}
                  onChange={(e) => setRemember(e.target.checked)}
                  className="mt-0.5 size-4 shrink-0 cursor-pointer rounded border-border accent-primary"
                />
                <span className="text-xs leading-relaxed">
                  <span className="font-medium text-foreground">{t('imageStudioPortal.rememberKey')}</span>
                  <span className="mt-0.5 block text-[11px] text-muted-foreground">
                    {t('imageStudioPortal.rememberHint')}
                  </span>
                </span>
              </label>
              {loginError ? (
                <div className="rounded-xl border border-destructive/30 bg-destructive/10 px-3.5 py-2.5 text-xs leading-relaxed text-destructive animate-image-studio-shake">
                  {loginError}
                </div>
              ) : null}
              <Button type="submit" className="portal-generate h-11 w-full" disabled={loginLoading}>
                {loginLoading ? <Loader2 className="size-4 animate-spin" /> : <LogIn className="size-4" />}
                {t('imageStudioPortal.loginButton')}
              </Button>
            </form>
            <p className="mt-5 flex items-center justify-center gap-1.5 text-center text-[11px] text-muted-foreground">
              <ShieldCheck className="size-3.5 text-primary/80" />
              {t('imageStudioPortal.loginHint')}
            </p>
          </div>
        </div>
      </div>
    )
  }

  const resultAssets = currentJob?.assets ?? []
  const currentJobParams = parsePortalJobParams(currentJob)
  const activeCanvasRequestedSize = currentJobParams.size || size
  const activeCanvasRequestedModel = currentJobParams.model || model
  const activePriceBadge =
    quota?.image_pricing?.[model]?.user_billing_mode === 'per_image'
      ? t('imageStudioPortal.quota.imagePrice', {
          price: formatImageStudioQuota(quota.image_pricing[model].image_unit_price),
        })
      : null
  const selectedPreset = IMAGE_STYLE_PRESETS.find((preset) => preset.value === style.trim())
  const timelineJobs = currentJob
    ? [currentJob, ...historyJobs.filter((job) => job.id !== currentJob.id)].slice(0, RECENT_JOB_COUNT)
    : historyJobs.slice(0, RECENT_JOB_COUNT)
  const galleryFiltersActive = Boolean(gallerySearch.trim() || galleryOrientation !== 'all')
  const historyFiltersActive = Boolean(historySearch.trim() || historyStatusFilter !== 'all')

  return (
    <div className="image-studio-portal">
      <header className="portal-header">
        <div className="portal-header-inner">
          <div className="portal-brand">
            <img src={logoSrc} alt={siteName} className="portal-brand-logo" />
            <div className="min-w-0">
              <div className="portal-brand-title truncate leading-tight">{t('imageStudioPortal.title')}</div>
              <div className="truncate text-[11px] text-muted-foreground leading-tight">{siteName}</div>
            </div>
          </div>

          <div className="portal-header-navigation">
            <PortalTabs activeView={activeView} />
          </div>

          <PortalQuota maskedKey={maskKey(activeAPIKey)} quota={quota} loading={quotaLoading} error={quotaError} onRefresh={() => void refreshQuota()} />

          <div className="portal-account">
            {toolbar}
            <Button variant="ghost" size="sm" className="portal-logout" onClick={handleLogout} aria-label={t('imageStudioPortal.logout')}>
              <LogOut className="size-3.5" />
              <span className="hidden sm:inline">{t('imageStudioPortal.logout')}</span>
            </Button>
          </div>
        </div>
      </header>

      <main className="portal-main">
        {quotaLocked ? <div className="portal-quota-notice" role="status">{t(`imageStudioPortal.quota.${quota.status}`)}</div> : null}
        {activeView === 'studio' ? (
          <div ref={workspaceRef} className="portal-workspace" data-mobile-panel={mobilePanel}>
            <SegmentedPillGroup
              className="portal-mobile-switch"
              label={t('imageStudioPortal.design.mobileView')}
              value={mobilePanel}
              onChange={selectMobilePanel}
              options={[
                { value: 'compose', label: t('imageStudioPortal.design.editPanel'), icon: <Pencil className="size-4" /> },
                { value: 'canvas', label: t('imageStudioPortal.design.canvasPanel'), icon: <ImageIcon className="size-4" /> },
              ]}
            />
            <Card className="portal-composer">
              <div className="portal-panel-heading">
                <h2><Sparkles className="size-4" />{t('imageStudioPortal.studioHeading')}</h2>
                <span>{t('imageStudioPortal.design.yourPrompt')}</span>
              </div>

              <div className="portal-composer-body">
                <div className="portal-form-scroll">
                  <SegmentedPillGroup
                    label={t('imageStudioPortal.design.creationMode')}
                    value={imageToImageMode ? 'edit' : 'generate'}
                    onChange={value => setImageToImageMode(value === 'edit')}
                    options={[
                      { value: 'generate', label: t('images.textToImage'), icon: <Sparkles className="size-4" /> },
                      { value: 'edit', label: t('images.imageToImage'), icon: <Upload className="size-4" /> },
                    ]}
                  />

                  <div className="portal-prompt-field">
                    <div className="portal-field-heading">
                      <label htmlFor="portal-prompt">{t('images.prompt')}</label>
                      <Button type="button" size="sm" variant="ghost" className="portal-text-action" onClick={openInspiration}><Lightbulb className="size-3.5" />{t('imageStudioPortal.design.findInspiration')}</Button>
                    </div>
                    <div
                      className="portal-prompt-editor"
                      onDragOver={(e) => {
                        if (Array.from(e.dataTransfer.types).includes('Files')) e.preventDefault()
                      }}
                      onDrop={(e) => {
                        const files = Array.from(e.dataTransfer.files || []).filter((f) => f.type.startsWith('image/'))
                        if (files.length === 0) return
                        e.preventDefault()
                        appendInputImages(files, { autoSwitch: true, toastOnSwitch: true })
                      }}
                    >
                      <textarea
                        id="portal-prompt"
                        ref={promptRef}
                        value={prompt}
                        onChange={(e) => setPrompt(e.target.value)}
                        onKeyDown={(e) => {
                          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && prompt.trim() && !submitting && !quotaLocked) {
                            e.preventDefault()
                            void submitJob()
                          }
                        }}
                        rows={5}
                        maxLength={8000}
                        placeholder={t('imageStudioPortal.design.promptPlaceholder')}
                      />
                      <div className="portal-prompt-footer">
                        <span>{t('images.workspace.pasteHintShort')}</span>
                        <span>{prompt.length} / 8000</span>
                      </div>
                    </div>
                  </div>

                  {imageToImageMode ? (
                    <ReferenceImagePanel
                      images={inputImageDataURLs}
                      maxImages={MAX_INPUT_IMAGES}
                      onFiles={(files) => appendInputImages(files)}
                      onRemove={(index) => setInputImageDataURLs((list) => list.filter((_, i) => i !== index))}
                      onClearAll={() => setInputImageDataURLs([])}
                      onOpenGalleryPicker={() => void openGalleryPicker()}
                    />
                  ) : null}

                  <div className="portal-model-settings">
                    <ModelTierSelector
                      value={model}
                      onChange={changeGenerationModel}
                      priceBadge={activePriceBadge}
                    />
                    <AspectRatioGrid
                      model={model}
                      size={size}
                      onChange={setSize}
                      label={t('images.size')}
                      adaptiveLabel={t('imageStudioPortal.design.autoSize')}
                    />
                  </div>

                  <div className="portal-advanced">
                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => setStylePresetsOpen((v) => !v)}
                      aria-expanded={stylePresetsOpen}
                      className="portal-advanced-toggle"
                    >
                      <span className="flex items-center gap-2">
                        <span>{t('images.stylePresets')}</span>
                        {selectedPreset ? (
                          <span className="rounded bg-primary/10 px-1.5 py-0.5 text-[10px] font-medium text-primary">
                            {t(`images.stylePreset.${selectedPreset.id}`)}
                          </span>
                        ) : null}
                      </span>
                      <ChevronDown className={cn('size-4 transition-transform motion-reduce:transition-none', stylePresetsOpen && 'rotate-180')} />
                    </Button>
                    {stylePresetsOpen ? (
                      <div className="mt-2 animate-image-studio-fade-in">
                        <StylePresetGrid value={style} onChange={setStyle} studio />
                      </div>
                    ) : null}
                  </div>

                  <div className="portal-advanced">
                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => setAdvancedOpen((v) => !v)}
                      aria-expanded={advancedOpen}
                      aria-controls="portal-advanced-settings"
                      className="portal-advanced-toggle"
                    >
                      <span>{t('images.advancedParams')}</span>
                      <ChevronDown className={cn('size-4 transition-transform motion-reduce:transition-none', advancedOpen && 'rotate-180')} />
                    </Button>
                    {advancedOpen ? (
                      <div id="portal-advanced-settings" className="portal-advanced-panel animate-image-studio-fade-in">
                        <Field label={t('images.quality')}>
                          <Select value={quality} onValueChange={setQuality} options={imageQualityOptions(model)} compact />
                        </Field>
                        <Field label={t('images.format')}>
                          <Select value={outputFormat} onValueChange={setOutputFormat} options={FORMAT_OPTIONS} compact />
                        </Field>
                        <div className="col-span-2">
                          <Field label={t('images.style')}>
                            <Input
                              value={style}
                              onChange={(e) => setStyle(e.target.value)}
                              placeholder={t('images.stylePlaceholder')}
                              className="h-9"
                            />
                          </Field>
                        </div>
                      </div>
                    ) : null}
                  </div>
                </div>

                <div className="portal-composer-footer">
                  <Button
                    className="portal-generate"
                    disabled={submitting || !prompt.trim() || quotaLocked}
                    onClick={() => void submitJob()}
                  >
                    {submitting ? <RefreshCw className="size-4 animate-spin" /> : <Sparkles className="size-4" />}
                    {t('images.generate')}
                    <ArrowRight className="ml-auto size-4" />
                  </Button>
                  <div className="portal-submit-hint">
                    <span>{t('imageStudioPortal.design.privateWorkspace')}</span>
                    <kbd>⌘ / Ctrl + Enter</kbd>
                  </div>
                </div>
              </div>
            </Card>

            <div className="portal-preview-column">
              <StudioStageCanvas
                currentJob={currentJob}
                assets={resultAssets}
                getPreviewURL={(asset) => imageSrc(asset, assetURLs)}
                getThumbnailURL={(asset) => thumbnailSrc(asset, assetURLs)}
                prompt={currentJob?.prompt || ''}
                requestedSize={activeCanvasRequestedSize}
                requestedModel={activeCanvasRequestedModel}
                showEmptyOverride={inspirationOpen}
                headerExtra={
                  inspirationOpen && currentJob ? (
                    <Button
                      size="xs"
                      variant="ghost"
                      className="portal-text-action"
                      onClick={() => setInspirationOpen(false)}
                    >
                      {t('imageStudioPortal.design.backToResult')}
                      <ArrowRight className="size-3" />
                    </Button>
                  ) : null
                }
                emptyContent={<PortalInspiration onSelect={applyInspiration} />}
                onPreview={(asset) => openPreview(asset, currentJob?.prompt)}
                onDownload={(asset) => void downloadAsset(asset)}
                onCopyImage={(asset) => copyAssetImage(asset)}
                onCopyPrompt={() => void copyPreviewPrompt(currentJob?.prompt || '')}
                onContinueEdit={(asset) => void continueEditFromAsset(asset, currentJob?.prompt)}
                onFillForm={currentJob ? () => fillFormFromJob(currentJob) : undefined}
                onRerun={currentJob?.status === 'failed' ? () => void submitJob() : undefined}
                onDelete={(asset) => void deleteAsset(asset)}
              />

              <StudioFilmstrip
                jobs={timelineJobs}
                activeJobId={!inspirationOpen ? currentJob?.id : null}
                loading={historyLoading}
                getThumbnailSrc={(asset) => thumbnailSrc(asset, assetURLs)}
                onSelect={(job) => {
                  setCurrentJob(job)
                  setInspirationOpen(false)
                  selectMobilePanel('canvas')
                }}
                onRefresh={() => void loadHistory(activeAPIKey, 1, RECENT_JOB_COUNT)}
                onViewAll={() => navigate('/image-studio/history')}
                title={t('imageStudioPortal.design.recentTitle')}
                viewAllLabel={t('imageStudioPortal.design.allHistory')}
                emptyLabel={t('imageStudioPortal.design.recentEmpty')}
              />
            </div>
          </div>
        ) : null}

        {activeView === 'history' ? (
          <Card className="portal-collection-card gap-0 py-0 animate-image-studio-fade-in">
            <div className="portal-collection-head">
              <div className="flex items-center gap-3">
                <div className="portal-collection-icon">
                  <Clock3 className="size-4.5" />
                </div>
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-[15px] font-semibold tracking-tight">{t('imageStudioPortal.historyHeading')}</h2>
                    <ValuePill tone="primary" count={historyTotal}>{t('imageStudioPortal.jobCount', { count: historyTotal })}</ValuePill>
                  </div>
                  <div className="mt-0.5 text-xs text-muted-foreground">
                    {t('imageStudioPortal.historyDesc')}
                  </div>
                </div>
              </div>
              <Button size="sm" variant="outline" className="h-8.5 rounded-xl" onClick={() => void loadHistory()} disabled={historyLoading}>
                <RefreshCw className={cn('size-3.5', historyLoading && 'animate-spin')} />
                {t('common.refresh')}
              </Button>
            </div>
            <CardContent className="space-y-4 p-4 sm:p-5">
              {historyJobs.length > 0 || historyFiltersActive ? (
                <div className="studio-collection-toolbar">
                  <StudioCollectionSearch
                    value={historySearch}
                    onChange={setHistorySearch}
                    placeholder={t('images.collections.searchHistory')}
                  />
                  <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={t('images.collections.statusFilter')}>
                    {(['all', ...PORTAL_JOB_STATUSES] as const).map((status) => (
                      <button
                        key={status}
                        type="button"
                        aria-pressed={historyStatusFilter === status}
                        onClick={() => setHistoryStatusFilter(status)}
                        className={cn(
                          'inline-flex h-7 items-center gap-1 rounded-full border px-2.5 text-[11px] font-semibold transition-colors',
                          historyStatusFilter === status
                            ? 'border-primary/30 bg-primary/10 text-primary'
                            : 'border-border/70 bg-background/60 text-muted-foreground hover:border-primary/25 hover:bg-muted/60 hover:text-foreground',
                        )}
                      >
                        {status === 'all' ? t('common.all') : statusLabel(status)}
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}

              {historyLoading && historyJobs.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-3 py-16 text-muted-foreground">
                  <PixelLoader mode="drive" size="md" label={t('common.loading')} />
                </div>
              ) : filteredHistoryJobs.length === 0 ? (
                <div className="flex flex-col items-center gap-3 rounded-2xl border border-dashed border-border bg-muted/15 py-16 text-center">
                  <span className="flex size-12 items-center justify-center rounded-2xl border border-border bg-card text-muted-foreground shadow-sm">
                    {historyFiltersActive ? <Search className="size-5" /> : <History className="size-5" />}
                  </span>
                  <div className="text-sm font-medium text-muted-foreground">
                    {historyFiltersActive ? t('images.collections.noMatches') : t('imageStudioPortal.emptyHistory')}
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={
                      historyFiltersActive
                        ? () => { setHistorySearch(''); setHistoryStatusFilter('all') }
                        : () => navigate('/image-studio/studio')
                    }
                  >
                    {historyFiltersActive ? t('images.collections.resetFilters') : t('images.collections.startCreating')}
                    <ArrowRight className="size-3.5" />
                  </Button>
                </div>
              ) : (
                <div className="space-y-2.5">
                  {filteredHistoryJobs.map((job) => {
                    const thumb = job.assets?.[0]
                    const thumbSrc = thumb ? thumbnailSrc(thumb, assetURLs) : ''
                    const canPreview = Boolean(thumb)
                    return (
                      <div key={job.id} className="portal-history-row group">
                        <button
                          type="button"
                          disabled={!canPreview}
                          onClick={() => thumb && openPreview(thumb, job.prompt)}
                          className={cn(
                            'image-studio-checkerboard relative size-18 shrink-0 overflow-hidden rounded-xl border border-border/70 transition-all',
                            canPreview && 'cursor-zoom-in hover:border-primary/45 hover:ring-2 hover:ring-primary/20',
                          )}
                          title={canPreview ? t('imageStudioPortal.viewFullscreen') : undefined}
                        >
                          {thumbSrc ? (
                            <img loading="lazy" decoding="async" src={thumbSrc} alt="" className="size-full object-cover transition-transform duration-300 group-hover:scale-105" />
                          ) : (
                            <div className="flex size-full items-center justify-center text-muted-foreground/50">
                              <ImageIcon className="size-5" />
                            </div>
                          )}
                        </button>
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <ValuePill tone={jobStatusTone(job.status)} dot pulse={job.status === 'running'}>
                              {statusLabel(job.status)}
                            </ValuePill>
                            <span className="font-mono text-[11px] tabular-nums text-muted-foreground">#{job.id}</span>
                            <span className="text-[11px] text-muted-foreground">{formatBeijingTime(job.created_at)}</span>
                          </div>
                          <div className="mt-1.5 line-clamp-2 text-[13.5px] leading-relaxed text-foreground">{job.prompt}</div>
                          {job.error_message || job.warning ? (
                            <div className={`mt-1.5 line-clamp-1 rounded-lg px-2 py-1 text-xs ${job.status === 'failed' ? 'bg-destructive/8 text-destructive' : 'bg-amber-500/10 text-amber-700 dark:text-amber-300'}`}>
                              {job.error_message || job.warning}
                            </div>
                          ) : null}
                        </div>
                        <div className="flex shrink-0 flex-wrap gap-1.5 sm:items-start">
                          {canPreview && thumb ? (
                            <Button
                              size="sm"
                              variant="outline"
                              className="h-8 rounded-lg"
                              onClick={() => openPreview(thumb, job.prompt)}
                            >
                              <Expand className="size-3.5" />
                              {t('imageStudioPortal.preview')}
                            </Button>
                          ) : null}
                          {canPreview && thumb ? (
                            <Button
                              size="icon-sm"
                              variant="outline"
                              className="h-8 w-8 rounded-lg"
                              onClick={() => void continueEditFromAsset(thumb, job.prompt)}
                              title={t('images.workspace.continueEdit')}
                              aria-label={t('images.workspace.continueEdit')}
                            >
                              <ImagePlus className="size-3.5" />
                            </Button>
                          ) : null}
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-8 rounded-lg"
                            onClick={() => fillFormFromJob(job)}
                            title={t('images.workspace.fillToForm')}
                          >
                            <Pencil className="size-3.5" />
                            <span className="hidden sm:inline">{t('imageStudioPortal.usePrompt')}</span>
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="outline"
                            className="h-8 w-8 rounded-lg hover:border-destructive/40 hover:text-destructive"
                            onClick={() => void deleteJob(job)}
                            disabled={['queued', 'running'].includes(job.status)}
                            title={t('common.delete')}
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}

              {historyTotal > HISTORY_PAGE_SIZE ? (
                <div className="mt-5">
                  <Pagination
                    page={historyPage}
                    totalPages={Math.max(1, Math.ceil(historyTotal / HISTORY_PAGE_SIZE))}
                    pageSize={HISTORY_PAGE_SIZE}
                    totalItems={historyTotal}
                    onPageChange={(page) => setHistoryPage(page)}
                  />
                </div>
              ) : null}
            </CardContent>
          </Card>
        ) : null}

        {activeView === 'gallery' ? (
          <Card className="portal-collection-card gap-0 py-0 animate-image-studio-fade-in">
            <div className="portal-collection-head">
              <div className="flex items-center gap-3">
                <div className="portal-collection-icon">
                  <Images className="size-4.5" />
                </div>
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-[15px] font-semibold tracking-tight">{t('imageStudioPortal.galleryHeading')}</h2>
                    <ValuePill tone="primary" count={assetTotal}>{t('imageStudioPortal.assetCount', { count: assetTotal })}</ValuePill>
                  </div>
                  <div className="mt-0.5 text-xs text-muted-foreground">
                    {t('imageStudioPortal.galleryDesc')}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-2">
                <div className="studio-layout-switch" role="group" aria-label={t('images.collections.galleryLayout')}>
                  <button
                    type="button"
                    aria-pressed={galleryLayout === 'grid'}
                    aria-label={t('images.collections.gridView')}
                    title={t('images.collections.gridView')}
                    onClick={() => setGalleryLayout('grid')}
                  >
                    <Grid2X2 className="size-3.5" />
                  </button>
                  <button
                    type="button"
                    aria-pressed={galleryLayout === 'masonry'}
                    aria-label={t('images.collections.masonryView')}
                    title={t('images.collections.masonryView')}
                    onClick={() => setGalleryLayout('masonry')}
                  >
                    <Columns3 className="size-3.5" />
                  </button>
                </div>
                <Button size="sm" variant="outline" className="h-8.5 rounded-xl" onClick={() => void loadAssets()} disabled={galleryLoading}>
                  <RefreshCw className={cn('size-3.5', galleryLoading && 'animate-spin')} />
                  {t('common.refresh')}
                </Button>
              </div>
            </div>
            <CardContent className="space-y-4 p-4 sm:p-5">
              {assets.length > 0 || galleryFiltersActive ? (
                <div className="studio-collection-toolbar">
                  <StudioCollectionSearch
                    value={gallerySearch}
                    onChange={setGallerySearch}
                    placeholder={t('images.collections.searchGallery')}
                  />
                  <div className="studio-gallery-orientation" role="group" aria-label={t('images.collections.orientationFilter')}>
                    {(['all', 'square', 'landscape', 'portrait'] as const).map((orientation) => (
                      <button
                        key={orientation}
                        type="button"
                        aria-pressed={galleryOrientation === orientation}
                        onClick={() => setGalleryOrientation(orientation)}
                        className={cn(
                          'inline-flex h-7 items-center gap-1 rounded-full border px-2.5 text-[11px] font-semibold transition-colors',
                          galleryOrientation === orientation
                            ? 'border-primary/30 bg-primary/10 text-primary'
                            : 'border-border/70 bg-background/60 text-muted-foreground hover:border-primary/25 hover:bg-muted/60 hover:text-foreground',
                        )}
                      >
                        {t(`images.collections.orientation.${orientation}`)}
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}

              {galleryLoading && assets.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-3 py-16 text-muted-foreground">
                  <PixelLoader mode="drive" size="md" label={t('common.loading')} />
                </div>
              ) : filteredAssets.length === 0 ? (
                <div className="flex flex-col items-center gap-3 rounded-2xl border border-dashed border-border bg-muted/15 py-16 text-center">
                  <span className="flex size-12 items-center justify-center rounded-2xl border border-border bg-card text-muted-foreground shadow-sm">
                    {galleryFiltersActive ? <Search className="size-5" /> : <Images className="size-5" />}
                  </span>
                  <div className="text-sm font-medium text-muted-foreground">
                    {galleryFiltersActive ? t('images.collections.noMatches') : t('imageStudioPortal.emptyGallery')}
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={
                      galleryFiltersActive
                        ? () => { setGallerySearch(''); setGalleryOrientation('all') }
                        : () => navigate('/image-studio/studio')
                    }
                  >
                    {galleryFiltersActive ? t('images.collections.resetFilters') : t('images.collections.startCreating')}
                    <ArrowRight className="size-3.5" />
                  </Button>
                </div>
              ) : (
                <div className="studio-gallery-grid" data-layout={galleryLayout}>
                  {filteredAssets.map((asset) => {
                    const src = thumbnailSrc(asset, assetURLs)
                    const assetPrompt = promptForAsset(asset)
                    const ratio = resolveAssetAspectRatio(asset)
                    return (
                      <article key={asset.id} className="studio-gallery-card">
                        <div className="studio-gallery-image-wrap">
                          <button
                            type="button"
                            className="studio-gallery-image"
                            style={{ '--studio-image-ratio': ratio } as React.CSSProperties}
                            onClick={() => openPreview(asset, assetPrompt)}
                            aria-label={t('imageStudioPortal.viewFullscreen')}
                          >
                            {src ? (
                              <img loading="lazy" decoding="async" src={src} alt={assetPrompt || asset.filename} />
                            ) : (
                              <div className="flex size-full items-center justify-center text-muted-foreground">
                                <PixelLoader mode="dots" size="sm" />
                              </div>
                            )}
                          </button>
                          <div className="studio-gallery-badges">
                            <span className="studio-gallery-pill">{assetResolution(asset)}</span>
                            <span className="studio-gallery-pill">{imageAssetFormat(asset)}</span>
                          </div>
                          <div className="studio-gallery-hover-bar">
                            <button
                              type="button"
                              className="studio-gallery-hover-btn"
                              onClick={() => openPreview(asset, assetPrompt)}
                            >
                              <Eye className="size-3.5" />
                              <span>{t('imageStudioPortal.preview')}</span>
                            </button>
                            <div className="flex items-center gap-1">
                              <button
                                type="button"
                                className="studio-gallery-hover-btn is-icon"
                                onClick={() => void continueEditFromAsset(asset, assetPrompt)}
                                title={t('images.workspace.continueEdit')}
                                aria-label={t('images.workspace.continueEdit')}
                              >
                                <ImagePlus className="size-3.5" />
                              </button>
                              <button
                                type="button"
                                className="studio-gallery-hover-btn is-icon"
                                onClick={() => void downloadAsset(asset)}
                                title={t('images.download')}
                                aria-label={t('images.download')}
                              >
                                <Download className="size-3.5" />
                              </button>
                              {assetPrompt ? (
                                <button
                                  type="button"
                                  className="studio-gallery-hover-btn is-icon"
                                  onClick={() => void copyPreviewPrompt(assetPrompt)}
                                  title={t('images.copyPrompt')}
                                  aria-label={t('images.copyPrompt')}
                                >
                                  <Copy className="size-3.5" />
                                </button>
                              ) : null}
                              <button
                                type="button"
                                className="studio-gallery-hover-btn is-icon is-danger"
                                onClick={() => void deleteAsset(asset)}
                                title={t('common.delete')}
                                aria-label={t('common.delete')}
                              >
                                <Trash2 className="size-3.5" />
                              </button>
                            </div>
                          </div>
                        </div>
                        <div className="studio-gallery-copy">
                          <button type="button" onClick={() => openPreview(asset, assetPrompt)}>
                            <h3 className="line-clamp-2">{assetPrompt || asset.filename || `#${asset.id}`}</h3>
                          </button>
                          <div className="studio-gallery-model">
                            <span className="truncate font-mono">{asset.model || `#${asset.id}`}</span>
                            <time dateTime={asset.created_at} title={formatBeijingTime(asset.created_at)}>
                              {formatRelativeTime(asset.created_at, { variant: 'compact' })}
                            </time>
                          </div>
                        </div>
                      </article>
                    )
                  })}
                </div>
              )}

              {assetTotal > GALLERY_PAGE_SIZE ? (
                <div className="mt-5">
                  <Pagination
                    page={assetPage}
                    totalPages={Math.max(1, Math.ceil(assetTotal / GALLERY_PAGE_SIZE))}
                    pageSize={GALLERY_PAGE_SIZE}
                    totalItems={assetTotal}
                    onPageChange={(page) => setAssetPage(page)}
                  />
                </div>
              ) : null}
            </CardContent>
          </Card>
        ) : null}
      </main>

      {toast ? (
        <div className="pointer-events-none fixed inset-x-0 bottom-5 z-50 flex justify-center px-4">
          <div className="pointer-events-auto inline-flex items-center gap-2 rounded-full border border-border/80 bg-card/95 px-4 py-2 text-xs font-medium shadow-xl backdrop-blur-md animate-image-studio-fade-in">
            <Sparkles className="size-3.5 text-primary" />
            <span>{toast}</span>
          </div>
        </div>
      ) : null}

      <EnhancedLightboxDialog
        asset={previewAsset}
        position={previewIndex}
        count={previewAssets.length}
        onNavigate={navigatePreview}
        imageURL={previewAsset ? imageSrc(previewAsset, assetURLs) : undefined}
        prompt={previewPrompt}
        open={Boolean(previewAsset)}
        onClose={closePreview}
        onDownload={(asset) => void downloadAsset(asset)}
        onCopyImage={(asset) => copyAssetImage(asset)}
        onCopyPrompt={(_asset, text) => void copyPreviewPrompt(text)}
        onContinueEdit={(asset, text) => void continueEditFromAsset(asset, text)}
        onUsePrompt={usePromptInStudio}
        onDelete={(asset) => {
          closePreview()
          void deleteAsset(asset)
        }}
      />

      <GalleryReferencePickerDialog
        open={galleryPickerOpen}
        assets={assets}
        loading={galleryPickerLoading}
        confirming={galleryPickerConfirming}
        maxImages={MAX_INPUT_IMAGES}
        currentCount={inputImageDataURLs.length}
        getThumbnailSrc={(asset) => thumbnailSrc(asset, assetURLs)}
        getPrompt={promptForAsset}
        onClose={() => setGalleryPickerOpen(false)}
        onConfirm={confirmGalleryPicker}
      />
    </div>
  )
}

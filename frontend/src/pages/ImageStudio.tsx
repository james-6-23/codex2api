import {
  IMAGE_STYLE_PRESETS,
  aspectFromSize,
  imageQualityOptions,
  normalizeImageQualityForModel,
  normalizeImageSizeForModel,
  sizeForAspect,
} from '../lib/imageStudioModels'
import {
  assetResolution,
  blobToDataURL,
  copyImageBlobToClipboard,
  extractImageFilesFromClipboard,
} from '../lib/imageStudioMedia'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { NavLink, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { StudioArtwork } from '../components/image-studio/StudioArtwork'
import { ModelTierSelector } from '../components/image-studio/ModelTierSelector'
import { AspectRatioGrid } from '../components/image-studio/AspectRatioGrid'
import { StylePresetGrid } from '../components/image-studio/StylePresetGrid'
import { ReferenceImagePanel } from '../components/image-studio/ReferenceImagePanel'
import { GalleryReferencePickerDialog } from '../components/image-studio/GalleryReferencePickerDialog'
import { StudioStageCanvas } from '../components/image-studio/StudioStageCanvas'
import { StudioFilmstrip } from '../components/image-studio/StudioFilmstrip'
import { EnhancedLightboxDialog } from '../components/image-studio/EnhancedLightboxDialog'
import { QuickTemplatePicker, SaveTemplateDialog } from '../components/image-studio/TemplateQuickControls'
import { PromptLibraryView, type PromptStarter } from '../components/image-studio/PromptLibraryView'
import { GithubPromptSourcesView } from '../components/image-studio/GithubPromptSourcesView'
import { GalleryView } from '../components/image-studio/GalleryView'
import { HistoryView, type HistoryStatusFilter } from '../components/image-studio/HistoryView'
import { TemplateEditorDialog, type TemplateEditorDraft } from '../components/image-studio/TemplateEditorDialog'
import { selectImageTemplates, selectImageAssets, selectImageJobs } from '../lib/imageStudioCollections'
import type { ImageTemplateSort, ImageOrientation } from '../lib/imageStudioCollections'
import '../components/image-studio/studio-shared.css'
import './image-studio.css'
import './image-studio-collections.css'
import { useConfirmDialog } from '../hooks/useConfirmDialog'
import { useToast } from '../hooks/useToast'
import { formatBeijingTime } from '../utils/time'
import type { APIKeyRow, CreateImageJobPayload, ImageAsset, ImageGenerationJob, ImagePromptSourceItem, ImagePromptTemplate, ImagePromptTemplatePayload } from '../types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { GlideMenu, ValuePill } from '@/components/ui/beautiful'
import {
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  History,
  Info,
  Images,
  GitBranch,
  LayoutTemplate,
  Loader2,
  RefreshCcw,
  Save,
  SlidersHorizontal,
  Shuffle,
  Wand2,
} from 'lucide-react'
import { cn } from '@/lib/utils'

const IMAGE_VIEWS = ['studio', 'prompts', 'gallery', 'history'] as const
type ImageView = typeof IMAGE_VIEWS[number]
const IMAGE_ASSET_PAGE_SIZE = 16
const IMAGE_JOB_HISTORY_PAGE_SIZE = 20
const STUDIO_FILMSTRIP_SIZE = 12
const IMAGE_ASSET_CACHE_DB = 'codex2api-image-assets'
const IMAGE_ASSET_CACHE_STORE = 'assets'
const IMAGE_ASSET_CACHE_VERSION = 1
const IMAGE_NOTICE_KEYS = ['images.notices.pngFallback', 'images.notices.transparent', 'images.notices.highQuality', 'images.notices.accountRouting']

const FORMAT_OPTIONS = [
  { label: 'PNG', value: 'png' },
  { label: 'WebP', value: 'webp' },
  { label: 'JPEG', value: 'jpeg' },
]

const UPSCALE_VALUES = ['', 'none', '2k', '4k'] as const

const MAX_INPUT_IMAGES = 10
const STUDIO_STARTERS = [
  { id: 'landscape', styleID: 'cinematic', size: '1536x864', ratioLabel: '16:9' },
  { id: 'product', styleID: 'commerce', size: '1024x1024', ratioLabel: '1:1' },
  { id: 'architecture', styleID: 'wallpaper', size: '864x1536', ratioLabel: '9:16' },
] as const

const PROMPT_LIBRARY_STARTERS: readonly PromptStarter[] = [
  ...STUDIO_STARTERS,
  { id: 'sticker', styleID: 'sticker', size: '1024x1024', ratioLabel: '1:1' },
  { id: 'toy', styleID: 'toy', size: '1024x1024', ratioLabel: '1:1' },
  { id: 'icon', styleID: 'icon', size: '1024x1024', ratioLabel: '1:1' },
  { id: 'poster', styleID: 'poster', size: '864x1536', ratioLabel: '9:16' },
  { id: 'anime', styleID: 'anime', size: '1536x864', ratioLabel: '16:9' },
]

type PromptsTab = 'templates' | 'sources'
const PROMPTS_TAB_STORAGE_KEY = 'codex2api.imageStudio.promptsTab'

function readPromptsTab(): PromptsTab {
  try {
    return window.localStorage.getItem(PROMPTS_TAB_STORAGE_KEY) === 'sources' ? 'sources' : 'templates'
  } catch {
    return 'templates'
  }
}

function normalizeImageView(value?: string): ImageView {
  return IMAGE_VIEWS.includes(value as ImageView) ? value as ImageView : 'studio'
}

function parseTags(value: string): string[] {
  return value.split(/[,，\s]+/).map(tag => tag.trim()).filter(Boolean).slice(0, 12)
}

function tagsToText(tags?: string[]): string {
  return (tags ?? []).join(', ')
}

function emptyTemplateDraft(): TemplateEditorDraft {
  return {
    id: null,
    name: '',
    tags: '',
    prompt: '',
    model: 'gpt-image-2',
    size: 'auto',
    quality: 'auto',
    outputFormat: 'png',
    background: 'auto',
    style: '',
  }
}

function templateDraftFromTemplate(template: ImagePromptTemplate): TemplateEditorDraft {
  const model = template.model || 'gpt-image-2'
  return {
    id: template.id,
    name: template.name,
    tags: tagsToText(template.tags),
    prompt: template.prompt,
    model,
    size: normalizeImageSizeForModel(model, template.size || 'auto'),
    quality: template.quality || 'auto',
    outputFormat: template.output_format || 'png',
    background: template.background || 'auto',
    style: template.style || '',
  }
}

function jobParams(job?: ImageGenerationJob | null): Partial<CreateImageJobPayload> {
  if (!job?.params_json) return {}
  try {
    return JSON.parse(job.params_json) as Partial<CreateImageJobPayload>
  } catch {
    return {}
  }
}

function normalizeUpscale(value?: string): string {
  const normalized = (value || '').trim().toLowerCase()
  return UPSCALE_VALUES.includes(normalized as typeof UPSCALE_VALUES[number]) ? normalized : ''
}

function assetThumbnailURL(asset: ImageAsset, imageURLs: Record<number, string>): string | undefined {
  return asset.thumbnail_url || asset.proxy_url || imageURLs[asset.id]
}

function assetPreviewURL(asset: ImageAsset, imageURLs: Record<number, string>): string | undefined {
  return asset.proxy_url || imageURLs[asset.id] || asset.thumbnail_url
}

function hasServerImageURL(asset: ImageAsset): boolean {
  return Boolean(asset.thumbnail_url || asset.proxy_url)
}

type CachedImageAsset = {
  id: number
  blob: Blob
  mimeType: string
  bytes: number
  updatedAt: number
}

let imageAssetCacheDBPromise: Promise<IDBDatabase | null> | null = null

function openImageAssetCacheDB(): Promise<IDBDatabase | null> {
  if (typeof window === 'undefined' || !window.indexedDB) return Promise.resolve(null)
  if (imageAssetCacheDBPromise) return imageAssetCacheDBPromise
  imageAssetCacheDBPromise = new Promise(resolve => {
    const request = window.indexedDB.open(IMAGE_ASSET_CACHE_DB, IMAGE_ASSET_CACHE_VERSION)
    request.onupgradeneeded = () => {
      const db = request.result
      if (!db.objectStoreNames.contains(IMAGE_ASSET_CACHE_STORE)) {
        db.createObjectStore(IMAGE_ASSET_CACHE_STORE, { keyPath: 'id' })
      }
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => resolve(null)
    request.onblocked = () => resolve(null)
  })
  return imageAssetCacheDBPromise
}

async function readCachedImageAsset(id: number): Promise<Blob | null> {
  const db = await openImageAssetCacheDB()
  if (!db) return null
  return new Promise(resolve => {
    const tx = db.transaction(IMAGE_ASSET_CACHE_STORE, 'readwrite')
    const store = tx.objectStore(IMAGE_ASSET_CACHE_STORE)
    const request = store.get(id)
    request.onsuccess = () => {
      const record = request.result as CachedImageAsset | undefined
      if (!record?.blob) {
        resolve(null)
        return
      }
      try {
        store.put({ ...record, updatedAt: Date.now() })
      } catch {
        // Cache metadata refresh is best-effort.
      }
      resolve(record.blob)
    }
    request.onerror = () => resolve(null)
  })
}

async function writeCachedImageAsset(asset: ImageAsset, blob: Blob): Promise<void> {
  const db = await openImageAssetCacheDB()
  if (!db) return
  await new Promise<void>(resolve => {
    const tx = db.transaction(IMAGE_ASSET_CACHE_STORE, 'readwrite')
    const store = tx.objectStore(IMAGE_ASSET_CACHE_STORE)
    const record: CachedImageAsset = {
      id: asset.id,
      blob,
      mimeType: blob.type || asset.mime_type || 'application/octet-stream',
      bytes: blob.size || asset.bytes || 0,
      updatedAt: Date.now(),
    }
    const request = store.put(record)
    request.onsuccess = () => resolve()
    request.onerror = () => resolve()
    tx.onerror = () => resolve()
  })
}

function blobFromInlineImageAsset(asset: ImageAsset): Blob | null {
  const raw = asset.cache_b64_json?.trim()
  if (!raw) return null
  try {
    const normalized = raw.replace(/\s+/g, '')
    const binary = window.atob(normalized)
    const chunkSize = 8192
    const chunks: BlobPart[] = []
    for (let offset = 0; offset < binary.length; offset += chunkSize) {
      const slice = binary.slice(offset, offset + chunkSize)
      const bytes = new Uint8Array(slice.length)
      for (let idx = 0; idx < slice.length; idx += 1) {
        bytes[idx] = slice.charCodeAt(idx)
      }
      chunks.push(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer)
    }
    return new Blob(chunks, {
      type: asset.mime_type || 'application/octet-stream',
    })
  } catch {
    return null
  }
}

async function deleteCachedImageAsset(id: number): Promise<void> {
  const db = await openImageAssetCacheDB()
  if (!db) return
  await new Promise<void>(resolve => {
    const tx = db.transaction(IMAGE_ASSET_CACHE_STORE, 'readwrite')
    const request = tx.objectStore(IMAGE_ASSET_CACHE_STORE).delete(id)
    request.onsuccess = () => resolve()
    request.onerror = () => resolve()
    tx.onerror = () => resolve()
  })
}

export default function ImageStudio() {
  const { t } = useTranslation()
  const { view } = useParams()
  const navigate = useNavigate()
  const activeView = normalizeImageView(view)
  const { showToast } = useToast()
  const { confirm, confirmDialog } = useConfirmDialog()
  const [templates, setTemplates] = useState<ImagePromptTemplate[]>([])
  const [apiKeys, setAPIKeys] = useState<APIKeyRow[]>([])
  const [jobs, setJobs] = useState<ImageGenerationJob[]>([])
  const [historyJobs, setHistoryJobs] = useState<ImageGenerationJob[]>([])
  const [historyTotal, setHistoryTotal] = useState(0)
  const [historyPage, setHistoryPage] = useState(1)
  const [historyStatusFilter, setHistoryStatusFilter] = useState<HistoryStatusFilter>('all')
  const [historyModel, setHistoryModel] = useState('')
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historySearch, setHistorySearch] = useState('')
  const [assets, setAssets] = useState<ImageAsset[]>([])
  const [assetsLoading, setAssetsLoading] = useState(false)
  const [gallerySearch, setGallerySearch] = useState('')
  const [galleryOrientation, setGalleryOrientation] = useState<ImageOrientation>('all')
  const [galleryModel, setGalleryModel] = useState('')
  const [galleryLayout, setGalleryLayout] = useState<'grid' | 'masonry'>('grid')
  const [assetTotal, setAssetTotal] = useState(0)
  const [assetPage, setAssetPage] = useState(1)
  const [assetURLs, setAssetURLs] = useState<Record<number, string>>({})
  const assetURLsRef = useRef<Record<number, string>>({})
  const activeAssetIDsRef = useRef<Set<number>>(new Set())
  const assetURLRequestsRef = useRef<Set<number>>(new Set())
  const [previewAsset, setPreviewAsset] = useState<ImageAsset | null>(null)
  const [currentJob, setCurrentJob] = useState<ImageGenerationJob | null>(null)
  const [loading, setLoading] = useState(true)
  const [submitting, setSubmitting] = useState(false)
  const [templateSearch, setTemplateSearch] = useState('')
  const [selectedTag, setSelectedTag] = useState('')
  const [templateFavoritesOnly, setTemplateFavoritesOnly] = useState(false)
  const [templateSort, setTemplateSort] = useState<ImageTemplateSort>('updated')
  const [selectedTemplateId, setSelectedTemplateId] = useState<number | null>(null)
  const [templateDialogOpen, setTemplateDialogOpen] = useState(false)
  const [templateDialogDraft, setTemplateDialogDraft] = useState<TemplateEditorDraft>(() => emptyTemplateDraft())
  const [templateDialogSaving, setTemplateDialogSaving] = useState(false)
  const [importingStarters, setImportingStarters] = useState(false)
  const [savingStarterID, setSavingStarterID] = useState<string | null>(null)

  const [prompt, setPrompt] = useState('')
  const [model, setModel] = useState('gpt-image-2')
  const [size, setSize] = useState('auto')
  const [quality, setQuality] = useState('auto')
  useEffect(() => { setQuality(current => normalizeImageQualityForModel(current, model)) }, [model])
  const [outputFormat, setOutputFormat] = useState('png')
  const [background, setBackground] = useState('auto')
  const [upscale, setUpscale] = useState('')
  const [style, setStyle] = useState('')
  const [apiKeyID, setAPIKeyID] = useState('')
  const [templateName, setTemplateName] = useState('')
  const [templateTags, setTemplateTags] = useState('')
  const [imageToImageMode, setImageToImageMode] = useState(false)
  const [inputImageDataURLs, setInputImageDataURLs] = useState<string[]>([])
  const inputImageDataURLsRef = useRef(inputImageDataURLs)
  inputImageDataURLsRef.current = inputImageDataURLs
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [saveTemplateOpen, setSaveTemplateOpen] = useState(false)
  const [saveTemplateSaving, setSaveTemplateSaving] = useState(false)
  const [templatePickerOpen, setTemplatePickerOpen] = useState(false)
  const [promptsTab, setPromptsTab] = useState<PromptsTab>(readPromptsTab)
  const [galleryPickerOpen, setGalleryPickerOpen] = useState(false)
  const [galleryPickerAssets, setGalleryPickerAssets] = useState<ImageAsset[]>([])
  const [galleryPickerLoading, setGalleryPickerLoading] = useState(false)
  const [galleryPickerConfirming, setGalleryPickerConfirming] = useState(false)
  const promptInputRef = useRef<HTMLTextAreaElement>(null)
  const inspirationIndexRef = useRef(0)

  const appendInputImages = useCallback((files: FileList | File[], options?: { autoSwitch?: boolean; toastOnSwitch?: boolean }) => {
    const list = Array.from(files).filter(file => file.type.startsWith('image/'))
    if (list.length === 0) return

      // Read length outside the state updater so toast/FileReader side effects run once
      // (React may re-invoke pure updaters under StrictMode / concurrent rendering).
      const prevLength = inputImageDataURLsRef.current.length
      if (prevLength >= MAX_INPUT_IMAGES) {
        showToast(t('images.maxInputImages', { max: MAX_INPUT_IMAGES }), 'error')
        return
      }
      const remaining = MAX_INPUT_IMAGES - prevLength
      const filesToRead = list.slice(0, remaining)
      if (list.length > remaining) {
        showToast(t('images.maxInputImages', { max: MAX_INPUT_IMAGES }), 'error')
      }

      void Promise.allSettled(
        filesToRead.map(
          file =>
            new Promise<string>((resolve, reject) => {
              const reader = new FileReader()
              reader.onload = () => resolve(reader.result as string)
              reader.onerror = () => reject(new Error('Failed to read file'))
              reader.readAsDataURL(file)
            }),
        ),
      ).then(results => {
        const dataURLs: string[] = []
        for (const r of results) {
          if (r.status === 'fulfilled') dataURLs.push(r.value)
        }
        if (dataURLs.length > 0) {
          setInputImageDataURLs(current => [...current, ...dataURLs].slice(0, MAX_INPUT_IMAGES))
          if (options?.autoSwitch) {
            setImageToImageMode(true)
          }
          if (options?.toastOnSwitch) {
            showToast(t('images.workspace.pastedReference', { count: dataURLs.length }), 'success')
          }
        }
        if (dataURLs.length < results.length) {
          showToast(t('images.loadFailed'), 'error')
        }
      })
    },
    [showToast, t],
  )

  useEffect(() => {
    if (activeView !== 'studio') return
    const handlePaste = (event: ClipboardEvent) => {
      if (templateDialogOpen || saveTemplateOpen || galleryPickerOpen || previewAsset) return
      const files = extractImageFilesFromClipboard(event.clipboardData)
      if (files.length === 0) return
      event.preventDefault()
      appendInputImages(files, { autoSwitch: true, toastOnSwitch: true })
    }
    window.addEventListener('paste', handlePaste)
    return () => window.removeEventListener('paste', handlePaste)
  }, [activeView, appendInputImages, galleryPickerOpen, previewAsset, saveTemplateOpen, templateDialogOpen])

  useEffect(() => {
    if (view && !IMAGE_VIEWS.includes(view as ImageView)) {
      navigate('/images/studio', { replace: true })
    }
  }, [navigate, view])

  const visibleAssets = useMemo(() => {
    const recentAssets = jobs.flatMap(job => job.assets?.slice(0, 1) ?? [])
    const historyAssets = activeView === 'history' ? historyJobs.flatMap(job => job.assets ?? []) : []
    const pickerAssets = galleryPickerOpen ? galleryPickerAssets : []
    const merged = [...(currentJob?.assets ?? []), ...recentAssets, ...assets, ...historyAssets, ...pickerAssets]
    const seen = new Set<number>()
    return merged.filter(asset => {
      if (seen.has(asset.id)) return false
      seen.add(asset.id)
      return true
    })
  }, [activeView, assets, currentJob, galleryPickerAssets, galleryPickerOpen, historyJobs, jobs])

  const allTags = useMemo(() => {
    const tags = new Map<string, string>()
    templates.forEach(template => template.tags.forEach(tag => {
      const key = tag.normalize('NFKC').trim().toLowerCase()
      if (key && !tags.has(key)) tags.set(key, tag.trim())
    }))
    return Array.from(tags.values()).sort((a, b) => a.localeCompare(b))
  }, [templates])
  const loadTemplates = useCallback(async () => {
    const res = await api.getImagePromptTemplates()
    setTemplates(res.templates ?? [])
  }, [])

  const loadJobs = useCallback(async () => {
    const res = await api.getImageJobs({ page: 1, pageSize: STUDIO_FILMSTRIP_SIZE })
    setJobs(res.jobs ?? [])
  }, [])

  const loadHistoryJobs = useCallback(async () => {
    setHistoryLoading(true)
    try {
      const res = await api.getImageJobs({ page: historyPage, pageSize: IMAGE_JOB_HISTORY_PAGE_SIZE })
      const total = res.total ?? 0
      const lastPage = Math.max(1, Math.ceil(total / IMAGE_JOB_HISTORY_PAGE_SIZE))
      setHistoryTotal(total)
      if (historyPage > lastPage) { setHistoryPage(lastPage); return }
      setHistoryJobs(res.jobs ?? [])
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      setHistoryLoading(false)
    }
  }, [historyPage, showToast, t])

  const loadAssets = useCallback(async () => {
    setAssetsLoading(true)
    try {
      const res = await api.getImageAssets({ page: assetPage, pageSize: IMAGE_ASSET_PAGE_SIZE })
      const total = res.total ?? 0
      const lastPage = Math.max(1, Math.ceil(total / IMAGE_ASSET_PAGE_SIZE))
      setAssetTotal(total)
      if (assetPage > lastPage) { setAssetPage(lastPage); return }
      setAssets(res.assets ?? [])
    } finally {
      setAssetsLoading(false)
    }
  }, [assetPage])

  const loadInitial = useCallback(async () => {
    setLoading(true)
    try {
      const [keysRes] = await Promise.all([
        api.getAPIKeys({ view: 'lite' }),
        loadTemplates(),
        loadJobs(),
      ])
      setAPIKeys(keysRes.keys ?? [])
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      setLoading(false)
    }
  }, [loadJobs, loadTemplates, showToast, t])

  useEffect(() => {
    void loadInitial()
  }, [loadInitial])

  useEffect(() => {
    void loadAssets().catch(err => {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    })
  }, [loadAssets, showToast, t])

  useEffect(() => {
    if (activeView === 'history') {
      void loadHistoryJobs()
    }
  }, [activeView, loadHistoryJobs])

  useEffect(() => {
    assetURLsRef.current = assetURLs
  }, [assetURLs])

  useEffect(() => {
    return () => {
      Object.values(assetURLsRef.current).forEach(url => URL.revokeObjectURL(url))
      assetURLsRef.current = {}
      activeAssetIDsRef.current.clear()
      assetURLRequestsRef.current.clear()
    }
  }, [])

  useEffect(() => {
    const activeIDs = new Set(visibleAssets.map(asset => asset.id))
    const serverURLIDs = new Set(visibleAssets.filter(hasServerImageURL).map(asset => asset.id))
    activeAssetIDsRef.current = activeIDs

    setAssetURLs(prev => {
      let changed = false
      const next = { ...prev }
      for (const [id, url] of Object.entries(prev)) {
        const assetID = Number(id)
        if (!activeIDs.has(assetID) || serverURLIDs.has(assetID)) {
          URL.revokeObjectURL(url)
          delete next[assetID]
          assetURLRequestsRef.current.delete(assetID)
          changed = true
        }
      }
      if (changed) {
        assetURLsRef.current = next
      }
      return changed ? next : prev
    })

    visibleAssets.forEach(asset => {
      if (hasServerImageURL(asset)) return
      if (assetURLsRef.current[asset.id] || assetURLRequestsRef.current.has(asset.id)) return
      assetURLRequestsRef.current.add(asset.id)
      void (async () => {
        let blob = blobFromInlineImageAsset(asset)
        if (blob) {
          await writeCachedImageAsset(asset, blob)
        }
        if (!blob) {
          blob = await readCachedImageAsset(asset.id)
        }
        if (!blob) {
          try {
            blob = await api.getImageAssetFile(asset.id)
            await writeCachedImageAsset(asset, blob)
          } catch {
            blob = null
          }
        }
        if (!blob || !activeAssetIDsRef.current.has(asset.id)) return
        const url = URL.createObjectURL(blob)
        setAssetURLs(prev => {
          if (prev[asset.id]) {
            URL.revokeObjectURL(url)
            return prev
          }
          const next = { ...prev, [asset.id]: url }
          assetURLsRef.current = next
          return next
        })
      })().finally(() => {
        assetURLRequestsRef.current.delete(asset.id)
      })
    })
  }, [visibleAssets])

  useEffect(() => {
    if (!currentJob || !['queued', 'running'].includes(currentJob.status)) return
    let cancelled = false
    let polling = false
    const timer = window.setInterval(async () => {
      if (polling || document.visibilityState !== 'visible') return
      polling = true
      try {
        const res = await api.getImageJob(currentJob.id, {
          includeCache: false,
        })
        if (cancelled) return
        setCurrentJob(res.job)
        if (!['queued', 'running'].includes(res.job.status)) {
          await Promise.all([loadJobs(), loadAssets(), loadTemplates(), loadHistoryJobs()])
        }
      } catch {
        // keep polling quiet; the visible job state is enough context
      } finally { polling = false }
    }, 4000)
    return () => { cancelled = true; window.clearInterval(timer) }
  }, [currentJob, loadAssets, loadHistoryJobs, loadJobs, loadTemplates])

  const promptForAsset = useCallback((asset: ImageAsset) => {
    const job = [...jobs, ...historyJobs].find(item => item.id === asset.job_id)
    if (job) return job.prompt
    if (currentJob?.id === asset.job_id) return currentJob.prompt
    return asset.revised_prompt || ''
  }, [currentJob, historyJobs, jobs])

  const fillTemplate = (template: ImagePromptTemplate) => {
    const nextModel = template.model || 'gpt-image-2'
    setSelectedTemplateId(template.id)
    setPrompt(template.prompt)
    setModel(nextModel)
    setSize(normalizeImageSizeForModel(nextModel, template.size || 'auto'))
    setQuality(template.quality || 'auto')
    setOutputFormat(template.output_format || 'png')
    setBackground(template.background || 'auto')
    setStyle(template.style || '')
    setTemplateName(template.name)
    setTemplateTags(tagsToText(template.tags))
  }

  const applyTemplate = (template: ImagePromptTemplate) => {
    fillTemplate(template)
    navigate('/images/studio')
  }

  const switchPromptsTab = (tab: PromptsTab) => {
    setPromptsTab(tab)
    try {
      window.localStorage.setItem(PROMPTS_TAB_STORAGE_KEY, tab)
    } catch {
      // Storage may be unavailable (private mode); the tab still switches.
    }
  }

  // Template names are limited to 100 characters (code points) server-side.
  const sourceTemplateName = (title: string) => Array.from(title).slice(0, 100).join('')

  // A GitHub prompt only carries text: keep the current model and output
  // settings, replace the prompt, and drop the template link.
  const applySourceItem = (item: ImagePromptSourceItem) => {
    setSelectedTemplateId(null)
    setPrompt(item.prompt)
    setTemplateName(sourceTemplateName(item.title))
    setTemplateTags(tagsToText(item.tags))
    navigate('/images/studio')
    showToast(t('images.promptSources.filled'), 'success')
    window.setTimeout(() => promptInputRef.current?.focus(), 0)
  }

  const saveSourceItemAsTemplate = async (item: ImagePromptSourceItem) => {
    try {
      await api.createImagePromptTemplate({
        name: sourceTemplateName(item.title),
        prompt: item.prompt,
        tags: [...item.tags.slice(0, 11), 'GitHub'],
      })
      await loadTemplates()
      showToast(t('images.promptSources.saved'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    }
  }

  const openNewTemplateDialog = () => {
    setTemplateDialogDraft(emptyTemplateDraft())
    setTemplateDialogOpen(true)
  }

  const openEditTemplateDialog = (template: ImagePromptTemplate) => {
    setTemplateDialogDraft(templateDraftFromTemplate(template))
    setTemplateDialogOpen(true)
  }

  const duplicateTemplate = (template: ImagePromptTemplate) => {
    const base = templateDraftFromTemplate(template)
    setTemplateDialogDraft({
      ...base,
      id: null,
      name: `${base.name || t('images.untitledTemplate')} (${t('images.collections.copySuffix')})`,
    })
    setTemplateDialogOpen(true)
  }

  const starterPayload = (starter: PromptStarter): ImagePromptTemplatePayload => {
    const preset = IMAGE_STYLE_PRESETS.find(item => item.id === starter.styleID)
    return {
      name: t(`images.workspace.starters.${starter.id}.title`),
      prompt: t(`images.workspace.starters.${starter.id}.prompt`),
      model: 'gpt-image-2.6',
      size: starter.size,
      quality: 'auto',
      output_format: 'png',
      background: 'auto',
      style: preset?.value || '',
      tags: [t('images.collections.starterTag'), preset ? t(`images.stylePreset.${preset.id}`) : ''].filter(Boolean),
    }
  }

  const useStarterInStudio = (starter: PromptStarter) => {
    const preset = IMAGE_STYLE_PRESETS.find(item => item.id === starter.styleID)
    setSelectedTemplateId(null)
    setPrompt(t(`images.workspace.starters.${starter.id}.prompt`))
    setStyle(preset?.value || '')
    setSize(sizeForAspect(model, aspectFromSize(starter.size)))
    setImageToImageMode(false)
    navigate('/images/studio')
    window.requestAnimationFrame(() => promptInputRef.current?.focus())
  }

  const saveStarterToLibrary = async (starter: PromptStarter) => {
    if (savingStarterID || importingStarters) return
    setSavingStarterID(starter.id)
    try {
      await api.createImagePromptTemplate(starterPayload(starter))
      await loadTemplates()
      showToast(t('images.templateSaved'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    } finally {
      setSavingStarterID(null)
    }
  }

  const importAllStarterTemplates = async () => {
    if (importingStarters) return
    setImportingStarters(true)
    try {
      for (const starter of PROMPT_LIBRARY_STARTERS) {
        await api.createImagePromptTemplate(starterPayload(starter))
      }
      await loadTemplates()
      showToast(t('images.collections.startersImported', { count: PROMPT_LIBRARY_STARTERS.length }), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    } finally {
      setImportingStarters(false)
    }
  }

  const updateTemplateDialogDraft = (patch: Partial<TemplateEditorDraft>) => {
    setTemplateDialogDraft(prev => ({ ...prev, ...patch }))
  }

  const saveCurrentPromptAsTemplate = async () => {
    if (!prompt.trim()) {
      showToast(t('images.promptRequired'), 'error')
      return
    }
    const payload: ImagePromptTemplatePayload = {
      name: templateName.trim() || prompt.trim().slice(0, 24) || t('images.untitledTemplate'),
      prompt,
      model,
      size: size === 'auto' ? '' : size,
      quality: quality === 'auto' ? '' : quality,
      output_format: outputFormat,
      background: background === 'auto' ? '' : background,
      style,
      tags: parseTags(templateTags),
    }
    setSaveTemplateSaving(true)
    try {
      await api.createImagePromptTemplate(payload)
      showToast(t('images.templateSaved'), 'success')
      setTemplateName('')
      setTemplateTags('')
      setSaveTemplateOpen(false)
      await loadTemplates()
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    } finally {
      setSaveTemplateSaving(false)
    }
  }

  const saveTemplateDialog = async () => {
    if (!templateDialogDraft.prompt.trim()) {
      showToast(t('images.promptRequired'), 'error')
      return
    }
    const payload: ImagePromptTemplatePayload = {
      name: templateDialogDraft.name.trim() || templateDialogDraft.prompt.trim().slice(0, 24) || t('images.untitledTemplate'),
      prompt: templateDialogDraft.prompt,
      model: templateDialogDraft.model,
      size: templateDialogDraft.size === 'auto' ? '' : templateDialogDraft.size,
      quality: templateDialogDraft.quality === 'auto' ? '' : templateDialogDraft.quality,
      output_format: templateDialogDraft.outputFormat,
      background: templateDialogDraft.background === 'auto' ? '' : templateDialogDraft.background,
      style: templateDialogDraft.style,
      tags: parseTags(templateDialogDraft.tags),
    }
    setTemplateDialogSaving(true)
    try {
      if (templateDialogDraft.id) {
        await api.updateImagePromptTemplate(templateDialogDraft.id, payload)
        showToast(t('images.templateUpdated'), 'success')
      } else {
        await api.createImagePromptTemplate(payload)
        showToast(t('images.templateSaved'), 'success')
      }
      setTemplateDialogOpen(false)
      setTemplateDialogDraft(emptyTemplateDraft())
      await loadTemplates()
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    } finally {
      setTemplateDialogSaving(false)
    }
  }

  const toggleFavorite = async (template: ImagePromptTemplate) => {
    try {
      await api.updateImagePromptTemplate(template.id, {
        name: template.name,
        prompt: template.prompt,
        model: template.model,
        size: template.size,
        quality: template.quality,
        output_format: template.output_format,
        background: template.background,
        style: template.style,
        tags: template.tags,
        favorite: !template.favorite,
      })
      await loadTemplates()
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    }
  }

  const deleteTemplate = async (template: ImagePromptTemplate) => {
    const ok = await confirm({
      title: t('images.deleteTemplateTitle'),
      description: template.name,
      confirmText: t('common.delete'),
      tone: 'destructive',
    })
    if (!ok) return
    try {
      await api.deleteImagePromptTemplate(template.id)
      if (selectedTemplateId === template.id) setSelectedTemplateId(null)
      if (templateDialogDraft.id === template.id) {
        setTemplateDialogOpen(false)
        setTemplateDialogDraft(emptyTemplateDraft())
      }
      await loadTemplates()
      showToast(t('images.templateDeleted'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.deleteFailed'), 'error')
    }
  }

  const createJobPayload = (sourcePrompt = prompt): CreateImageJobPayload => {
    const payload: CreateImageJobPayload = {
      prompt: sourcePrompt,
      model,
      output_format: outputFormat,
    }
    if (size !== 'auto') payload.size = size
    if (quality !== 'auto') payload.quality = quality
    if (background !== 'auto') payload.background = background
    if (upscale) payload.upscale = upscale
    if (style.trim()) payload.style = style.trim()
    if (apiKeyID) payload.api_key_id = Number(apiKeyID)
    if (selectedTemplateId) payload.template_id = selectedTemplateId
    if (imageToImageMode && inputImageDataURLs.length > 0) payload.input_images = inputImageDataURLs
    return payload
  }

  const submitJob = async (payload = createJobPayload(), forceMode?: 'text' | 'edit') => {
    const isEditMode = forceMode != null
      ? forceMode === 'edit'
      : Array.isArray(payload.input_images) && payload.input_images.length > 0
    if (!payload.prompt.trim()) {
      showToast(t('images.promptRequired'), 'error')
      return
    }
    if (isEditMode && (!payload.input_images || payload.input_images.length === 0)) {
      showToast(t('images.inputImageRequired'), 'error')
      return
    }
    setSubmitting(true)
    try {
      const res = isEditMode
        ? await api.createImageEditJob(payload)
        : await api.createImageJob(payload)
      setCurrentJob(res.job)
      await loadJobs()
      showToast(t('images.jobCreated'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.createJobFailed'), 'error')
    } finally {
      setSubmitting(false)
    }
  }

  const loadAssetBlob = useCallback(async (asset: ImageAsset): Promise<Blob> => {
    let blob = blobFromInlineImageAsset(asset)
    if (blob) {
      await writeCachedImageAsset(asset, blob)
      return blob
    }
    blob = await readCachedImageAsset(asset.id)
    if (blob) return blob
    blob = await api.getImageAssetFile(asset.id)
    await writeCachedImageAsset(asset, blob)
    return blob
  }, [])

  const copyAssetImage = async (asset: ImageAsset) => {
    try {
      const blob = await loadAssetBlob(asset)
      await copyImageBlobToClipboard(blob)
      showToast(t('images.workspace.imageCopied'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.workspace.copyImageFailed'), 'error')
    }
  }

  const continueEditFromAsset = async (asset: ImageAsset, promptOverride?: string) => {
    try {
      const blob = await loadAssetBlob(asset)
      const dataURL = await blobToDataURL(blob)
      const nextPrompt = (promptOverride ?? promptForAsset(asset)).trim()
      const nextModel = asset.model || model
      setImageToImageMode(true)
      setInputImageDataURLs([dataURL])
      if (nextPrompt) setPrompt(nextPrompt)
      if (nextModel) {
        setModel(nextModel)
        setSize(current => normalizeImageSizeForModel(nextModel, current))
      }
      setPreviewAsset(null)
      navigate('/images/studio')
      showToast(t('images.workspace.loadedAsReference'), 'success')
      window.requestAnimationFrame(() => promptInputRef.current?.focus())
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    }
  }

  const openGalleryPicker = async () => {
    if (inputImageDataURLs.length >= MAX_INPUT_IMAGES) {
      showToast(t('images.maxInputImages', { max: MAX_INPUT_IMAGES }), 'error')
      return
    }
    setGalleryPickerOpen(true)
    setGalleryPickerLoading(true)
    try {
      const res = await api.getImageAssets({ page: 1, pageSize: 48 })
      setGalleryPickerAssets(res.assets ?? [])
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      setGalleryPickerLoading(false)
    }
  }

  const confirmGalleryPicker = async (chosenAssets: ImageAsset[]) => {
    if (chosenAssets.length === 0) {
      setGalleryPickerOpen(false)
      return
    }
    setGalleryPickerConfirming(true)
    try {
      const remaining = MAX_INPUT_IMAGES - inputImageDataURLsRef.current.length
      const toAdd = chosenAssets.slice(0, remaining)
      const dataURLs: string[] = []
      for (const asset of toAdd) {
        const blob = await loadAssetBlob(asset)
        dataURLs.push(await blobToDataURL(blob))
      }
      if (dataURLs.length > 0) {
        setInputImageDataURLs(current => [...current, ...dataURLs].slice(0, MAX_INPUT_IMAGES))
        setImageToImageMode(true)
        showToast(t('imageStudioPortal.galleryImagesAdded', { count: dataURLs.length }), 'success')
      }
      setGalleryPickerOpen(false)
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      setGalleryPickerConfirming(false)
    }
  }

  const applyJobToComposer = async (summary: ImageGenerationJob, autoSubmit: boolean) => {
    let job: ImageGenerationJob
    try { job = (await api.getImageJob(summary.id, { summary: false })).job }
    catch (err) { showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error'); return }

    const params = jobParams(job)
    const missingInputs = Boolean(params.input_images?.some(value => value.startsWith('queue-input:')))
    if (autoSubmit && missingInputs) {
      showToast(t('images.workspace.referenceExpired'), 'error'); return
    }
    const nextModel = params.model || 'gpt-image-2'
    const nextSize = normalizeImageSizeForModel(nextModel, params.size || 'auto')
    const isEditJob = !missingInputs && Boolean(params.input_images && params.input_images.length > 0)
    setPrompt(job.prompt)
    setModel(nextModel)
    setSize(nextSize)
    setQuality(params.quality || 'auto')
    setOutputFormat(params.output_format || 'png')
    setBackground(params.background || 'auto')
    setUpscale(normalizeUpscale(params.upscale))
    setStyle(params.style || '')
    setSelectedTemplateId(params.template_id ? Number(params.template_id) : null)
    if (isEditJob) {
      setImageToImageMode(true)
      setInputImageDataURLs(params.input_images!)
    } else {
      setImageToImageMode(false)
      setInputImageDataURLs([])
    }
    navigate('/images/studio')
    if (!autoSubmit) {
      showToast(t('images.workspace.filledFromJob'), 'success')
      window.requestAnimationFrame(() => promptInputRef.current?.focus())
      return
    }
    void submitJob({
      prompt: job.prompt,
      model: nextModel,
      size: nextSize !== 'auto' ? nextSize : undefined,
      quality: params.quality && params.quality !== 'auto' ? params.quality : undefined,
      output_format: params.output_format || 'png',
      background: params.background && params.background !== 'auto' ? params.background : undefined,
      upscale: normalizeUpscale(params.upscale) || undefined,
      style: params.style,
      api_key_id: apiKeyID ? Number(apiKeyID) : undefined,
      template_id: params.template_id ? Number(params.template_id) : undefined,
      input_images: isEditJob ? params.input_images : undefined,
    }, isEditJob ? 'edit' : 'text')
  }

  const fillFormFromJob = (summary: ImageGenerationJob) => {
    void applyJobToComposer(summary, false)
  }

  const rerunFromJob = async (summary: ImageGenerationJob) => {
    await applyJobToComposer(summary, true)
  }

  const rerunFromAsset = (asset: ImageAsset) => {
    const job = jobs.find(item => item.id === asset.job_id) || currentJob
    setPreviewAsset(null)
    if (job?.id === asset.job_id) {
      rerunFromJob(job)
      return
    }
    if (asset.revised_prompt) {
      const nextModel = asset.model || 'gpt-image-2'
      setPrompt(asset.revised_prompt)
      setModel(nextModel)
      setSize(current => normalizeImageSizeForModel(nextModel, current))
      setOutputFormat(asset.output_format || 'png')
      navigate('/images/studio')
      void submitJob({ prompt: asset.revised_prompt, model: nextModel, output_format: asset.output_format || 'png' })
    }
  }

  const saveAssetPromptAsTemplate = async (asset: ImageAsset) => {
    const sourcePrompt = promptForAsset(asset)
    if (!sourcePrompt.trim()) {
      showToast(t('images.promptRequired'), 'error')
      return
    }
    try {
      await api.createImagePromptTemplate({
        name: `${asset.model || 'image'} ${assetResolution(asset)}`,
        prompt: sourcePrompt,
        model: asset.model || 'gpt-image-2',
        size: asset.requested_size || '',
        quality: asset.quality || '',
        output_format: asset.output_format || 'png',
        tags: [t('images.galleryTag')],
      })
      await loadTemplates()
      showToast(t('images.templateSaved'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
    }
  }

  const copyPrompt = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      showToast(t('common.copied'), 'success')
    } catch {
      showToast(t('common.copyFailed'), 'error')
    }
  }

  const downloadAsset = async (asset: ImageAsset) => {
    try {
      let blob: Blob | null = null
      try {
        blob = await api.getImageAssetFile(asset.id, true)
        await writeCachedImageAsset(asset, blob)
      } catch {
        blob = await readCachedImageAsset(asset.id)
      }
      if (!blob) {
        throw new Error(t('images.downloadFailed'))
      }
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = asset.filename || `image-${asset.id}.${asset.output_format || 'png'}`
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.downloadFailed'), 'error')
    }
  }

  const deleteAsset = async (asset: ImageAsset) => {
    const ok = await confirm({
      title: t('images.deleteAssetTitle'),
      description: asset.filename,
      confirmText: t('common.delete'),
      tone: 'destructive',
    })
    if (!ok) return
    try {
      await api.deleteImageAsset(asset.id)
      const url = assetURLs[asset.id]
      if (url) URL.revokeObjectURL(url)
      await deleteCachedImageAsset(asset.id)
      assetURLRequestsRef.current.delete(asset.id)
      setAssetURLs(prev => {
        const next = { ...prev }
        delete next[asset.id]
        return next
      })
      setAssets(prev => prev.filter(item => item.id !== asset.id))
      setHistoryJobs(prev => prev.map(job => ({
        ...job,
        assets: job.assets?.filter(item => item.id !== asset.id),
      })))
      setPreviewAsset(prev => prev?.id === asset.id ? null : prev)
      await loadAssets()
      if (activeView === 'history') {
        await loadHistoryJobs()
      }
      if (currentJob?.assets?.some(item => item.id === asset.id)) {
        const res = await api.getImageJob(currentJob.id, {
          includeCache: false,
        })
        setCurrentJob(res.job)
      }
      showToast(t('images.assetDeleted'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.deleteFailed'), 'error')
    }
  }

  const deleteJob = async (job: ImageGenerationJob) => {
    const ok = await confirm({
      title: t('images.deleteJobTitle'),
      description: t('images.deleteJobDesc', { id: job.id }),
      confirmText: t('common.delete'),
      tone: 'destructive',
    })
    if (!ok) return
    try {
      await api.deleteImageJob(job.id)
      const jobAssets = job.assets ?? []
      const deletedAssetIds = new Set(jobAssets.map(asset => asset.id))
      for (const asset of jobAssets) {
        const url = assetURLs[asset.id]
        if (url) URL.revokeObjectURL(url)
        assetURLRequestsRef.current.delete(asset.id)
      }
      await Promise.all(jobAssets.map(asset => deleteCachedImageAsset(asset.id)))
      setAssetURLs(prev => {
        const next = { ...prev }
        deletedAssetIds.forEach(id => {
          delete next[id]
        })
        return next
      })
      setAssets(prev => prev.filter(asset => !deletedAssetIds.has(asset.id)))
      setJobs(prev => prev.filter(item => item.id !== job.id))
      setHistoryJobs(prev => prev.filter(item => item.id !== job.id))
      setHistoryTotal(total => Math.max(0, total - 1))
      setPreviewAsset(prev => prev && deletedAssetIds.has(prev.id) ? null : prev)
      setCurrentJob(prev => prev?.id === job.id ? null : prev)
      await Promise.all([loadJobs(), loadAssets(), loadHistoryJobs()])
      showToast(t('images.jobDeleted'), 'success')
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.deleteFailed'), 'error')
    }
  }

  const latestAsset = currentJob?.assets?.[0]
  const recentJobs = jobs.slice(0, STUDIO_FILMSTRIP_SIZE)
  const filteredTemplates = useMemo(() => selectImageTemplates(templates, {
    query: templateSearch, tag: selectedTag, favoritesOnly: templateFavoritesOnly, sort: templateSort,
  }), [templates, templateSearch, selectedTag, templateFavoritesOnly, templateSort])
  const filteredAssets = useMemo(() => selectImageAssets(assets, {
    query: gallerySearch, orientation: galleryOrientation, model: galleryModel,
  }, promptForAsset), [assets, gallerySearch, galleryOrientation, galleryModel, promptForAsset])
  const filteredHistoryJobs = useMemo(() => selectImageJobs(historyJobs, {
    query: historySearch, status: historyStatusFilter, model: historyModel,
  }), [historyJobs, historySearch, historyStatusFilter, historyModel])
  const historyGroups = useMemo(() => {
    const groups = new Map<string, ImageGenerationJob[]>()
    for (const job of filteredHistoryJobs) {
      const day = formatBeijingTime(job.created_at).split(' ')[0]
      const group = groups.get(day) ?? []
      group.push(job)
      groups.set(day, group)
    }
    return Array.from(groups.entries())
  }, [filteredHistoryJobs])
  const previewAssets = activeView === 'gallery' ? filteredAssets : activeView === 'history' ? filteredHistoryJobs.flatMap(job => job.assets ?? []) : currentJob?.assets ?? []
  const previewIndex = previewAsset ? previewAssets.findIndex(asset => asset.id === previewAsset.id) : -1
  const navigatePreview = (direction: -1 | 1) => {
    const next = previewAssets[previewIndex + direction]
    if (previewIndex >= 0 && next) setPreviewAsset(next)
  }
  const resetTemplateFilters = () => { setTemplateSearch(''); setSelectedTag(''); setTemplateFavoritesOnly(false) }
  const resetGalleryFilters = () => { setGallerySearch(''); setGalleryOrientation('all'); setGalleryModel('') }
  const resetHistoryFilters = () => { setHistorySearch(''); setHistoryStatusFilter('all'); setHistoryModel('') }
  const openStarterTemplate = (starter: PromptStarter) => {
    const preset = IMAGE_STYLE_PRESETS.find(item => item.id === starter.styleID)
    setTemplateDialogDraft({
      ...emptyTemplateDraft(),
      name: t(`images.workspace.starters.${starter.id}.title`),
      prompt: t(`images.workspace.starters.${starter.id}.prompt`),
      model: 'gpt-image-2.6',
      size: starter.size,
      style: preset?.value || '',
      tags: [t('images.collections.starterTag'), preset ? t(`images.stylePreset.${preset.id}`) : ''].filter(Boolean).join(', '),
    })
    setTemplateDialogOpen(true)
  }
  const backgroundOptions = useMemo(
    () => [
      { label: t('images.backgroundOptions.auto'), value: 'auto' },
      { label: t('images.backgroundOptions.opaque'), value: 'opaque' },
      {
        label: t('images.backgroundOptions.transparent'),
        value: 'transparent',
      },
    ],
    [t],
  )
  const upscaleOptions = useMemo(
    () => [
      { label: t('images.upscaleOptions.auto'), value: '' },
      { label: t('images.upscaleOptions.none'), value: 'none' },
      { label: t('images.upscaleOptions.2k'), value: '2k' },
      { label: t('images.upscaleOptions.4k'), value: '4k' },
    ],
    [t],
  )
  const hasGenerationDraft = Boolean(
    prompt.trim() ||
    selectedTemplateId ||
    templateName.trim() ||
    templateTags.trim() ||
    style.trim() ||
    model !== 'gpt-image-2' ||
    size !== 'auto' ||
    quality !== 'auto' ||
    outputFormat !== 'png' ||
    background !== 'auto' ||
    upscale ||
    apiKeyID ||
    imageToImageMode ||
    inputImageDataURLs.length > 0
  )

  const clearGenerationForm = () => {
    setSelectedTemplateId(null)
    setPrompt('')
    setModel('gpt-image-2')
    setSize('auto')
    setQuality('auto')
    setOutputFormat('png')
    setBackground('auto')
    setUpscale('')
    setStyle('')
    setAPIKeyID('')
    setTemplateName('')
    setTemplateTags('')
    setImageToImageMode(false)
    setInputImageDataURLs([])
  }

  const changeGenerationModel = (value: string) => {
    setModel(value)
    setSize(current => sizeForAspect(value, aspectFromSize(current)))
  }

  const selectedPreset = IMAGE_STYLE_PRESETS.find(preset => preset.value === style.trim())
  const advancedCount = [quality !== 'auto', outputFormat !== 'png', background !== 'auto', Boolean(upscale), Boolean(apiKeyID), Boolean(style.trim() && !selectedPreset)].filter(Boolean).length

  const applyInspiration = (index: number) => {
    const starter = STUDIO_STARTERS[index % STUDIO_STARTERS.length]
    setPrompt(t(`images.workspace.starters.${starter.id}.prompt`))
    setStyle(IMAGE_STYLE_PRESETS.find(preset => preset.id === starter.styleID)?.value || '')
    setSelectedTemplateId(null)
    inspirationIndexRef.current = index + 1
    promptInputRef.current?.focus()
  }

  const submitGeneration = () => {
    if (!submitting) void submitJob(createJobPayload(), imageToImageMode ? 'edit' : 'text')
  }

  const currentJobParams = jobParams(currentJob)
  const activeCanvasRequestedSize = currentJobParams.size || size
  const activeCanvasRequestedModel = currentJobParams.model || model

  const generationForm = (
    <section className="studio-composer" aria-label={t('images.workspace.createPanel')}>
      <div className="studio-panel-heading">
        <h2><SlidersHorizontal className="size-4 text-primary" />{t('images.workspace.createPanel')}</h2>
        <span>CREATE</span>
      </div>
      <div className="studio-form-scroll">
        <div className="studio-mode-switch" role="group" aria-label={t('images.mode')}>
          <button type="button" aria-pressed={!imageToImageMode} onClick={() => setImageToImageMode(false)}>
            <Wand2 className="size-3.5" />{t('images.textToImage')}
          </button>
          <button type="button" aria-pressed={imageToImageMode} onClick={() => setImageToImageMode(true)}>
            <Images className="size-3.5" />{t('images.imageToImage')}
          </button>
        </div>

        <div>
          <div className="studio-field-heading">
            <label htmlFor="image-studio-prompt">{t('images.prompt')}</label>
            <button type="button" className="studio-text-action" onClick={() => applyInspiration(inspirationIndexRef.current)}>
              <Shuffle className="size-3" />{t('images.workspace.inspireMe')}
            </button>
          </div>
          <div
            className="studio-prompt-editor"
            onDragOver={e => {
              if (Array.from(e.dataTransfer.types).includes('Files')) e.preventDefault()
            }}
            onDrop={e => {
              const files = Array.from(e.dataTransfer.files || []).filter(f => f.type.startsWith('image/'))
              if (files.length === 0) return
              e.preventDefault()
              appendInputImages(files, { autoSwitch: true, toastOnSwitch: true })
            }}
          >
            <textarea
              ref={promptInputRef}
              id="image-studio-prompt"
              value={prompt}
              onChange={e => setPrompt(e.target.value)}
              onKeyDown={e => {
                if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault()
                  submitGeneration()
                }
              }}
              placeholder={t('images.workspace.promptPlaceholder')}
            />
            <div className="studio-prompt-footer">
              <span className="tabular-nums">{t('images.promptChars', { count: prompt.length })}</span>
              <span className="flex items-center gap-1.5">
                <span className="hidden text-[10px] opacity-75 sm:inline">{t('images.workspace.pasteHintShort')}</span>
                <kbd title={t('images.promptShortcut')}>⌘ / Ctrl ↵</kbd>
              </span>
            </div>
          </div>
          <div className="mt-2.5 flex items-center justify-between gap-2">
            <button
              type="button"
              className="studio-text-action"
              aria-expanded={templatePickerOpen}
              aria-controls="studio-template-picker"
              onClick={() => setTemplatePickerOpen(open => !open)}
            >
              <LayoutTemplate className="size-3" />{t('images.selectTemplate')}
              <ChevronDown className={cn('size-3 transition-transform', templatePickerOpen && 'rotate-180')} />
            </button>
            <button
              type="button"
              className="studio-text-action text-muted-foreground disabled:opacity-40"
              disabled={!prompt.trim()}
              onClick={() => setSaveTemplateOpen(true)}
            >
              <Save className="size-3" />{t('images.saveAsTemplate')}
            </button>
          </div>
          {templatePickerOpen && (
            <QuickTemplatePicker
              templates={templates}
              selectedId={selectedTemplateId}
              onSelect={template => {
                fillTemplate(template)
                setTemplatePickerOpen(false)
              }}
              onClear={() => setSelectedTemplateId(null)}
            />
          )}
        </div>

        {imageToImageMode && (
          <ReferenceImagePanel
            images={inputImageDataURLs}
            maxImages={MAX_INPUT_IMAGES}
            onFiles={files => appendInputImages(files)}
            onRemove={index => setInputImageDataURLs(prev => prev.filter((_, i) => i !== index))}
            onClearAll={() => setInputImageDataURLs([])}
            onOpenGalleryPicker={() => void openGalleryPicker()}
          />
        )}

        <div className="studio-settings-section">
          <ModelTierSelector value={model} onChange={changeGenerationModel} />
          <AspectRatioGrid model={model} size={size} onChange={setSize} />
          <StylePresetGrid value={style} onChange={setStyle} studio />
        </div>

        <div className="border-t border-border/80 pt-1">
          <button
            type="button"
            className="studio-advanced-toggle"
            aria-expanded={advancedOpen}
            aria-controls="studio-advanced-params"
            onClick={() => setAdvancedOpen(open => !open)}
          >
            <span className="flex items-center gap-2">
              <SlidersHorizontal className="size-3.5" />{t('images.advancedParams')}
              {advancedCount > 0 && <span className="rounded bg-primary/10 px-1.5 text-[10px] text-primary">{advancedCount}</span>}
            </span>
            <ChevronDown className={cn('size-3.5 transition-transform', advancedOpen && 'rotate-180')} />
          </button>
          {advancedOpen && (
            <div id="studio-advanced-params" className="studio-advanced-content">
              <Field label={t('images.quality')}>
                <Select value={quality} onValueChange={setQuality} options={imageQualityOptions(model).map(option => ({ ...option, label: t(`images.workspace.quality.${option.value}`) }))} compact />
              </Field>
              <Field label={t('images.format')}>
                <Select value={outputFormat} onValueChange={setOutputFormat} options={FORMAT_OPTIONS} compact />
              </Field>
              <Field label={t('images.background')}>
                <Select value={background} onValueChange={setBackground} options={backgroundOptions} compact />
              </Field>
              <Field label={t('images.localUpscale')}>
                <Select value={upscale} onValueChange={setUpscale} options={upscaleOptions} compact />
              </Field>
              <div className="studio-full-field">
                <Field label={t('images.apiKey')}>
                  <Select
                    value={apiKeyID}
                    onValueChange={setAPIKeyID}
                    options={[
                      { label: t('images.autoApiKey'), value: '' },
                      ...apiKeys.map(key => ({ label: key.name ? `${key.name} · ${key.key}` : key.key, value: String(key.id) })),
                    ]}
                    compact
                  />
                </Field>
              </div>
              <div className="studio-full-field">
                <Field label={t('images.style')}>
                  <Input value={style} onChange={e => setStyle(e.target.value)} placeholder={t('images.stylePlaceholder')} />
                </Field>
              </div>
            </div>
          )}
        </div>
      </div>

      <div className="studio-submit-area">
        <div className="studio-submit-summary">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="font-mono">{outputFormat.toUpperCase()}</span><span>·</span>
            <span>{t(`images.workspace.quality.${quality}`, { defaultValue: quality })}</span>
            {selectedPreset && <><span>·</span><span className="truncate">{t(`images.stylePreset.${selectedPreset.id}`)}</span></>}
          </span>
          <button type="button" className="inline-flex shrink-0 items-center gap-1 rounded disabled:opacity-40 hover:text-foreground" disabled={submitting || !hasGenerationDraft} onClick={clearGenerationForm}>
            <RefreshCcw className="size-3" />{t('images.clearSelection')}
          </button>
        </div>
        <Button className="studio-submit-button" disabled={submitting || !prompt.trim()} onClick={submitGeneration}>
          {submitting ? <Loader2 className="size-4 animate-spin" /> : <Wand2 className="size-4" />}
          {submitting ? t('images.workspace.submitting') : t('images.generateImage')}
          <ArrowRight className="ml-auto size-4" />
        </Button>
      </div>
    </section>
  )

  const studioEmptyContent = (
    <div className="studio-empty animate-image-studio-fade-in">
      <div className="studio-art-stack" aria-hidden="true">
        <div className="studio-art-print"><StudioArtwork scene="landscape" /><span className="studio-art-label">01 / EXPLORE</span></div>
        <div className="studio-art-print"><StudioArtwork scene="architecture" /><span className="studio-art-label">03 / IMAGINE</span></div>
        <div className="studio-art-print"><StudioArtwork scene="product" /><span className="studio-art-label">02 / CREATE</span></div>
      </div>
      <h3>{t('images.workspace.emptyTitle')}</h3>
      <p className="studio-empty-description">{t('images.workspace.emptyDescription')}</p>
      <div className="studio-inspiration-label">{t('images.workspace.startWithIdea')}</div>
      <div className="studio-inspirations">
        {STUDIO_STARTERS.map((starter, index) => (
          <button key={starter.id} type="button" className="studio-inspiration" onClick={() => applyInspiration(index)}>
            <StudioArtwork scene={starter.id} className="studio-inspiration-art" />
            <span className="studio-inspiration-copy">
              <strong>{t(`images.workspace.starters.${starter.id}.title`)}</strong>
              <small>{t(`images.workspace.starters.${starter.id}.subtitle`)}</small>
            </span>
            <ArrowUpRight className="size-3 shrink-0 text-muted-foreground" />
          </button>
        ))}
      </div>
    </div>
  )

  const studioCanvas = (
    <StudioStageCanvas
      currentJob={currentJob}
      assets={currentJob?.assets ?? []}
      getPreviewURL={asset => assetPreviewURL(asset, assetURLs)}
      getThumbnailURL={asset => assetThumbnailURL(asset, assetURLs)}
      prompt={currentJob?.prompt || (latestAsset ? promptForAsset(latestAsset) : '')}
      requestedSize={activeCanvasRequestedSize}
      requestedModel={activeCanvasRequestedModel}
      emptyContent={studioEmptyContent}
      onPreview={asset => setPreviewAsset(asset)}
      onDownload={asset => void downloadAsset(asset)}
      onCopyImage={asset => copyAssetImage(asset)}
      onCopyPrompt={() => {
        if (currentJob?.prompt) void copyPrompt(currentJob.prompt)
        else if (latestAsset) void copyPrompt(promptForAsset(latestAsset) || latestAsset.revised_prompt || '')
      }}
      onContinueEdit={asset => void continueEditFromAsset(asset, currentJob?.prompt)}
      onFillForm={currentJob ? () => fillFormFromJob(currentJob) : undefined}
      onRerun={currentJob ? () => void rerunFromJob(currentJob) : undefined}
      onSaveTemplate={asset => void saveAssetPromptAsTemplate(asset)}
      onDelete={asset => void deleteAsset(asset)}
    />
  )

  const templateLibrary = (
    <PromptLibraryView
      templates={templates}
      filteredTemplates={filteredTemplates}
      allTags={allTags}
      loading={loading}
      selectedTemplateId={selectedTemplateId}
      templateSearch={templateSearch}
      selectedTag={selectedTag}
      favoritesOnly={templateFavoritesOnly}
      templateSort={templateSort}
      starters={PROMPT_LIBRARY_STARTERS}
      importingStarters={importingStarters}
      savingStarterID={savingStarterID}
      onSearchChange={setTemplateSearch}
      onTagChange={setSelectedTag}
      onFavoritesOnlyChange={setTemplateFavoritesOnly}
      onSortChange={setTemplateSort}
      onResetFilters={resetTemplateFilters}
      onNewTemplate={openNewTemplateDialog}
      onOpenStarter={openStarterTemplate}
      onUseStarter={useStarterInStudio}
      onSaveStarter={starter => void saveStarterToLibrary(starter)}
      onImportAllStarters={() => void importAllStarterTemplates()}
      onApply={applyTemplate}
      onFavorite={template => void toggleFavorite(template)}
      onEdit={openEditTemplateDialog}
      onDuplicate={duplicateTemplate}
      onCopyPrompt={text => void copyPrompt(text)}
      onDelete={template => void deleteTemplate(template)}
    />
  )

  const timelineJobs = currentJob
    ? [currentJob, ...recentJobs.filter(job => job.id !== currentJob.id)]
    : recentJobs
  const jobTimelinePanel = (
    <StudioFilmstrip
      jobs={timelineJobs}
      activeJobId={currentJob?.id}
      loading={loading}
      getThumbnailSrc={asset => assetThumbnailURL(asset, assetURLs)}
      onSelect={job => setCurrentJob(job)}
      onRefresh={() => void loadJobs()}
      onViewAll={() => navigate('/images/history')}
    />
  )

  const selectHistoryJob = (job: ImageGenerationJob) => {
    setCurrentJob(job)
    navigate('/images/studio')
    void api.getImageJob(job.id, { includeCache: false }).then(res => setCurrentJob(res.job)).catch(() => {
      // The selected history row is already enough if the refresh fails.
    })
  }

  const historyView = (
    <HistoryView
      jobs={historyJobs}
      filteredJobs={filteredHistoryJobs}
      historyGroups={historyGroups}
      historyTotal={historyTotal}
      historyPage={historyPage}
      pageSize={IMAGE_JOB_HISTORY_PAGE_SIZE}
      loading={historyLoading}
      historySearch={historySearch}
      statusFilter={historyStatusFilter}
      historyModel={historyModel}
      getThumbnailURL={asset => assetThumbnailURL(asset, assetURLs)}
      onSearchChange={setHistorySearch}
      onStatusFilterChange={setHistoryStatusFilter}
      onModelChange={setHistoryModel}
      onResetFilters={resetHistoryFilters}
      onRefresh={() => void loadHistoryJobs()}
      onPageChange={setHistoryPage}
      onStartCreating={() => navigate('/images/studio')}
      onSelectJob={selectHistoryJob}
      onPreviewAsset={asset => setPreviewAsset(asset)}
      onDownloadAsset={asset => void downloadAsset(asset)}
      onCopyImage={asset => copyAssetImage(asset)}
      onContinueEdit={(asset, jobPrompt) => void continueEditFromAsset(asset, jobPrompt)}
      onCopyPrompt={text => copyPrompt(text)}
      onFillForm={fillFormFromJob}
      onRerun={job => void rerunFromJob(job)}
      onSaveTemplate={asset => void saveAssetPromptAsTemplate(asset)}
      onDeleteJob={job => void deleteJob(job)}
      onDeleteAsset={asset => void deleteAsset(asset)}
    />
  )

  const galleryView = (
    <GalleryView
      assets={assets}
      filteredAssets={filteredAssets}
      assetTotal={assetTotal}
      assetPage={assetPage}
      pageSize={IMAGE_ASSET_PAGE_SIZE}
      loading={loading || assetsLoading}
      gallerySearch={gallerySearch}
      galleryOrientation={galleryOrientation}
      galleryModel={galleryModel}
      galleryLayout={galleryLayout}
      getThumbnailURL={asset => assetThumbnailURL(asset, assetURLs)}
      promptForAsset={promptForAsset}
      onSearchChange={setGallerySearch}
      onOrientationChange={setGalleryOrientation}
      onModelChange={setGalleryModel}
      onLayoutChange={setGalleryLayout}
      onResetFilters={resetGalleryFilters}
      onRefresh={() => void loadAssets().catch(err => showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error'))}
      onPageChange={setAssetPage}
      onContinueCreating={() => navigate('/images/studio')}
      onPreview={asset => setPreviewAsset(asset)}
      onDownload={asset => void downloadAsset(asset)}
      onCopyImage={asset => copyAssetImage(asset)}
      onContinueEdit={asset => void continueEditFromAsset(asset)}
      onCopyPrompt={asset => copyPrompt(promptForAsset(asset) || asset.revised_prompt || '')}
      onRerun={asset => rerunFromAsset(asset)}
      onSaveTemplate={asset => void saveAssetPromptAsTemplate(asset)}
      onDelete={asset => void deleteAsset(asset)}
    />
  )

  return (
    <div className="image-studio-page">
      <header className="studio-topbar">
        <div className="studio-topbar-brand">
          <div className="studio-topbar-title-row">
            <h1>{t('images.title')}</h1>
            <span className="studio-eyebrow">STUDIO</span>
          </div>
          <p>{t('images.workspace.description')}</p>
        </div>

        <ImageStudioTabs activeView={activeView} />

        <div className="studio-header-note">
          <ValuePill tone="neutral">
            <span className="inline-flex items-center gap-1.5">
              <Images className="size-3.5" />
              {t('images.imageCount', { count: assetTotal })}
            </span>
          </ValuePill>
        </div>
      </header>
      {confirmDialog}

      {activeView === 'studio' && (
        <>
          <div className="studio-workspace">
            {generationForm}
            <div className="studio-stage">
              {studioCanvas}
              {jobTimelinePanel}
            </div>
          </div>
          <ImageStudioTips />
        </>
      )}

      {activeView === 'prompts' && (
        <div className="flex flex-col gap-3">
          <div className="studio-prompts-scope studio-prompts-tabs" role="tablist" aria-label={t('images.promptSources.tabsLabel')}>
            <button type="button" role="tab" aria-selected={promptsTab === 'templates'} aria-pressed={promptsTab === 'templates'} onClick={() => switchPromptsTab('templates')}>
              <LayoutTemplate className="size-3.5" />
              <span>{t('images.promptSources.tabTemplates')}</span>
            </button>
            <button type="button" role="tab" aria-selected={promptsTab === 'sources'} aria-pressed={promptsTab === 'sources'} onClick={() => switchPromptsTab('sources')}>
              <GitBranch className="size-3.5" />
              <span>{t('images.promptSources.tabSources')}</span>
            </button>
          </div>
          {promptsTab === 'templates' ? (
            templateLibrary
          ) : (
            <GithubPromptSourcesView
              onApply={applySourceItem}
              onSaveAsTemplate={saveSourceItemAsTemplate}
              onCopyPrompt={text => void copyPrompt(text)}
            />
          )}
        </div>
      )}

      {activeView === 'gallery' && galleryView}

      {activeView === 'history' && historyView}

      <EnhancedLightboxDialog
        asset={previewAsset}
        position={previewIndex}
        count={previewAssets.length}
        onNavigate={navigatePreview}
        imageURL={previewAsset ? assetPreviewURL(previewAsset, assetURLs) : undefined}
        prompt={previewAsset ? promptForAsset(previewAsset) : ''}
        open={Boolean(previewAsset)}
        onClose={() => setPreviewAsset(null)}
        onDownload={asset => void downloadAsset(asset)}
        onCopyImage={asset => copyAssetImage(asset)}
        onCopyPrompt={(asset, text) => void copyPrompt(text || asset.revised_prompt || '')}
        onContinueEdit={(asset, text) => void continueEditFromAsset(asset, text)}
        onUsePrompt={text => {
          setPrompt(text)
          setPreviewAsset(null)
          navigate('/images/studio')
          showToast(t('imageStudioPortal.promptFilled'), 'success')
          window.requestAnimationFrame(() => promptInputRef.current?.focus())
        }}
        onRerun={rerunFromAsset}
        onSaveTemplate={asset => void saveAssetPromptAsTemplate(asset)}
        onDelete={asset => void deleteAsset(asset)}
      />
      <GalleryReferencePickerDialog
        open={galleryPickerOpen}
        assets={galleryPickerAssets}
        loading={galleryPickerLoading}
        confirming={galleryPickerConfirming}
        maxImages={MAX_INPUT_IMAGES}
        currentCount={inputImageDataURLs.length}
        getThumbnailSrc={asset => assetThumbnailURL(asset, assetURLs)}
        getPrompt={promptForAsset}
        onClose={() => setGalleryPickerOpen(false)}
        onConfirm={confirmGalleryPicker}
      />
      <SaveTemplateDialog
        open={saveTemplateOpen}
        prompt={prompt}
        model={model}
        size={size}
        name={templateName}
        tags={templateTags}
        saving={saveTemplateSaving}
        onNameChange={setTemplateName}
        onTagsChange={setTemplateTags}
        onClose={() => setSaveTemplateOpen(false)}
        onSave={() => void saveCurrentPromptAsTemplate()}
      />
      <TemplateEditorDialog
        open={templateDialogOpen}
        draft={templateDialogDraft}
        saving={templateDialogSaving}
        onClose={() => setTemplateDialogOpen(false)}
        onChange={updateTemplateDialogDraft}
        onSave={() => void saveTemplateDialog()}
        onApplyStylePreset={() => showToast(t('images.stylePresetApplied'), 'success')}
      />
    </div>
  )
}

function ImageStudioTips() {
  const { t } = useTranslation()
  return (
    <details className="studio-tips">
      <summary><Info className="size-3.5" />{t('images.workspace.generationTips')}<ChevronDown className="size-3 transition-transform" /></summary>
      <div className="studio-tips-list">
        {IMAGE_NOTICE_KEYS.map(key => <p key={key}>{t(key)}</p>)}
      </div>
    </details>
  )
}

function ImageStudioTabs({ activeView }: { activeView: ImageView }) {
  const { t } = useTranslation()
  const tabs = [
    {
      view: 'studio' as const,
      label: t('images.views.studio'),
      to: '/images/studio',
      icon: Wand2,
    },
    {
      view: 'prompts' as const,
      label: t('images.views.prompts'),
      to: '/images/prompts',
      icon: LayoutTemplate,
    },
    {
      view: 'gallery' as const,
      label: t('images.views.gallery'),
      to: '/images/gallery',
      icon: Images,
    },
    {
      view: 'history' as const,
      label: t('images.views.history'),
      to: '/images/history',
      icon: History,
    },
  ]
  return (
    <GlideMenu
      as="nav"
      className="studio-navigation"
      indicatorClassName="rounded-[9px]"
      aria-label={t('images.title')}
    >
      {tabs.map(tab => {
        const Icon = tab.icon
        return (
          <NavLink
            key={tab.view}
            to={tab.to}
            data-glide-item="true"
            aria-current={activeView === tab.view ? 'page' : undefined}
            className="studio-nav-link"
          >
            <Icon className="size-3.5 shrink-0" />
            <span>{tab.label}</span>
          </NavLink>
        )
      })}
    </GlideMenu>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="space-y-1.5">
      <span className="text-xs font-semibold text-muted-foreground">{label}</span>
      {children}
    </label>
  )
}

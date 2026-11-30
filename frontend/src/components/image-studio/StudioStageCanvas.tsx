import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Check,
  ClipboardCopy,
  Copy,
  Download,
  Expand,
  Grid2X2,
  Image as ImageIcon,
  ImagePlus,
  Loader2,
  Maximize2,
  Minimize2,
  Moon,
  Pencil,
  RefreshCcw,
  Save,
  Sparkles,
  Sun,
  Timer,
  Trash2,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { PixelLoader, ShimmerText } from '@/components/ui/beautiful'
import { aspectRatioToCss } from '@/lib/imageStudioModels'
import { assetResolution, formatBytes, formatDuration, imageAssetFormat } from '@/lib/imageStudioMedia'
import { cn } from '@/lib/utils'
import type { ImageAsset, ImageGenerationJob } from '@/types'

export type CanvasBackdrop = 'checker' | 'dark' | 'light'

function useElapsedSeconds(startedAt: string | undefined, active: boolean): number | null {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active, startedAt])
  if (!active || !startedAt) return null
  const start = Date.parse(startedAt)
  if (Number.isNaN(start)) return null
  return Math.max(0, Math.floor((now - start) / 1000))
}

function statusBadgeClass(status: string): string {
  switch (status) {
    case 'succeeded':
      return 'border-transparent bg-emerald-500/14 text-emerald-600 dark:bg-emerald-500/20 dark:text-emerald-300'
    case 'failed':
      return 'border-transparent bg-red-500/14 text-red-600 dark:bg-red-500/20 dark:text-red-300'
    case 'running':
      return 'border-transparent bg-blue-500/14 text-blue-600 dark:bg-blue-500/20 dark:text-blue-300'
    default:
      return 'border-transparent bg-slate-500/14 text-slate-600 dark:bg-slate-500/20 dark:text-slate-300'
  }
}

export function StudioStageCanvas({
  currentJob,
  assets,
  getPreviewURL,
  getThumbnailURL,
  prompt,
  requestedSize,
  requestedModel,
  emptyContent,
  headerExtra,
  onPreview,
  onDownload,
  onCopyImage,
  onCopyPrompt,
  onContinueEdit,
  onFillForm,
  onRerun,
  onSaveTemplate,
  onDelete,
  showEmptyOverride = false,
}: {
  currentJob: ImageGenerationJob | null
  assets: ImageAsset[]
  getPreviewURL: (asset: ImageAsset) => string | undefined
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  prompt: string
  requestedSize?: string
  requestedModel?: string
  emptyContent: ReactNode
  headerExtra?: ReactNode
  onPreview: (asset: ImageAsset) => void
  onDownload: (asset: ImageAsset) => void
  onCopyImage?: (asset: ImageAsset) => Promise<void> | void
  onCopyPrompt: () => void
  onContinueEdit?: (asset: ImageAsset) => void
  onFillForm?: () => void
  onRerun?: () => void
  onSaveTemplate?: (asset: ImageAsset) => void
  onDelete?: (asset: ImageAsset) => void
  showEmptyOverride?: boolean
}) {
  const { t } = useTranslation()
  const [backdrop, setBackdrop] = useState<CanvasBackdrop>('checker')
  const [fitMode, setFitMode] = useState<'contain' | 'actual'>('contain')
  const [selectedIndex, setSelectedIndex] = useState(0)
  const [copiedImage, setCopiedImage] = useState(false)

  useEffect(() => {
    setSelectedIndex(0)
    setFitMode('contain')
  }, [currentJob?.id])

  const activeAsset = assets[selectedIndex] ?? assets[0]
  const activeURL = activeAsset ? getPreviewURL(activeAsset) : undefined
  const busy = Boolean(currentJob && (currentJob.status === 'queued' || currentJob.status === 'running'))
  const failed = currentJob?.status === 'failed'
  const hasResult = Boolean(activeAsset && activeURL && !busy && !showEmptyOverride)
  const stageLabel = currentJob?.status === 'queued' ? t('images.canvasQueued') : t('images.canvasGenerating')
  const elapsedSeconds = useElapsedSeconds(currentJob?.started_at || currentJob?.created_at, busy)

  const handleCopyImage = async () => {
    if (!activeAsset || !onCopyImage) return
    await onCopyImage(activeAsset)
    setCopiedImage(true)
    window.setTimeout(() => setCopiedImage(false), 1800)
  }

  const busyAspect = aspectRatioToCss(requestedSize)

  return (
    <section className="studio-canvas" aria-label={t('images.workspace.canvasTitle')}>
      <div className="studio-canvas-header">
        <div className="flex min-w-0 items-center gap-2.5">
          <h2>
            <ImageIcon className="size-3.5 text-primary/85" />
            {t('images.workspace.canvasTitle')}
          </h2>
          {currentJob && !showEmptyOverride ? (
            <div className="flex items-center gap-1.5">
              <span className="font-mono text-[10.5px] tabular-nums text-muted-foreground">#{currentJob.id}</span>
              <Badge className={cn(statusBadgeClass(currentJob.status), 'text-[10px]')}>
                {t(`images.status.${currentJob.status}`, { defaultValue: currentJob.status })}
              </Badge>
            </div>
          ) : (
            <span className="hidden text-[11px] text-muted-foreground sm:inline">
              {t('images.workspace.canvasReady')}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          {headerExtra}
          {hasResult ? (
            <>
              <div
                className="studio-backdrop-switch"
                role="group"
                aria-label={t('images.workspace.canvasBackdrop')}
              >
                {([
                  { id: 'checker', icon: Grid2X2, label: t('images.workspace.backdrop.checker') },
                  { id: 'dark', icon: Moon, label: t('images.workspace.backdrop.dark') },
                  { id: 'light', icon: Sun, label: t('images.workspace.backdrop.light') },
                ] as const).map(item => {
                  const Icon = item.icon
                  return (
                    <button
                      key={item.id}
                      type="button"
                      aria-pressed={backdrop === item.id}
                      aria-label={item.label}
                      title={item.label}
                      onClick={() => setBackdrop(item.id)}
                    >
                      <Icon className="size-3.5" />
                    </button>
                  )
                })}
              </div>
              <Button
                type="button"
                size="icon-xs"
                variant="outline"
                className="size-7"
                onClick={() => setFitMode(m => (m === 'contain' ? 'actual' : 'contain'))}
                aria-label={fitMode === 'contain' ? t('images.workspace.zoomActual') : t('images.workspace.zoomFit')}
                title={fitMode === 'contain' ? t('images.workspace.zoomActual') : t('images.workspace.zoomFit')}
              >
                {fitMode === 'contain' ? <Maximize2 className="size-3.5" /> : <Minimize2 className="size-3.5" />}
              </Button>
            </>
          ) : null}
        </div>
      </div>

      <div
        className={cn(
          'studio-canvas-body',
          hasResult && `studio-canvas-backdrop-${backdrop}`,
          hasResult && fitMode === 'actual' && 'studio-canvas-actual',
        )}
      >
        {(!currentJob || showEmptyOverride) && emptyContent}

        {currentJob && !showEmptyOverride && busy ? (
          <div className="flex w-full max-w-md flex-col items-center gap-4 py-4 animate-image-studio-fade-in" role="status">
            <div
              className="studio-busy-stage studio-busy-dynamic"
              style={{ aspectRatio: busyAspect }}
            >
              <div className="studio-busy-glow" aria-hidden="true" />
              <div className="absolute inset-y-0 w-1/2 animate-image-studio-shimmer bg-gradient-to-r from-transparent via-primary/12 to-transparent" />
              <div className="studio-busy-loader-shell relative">
                <PixelLoader mode="orbit" size="lg" />
              </div>
              <div className="relative flex flex-col items-center gap-1.5 text-center">
                <ShimmerText className="text-[15px] font-semibold">{stageLabel}</ShimmerText>
                <p className="text-xs tabular-nums text-muted-foreground" aria-live="off">
                  {elapsedSeconds !== null
                    ? t('images.elapsedSeconds', { seconds: elapsedSeconds })
                    : t('images.canvasGeneratingHint')}
                </p>
                <div className="mt-1 h-1.5 w-36 overflow-hidden rounded-full bg-muted">
                  <div className="h-full w-1/2 animate-image-studio-progress rounded-full bg-primary/85" />
                </div>
              </div>
              {(requestedModel || requestedSize) ? (
                <div className="studio-busy-pills relative">
                  {requestedModel ? <span>{requestedModel}</span> : null}
                  {requestedSize && requestedSize !== 'auto' ? (
                    <span>{requestedSize.replace('x', ' × ')}</span>
                  ) : null}
                </div>
              ) : null}
            </div>
            {prompt ? (
              <p className="line-clamp-2 max-w-sm text-center text-xs leading-relaxed text-muted-foreground">
                {prompt}
              </p>
            ) : null}
          </div>
        ) : null}

        {currentJob && !showEmptyOverride && failed && !hasResult ? (
          <div className="flex max-w-sm flex-col items-center gap-4 py-8 text-center animate-image-studio-fade-in" role="alert">
            <div className="flex size-12 items-center justify-center rounded-2xl border border-destructive/20 bg-destructive/8 text-destructive">
              <ImageIcon className="size-5" />
            </div>
            <h3 className="text-base font-semibold">{t('images.canvasFailed')}</h3>
            {currentJob.error_message ? (
              <p className="max-h-40 overflow-auto break-words rounded-xl border border-destructive/20 bg-destructive/5 px-3.5 py-2.5 text-xs leading-relaxed text-destructive/90">
                {currentJob.error_message}
              </p>
            ) : null}
            <div className="flex items-center gap-2">
              {onFillForm ? (
                <Button size="sm" variant="outline" onClick={onFillForm}>
                  <Pencil className="size-3.5" />
                  {t('images.workspace.fillToForm')}
                </Button>
              ) : null}
              {onRerun ? (
                <Button size="sm" onClick={onRerun}>
                  <RefreshCcw className="size-3.5" />
                  {t('images.rerun')}
                </Button>
              ) : null}
            </div>
          </div>
        ) : null}

        {currentJob && !showEmptyOverride && !busy && !failed && !hasResult ? (
          <div className="flex flex-col items-center gap-3 py-8 text-xs text-muted-foreground" role="status">
            {activeAsset ? (
              <>
                <Loader2 className="size-5 animate-spin text-primary" />
                {t('images.workspace.loadingImage')}
              </>
            ) : (
              <>
                <ImageIcon className="size-6 opacity-60" />
                {t('images.noAssets')}
              </>
            )}
          </div>
        ) : null}

        {hasResult && activeAsset ? (
          <div key={activeAsset.id} className="studio-result animate-image-studio-result-in">
            <button
              type="button"
              className={cn(
                'studio-result-image cursor-zoom-in',
                fitMode === 'actual' && 'studio-result-image-actual',
              )}
              onClick={() => onPreview(activeAsset)}
              aria-label={t('images.openPreview')}
            >
              <img src={activeURL} alt={prompt || activeAsset.filename} />
            </button>

            {assets.length > 1 ? (
              <div className="studio-multi-thumbs" role="group" aria-label={t('images.workspace.resultVariants')}>
                {assets.map((item, idx) => {
                  const thumb = getThumbnailURL(item)
                  return (
                    <button
                      key={item.id}
                      type="button"
                      aria-pressed={idx === selectedIndex}
                      onClick={() => setSelectedIndex(idx)}
                    >
                      {thumb ? <img src={thumb} alt="" /> : <ImageIcon className="size-3.5" />}
                    </button>
                  )
                })}
              </div>
            ) : null}

            <TooltipProvider>
              <div className="studio-result-dock">
                <Button size="sm" variant="ghost" onClick={() => onPreview(activeAsset)}>
                  <Expand className="size-3.5" />
                  <span className="hidden sm:inline">{t('images.openPreview')}</span>
                </Button>
                <Button size="sm" onClick={() => onDownload(activeAsset)}>
                  <Download className="size-3.5" />
                  <span>{t('images.download')}</span>
                </Button>
                {onContinueEdit ? (
                  <Button size="sm" variant="secondary" onClick={() => onContinueEdit(activeAsset)}>
                    <ImagePlus className="size-3.5" />
                    <span>{t('images.workspace.continueEdit')}</span>
                  </Button>
                ) : null}
                <span className="studio-dock-divider" aria-hidden="true" />
                {onCopyImage ? (
                  <DockIconButton
                    label={copiedImage ? t('images.workspace.imageCopied') : t('images.workspace.copyImage')}
                    onClick={() => void handleCopyImage()}
                  >
                    {copiedImage ? <Check className="size-3.5 text-emerald-500" /> : <ClipboardCopy className="size-3.5" />}
                  </DockIconButton>
                ) : null}
                <DockIconButton label={t('images.copyPrompt')} onClick={onCopyPrompt}>
                  <Copy className="size-3.5" />
                </DockIconButton>
                {onFillForm ? (
                  <DockIconButton label={t('images.workspace.fillToForm')} onClick={onFillForm}>
                    <Pencil className="size-3.5" />
                  </DockIconButton>
                ) : null}
                {onRerun ? (
                  <DockIconButton label={t('images.rerun')} onClick={onRerun}>
                    <RefreshCcw className="size-3.5" />
                  </DockIconButton>
                ) : null}
                {onSaveTemplate ? (
                  <DockIconButton label={t('images.saveAsTemplate')} onClick={() => onSaveTemplate(activeAsset)}>
                    <Save className="size-3.5" />
                  </DockIconButton>
                ) : null}
                {onDelete ? (
                  <DockIconButton
                    label={t('common.delete')}
                    destructive
                    onClick={() => onDelete(activeAsset)}
                  >
                    <Trash2 className="size-3.5" />
                  </DockIconButton>
                ) : null}
              </div>
            </TooltipProvider>

            {currentJob?.warning ? (
              <p className="max-w-lg rounded-lg border border-amber-500/25 bg-amber-500/10 px-3 py-1.5 text-center text-xs leading-relaxed text-amber-800 dark:text-amber-200">
                {currentJob.warning}
              </p>
            ) : null}
            {prompt ? (
              <button
                type="button"
                onClick={onCopyPrompt}
                title={t('images.copyPrompt')}
                className="studio-result-caption"
              >
                {prompt}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>

      <div className="studio-canvas-footer">
        {activeAsset && !showEmptyOverride ? (
          <>
            <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1 font-mono">
              <span>{assetResolution(activeAsset)}</span>
              <span className="opacity-40">·</span>
              <span>{imageAssetFormat(activeAsset)}</span>
              {activeAsset.bytes > 0 ? (
                <>
                  <span className="opacity-40">·</span>
                  <span>{formatBytes(activeAsset.bytes)}</span>
                </>
              ) : null}
            </span>
            <span className="flex items-center gap-2 font-mono">
              {activeAsset.model ? <span className="hidden sm:inline">{activeAsset.model}</span> : null}
              {currentJob && currentJob.duration_ms > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Timer className="size-3" />
                  {formatDuration(currentJob.duration_ms)}
                </span>
              ) : null}
            </span>
          </>
        ) : (
          <>
            <span className="inline-flex items-center gap-1.5">
              <Sparkles className="size-3 text-primary/80" />
              {t('images.workspace.canvasFooter')}
            </span>
            <span className="font-mono tracking-wider opacity-75">IMAGE STUDIO</span>
          </>
        )}
      </div>
    </section>
  )
}

function DockIconButton({
  label,
  destructive = false,
  onClick,
  children,
}: {
  label: string
  destructive?: boolean
  onClick: () => void
  children: ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          size="icon-sm"
          variant="ghost"
          className={cn(destructive && 'text-muted-foreground hover:text-destructive')}
          onClick={onClick}
          aria-label={label}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Check,
  ChevronLeft,
  ChevronRight,
  ClipboardCopy,
  Copy,
  Download,
  Grid2X2,
  ImagePlus,
  Moon,
  PanelRightClose,
  PanelRightOpen,
  Pencil,
  RefreshCcw,
  RotateCcw,
  Save,
  Sun,
  Trash2,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { PixelLoader } from '@/components/ui/beautiful'
import { assetResolution, formatBytes, imageAssetFormat } from '@/lib/imageStudioMedia'
import { formatBeijingTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { ImageAsset } from '@/types'
import type { CanvasBackdrop } from './StudioStageCanvas'

const MIN_ZOOM = 1
const MAX_ZOOM = 3
const ZOOM_STEP = 0.5

export function EnhancedLightboxDialog({
  asset,
  imageURL,
  prompt,
  open,
  position = -1,
  count = 0,
  onNavigate,
  onClose,
  onDownload,
  onCopyImage,
  onCopyPrompt,
  onContinueEdit,
  onUsePrompt,
  onRerun,
  onSaveTemplate,
  onDelete,
}: {
  asset: ImageAsset | null
  imageURL?: string
  prompt: string
  open: boolean
  position?: number
  count?: number
  onNavigate?: (direction: -1 | 1) => void
  onClose: () => void
  onDownload: (asset: ImageAsset) => void
  onCopyImage?: (asset: ImageAsset) => Promise<void> | void
  onCopyPrompt: (asset: ImageAsset, promptText: string) => void
  onContinueEdit?: (asset: ImageAsset, promptText: string) => void
  onUsePrompt?: (promptText: string) => void
  onRerun?: (asset: ImageAsset) => void
  onSaveTemplate?: (asset: ImageAsset) => void
  onDelete?: (asset: ImageAsset) => void
}) {
  const { t } = useTranslation()
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [backdrop, setBackdrop] = useState<CanvasBackdrop>('dark')
  const [inspectorOpen, setInspectorOpen] = useState(true)
  const [copiedImage, setCopiedImage] = useState(false)
  const dragStateRef = useRef<{ active: boolean; startX: number; startY: number; origX: number; origY: number }>({
    active: false,
    startX: 0,
    startY: 0,
    origX: 0,
    origY: 0,
  })

  useEffect(() => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setCopiedImage(false)
  }, [asset?.id, open])

  const resetZoom = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
  }

  const adjustZoom = (delta: number) => {
    setZoom(prev => {
      const next = Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, Number((prev + delta).toFixed(2))))
      if (next <= 1) setPan({ x: 0, y: 0 })
      return next
    })
  }

  const toggleDoubleZoom = () => {
    if (zoom > 1) {
      resetZoom()
    } else {
      setZoom(2)
    }
  }

  useEffect(() => {
    if (!open) return
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.altKey || event.ctrlKey || event.metaKey) return
      const target = event.target as HTMLElement | null
      if (target?.closest('input, textarea, select, [contenteditable="true"]')) return
      if (event.key === 'ArrowLeft' && onNavigate && position > 0) {
        event.preventDefault()
        onNavigate(-1)
      } else if (event.key === 'ArrowRight' && onNavigate && position >= 0 && position < count - 1) {
        event.preventDefault()
        onNavigate(1)
      } else if (event.key === '+' || event.key === '=') {
        event.preventDefault()
        adjustZoom(ZOOM_STEP)
      } else if (event.key === '-') {
        event.preventDefault()
        adjustZoom(-ZOOM_STEP)
      } else if (event.key === '0') {
        event.preventDefault()
        resetZoom()
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [open, position, count, onNavigate])

  if (!asset) return null

  const effectivePrompt = prompt || asset.revised_prompt || ''
  const canPrev = Boolean(onNavigate && position > 0)
  const canNext = Boolean(onNavigate && position >= 0 && position < count - 1)

  const handleCopyImage = async () => {
    if (!onCopyImage) return
    await onCopyImage(asset)
    setCopiedImage(true)
    window.setTimeout(() => setCopiedImage(false), 1800)
  }

  return (
    <Dialog open={open} onOpenChange={nextOpen => { if (!nextOpen) onClose() }}>
      <DialogContent
        className="studio-asset-dialog !flex !h-[calc(100dvh-1.25rem)] !w-[min(1480px,calc(100vw-1.25rem))] !max-w-none flex-col gap-0 overflow-hidden p-0 sm:p-0"
        showCloseButton={false}
      >
        <DialogHeader className="studio-preview-header">
          <div className="flex items-center justify-between gap-3">
            <div className="min-w-0">
              <DialogTitle className="text-sm">{t('images.previewTitle')}</DialogTitle>
              <DialogDescription className="truncate text-[11px]">{asset.filename || `#${asset.id}`}</DialogDescription>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <div className="studio-backdrop-switch" role="group" aria-label={t('images.workspace.canvasBackdrop')}>
                {([
                  { id: 'dark', icon: Moon, label: t('images.workspace.backdrop.dark') },
                  { id: 'checker', icon: Grid2X2, label: t('images.workspace.backdrop.checker') },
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

              <div className="hidden items-center gap-0.5 rounded-lg border border-border/80 bg-muted/40 p-0.5 sm:flex">
                <Button type="button" size="icon-xs" variant="ghost" disabled={zoom <= MIN_ZOOM} onClick={() => adjustZoom(-ZOOM_STEP)} aria-label={t('images.workspace.zoomOut')}>
                  <ZoomOut className="size-3.5" />
                </Button>
                <button
                  type="button"
                  className="min-w-[42px] px-1 font-mono text-[10.5px] tabular-nums text-foreground/85 hover:text-foreground"
                  onClick={resetZoom}
                  title={t('images.workspace.zoomReset')}
                >
                  {Math.round(zoom * 100)}%
                </button>
                <Button type="button" size="icon-xs" variant="ghost" disabled={zoom >= MAX_ZOOM} onClick={() => adjustZoom(ZOOM_STEP)} aria-label={t('images.workspace.zoomIn')}>
                  <ZoomIn className="size-3.5" />
                </Button>
                {zoom > 1 ? (
                  <Button type="button" size="icon-xs" variant="ghost" onClick={resetZoom} aria-label={t('images.workspace.zoomReset')}>
                    <RotateCcw className="size-3" />
                  </Button>
                ) : null}
              </div>

              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                className="hidden md:inline-flex"
                onClick={() => setInspectorOpen(v => !v)}
                aria-label={t('images.collections.creationDetails')}
                title={t('images.collections.creationDetails')}
              >
                {inspectorOpen ? <PanelRightClose className="size-4" /> : <PanelRightOpen className="size-4" />}
              </Button>
              <Button type="button" size="icon-sm" variant="ghost" onClick={onClose} aria-label={t('common.close')}>
                <X className="size-4" />
              </Button>
            </div>
          </div>
        </DialogHeader>

        <div className={cn('studio-preview-layout', !inspectorOpen && 'studio-preview-layout-wide')}>
          <div
            className={cn(
              'studio-preview-image',
              `studio-lightbox-backdrop-${backdrop}`,
              zoom > 1 ? 'cursor-grab active:cursor-grabbing' : 'cursor-zoom-in',
            )}
            onDoubleClick={toggleDoubleZoom}
            onPointerDown={e => {
              if (zoom <= 1) return
              dragStateRef.current = {
                active: true,
                startX: e.clientX,
                startY: e.clientY,
                origX: pan.x,
                origY: pan.y,
              }
              ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
            }}
            onPointerMove={e => {
              if (!dragStateRef.current.active) return
              setPan({
                x: dragStateRef.current.origX + (e.clientX - dragStateRef.current.startX),
                y: dragStateRef.current.origY + (e.clientY - dragStateRef.current.startY),
              })
            }}
            onPointerUp={() => {
              dragStateRef.current.active = false
            }}
          >
            {canPrev ? (
              <button
                type="button"
                className="studio-lightbox-edge-nav studio-lightbox-edge-prev"
                onClick={e => { e.stopPropagation(); onNavigate?.(-1) }}
                aria-label={t('images.collections.previousImage')}
              >
                <ChevronLeft className="size-5" />
              </button>
            ) : null}

            {imageURL ? (
              <img
                key={imageURL}
                src={imageURL}
                alt={effectivePrompt || asset.filename}
                draggable={false}
                style={{
                  transform: `translate3d(${pan.x}px, ${pan.y}px, 0) scale(${zoom})`,
                }}
              />
            ) : (
              <PixelLoader mode="orbit" size="lg" className="text-white" />
            )}

            {canNext ? (
              <button
                type="button"
                className="studio-lightbox-edge-nav studio-lightbox-edge-next"
                onClick={e => { e.stopPropagation(); onNavigate?.(1) }}
                aria-label={t('images.collections.nextImage')}
              >
                <ChevronRight className="size-5" />
              </button>
            ) : null}
          </div>

          {inspectorOpen ? (
            <aside className="studio-preview-info">
              <h3>{t('images.collections.creationDetails')}</h3>
              <div className="grid grid-cols-2 gap-2">
                <PreviewMeta label={t('images.resolution')} value={assetResolution(asset)} />
                <PreviewMeta label={t('images.format')} value={imageAssetFormat(asset)} />
                <PreviewMeta label={t('images.fileSize')} value={formatBytes(asset.bytes)} />
                <PreviewMeta label={t('images.createdAt')} value={formatBeijingTime(asset.created_at)} />
              </div>
              <div className="mt-2">
                <PreviewMeta label={t('images.model')} value={asset.model || '-'} />
              </div>
              <div className="mt-5 flex items-center justify-between gap-2">
                <h3 className="!mb-0">{t('images.prompt')}</h3>
                <Button
                  size="icon-xs"
                  variant="ghost"
                  onClick={() => onCopyPrompt(asset, effectivePrompt)}
                  disabled={!effectivePrompt.trim()}
                  aria-label={t('images.copyPrompt')}
                  title={t('images.copyPrompt')}
                >
                  <Copy className="size-3" />
                </Button>
              </div>
              <p className="studio-preview-prompt mt-2">
                {effectivePrompt || t('images.collections.noPrompt')}
              </p>
            </aside>
          ) : null}
        </div>

        <div className="studio-preview-footer">
          <div className="studio-preview-navigation">
            {position >= 0 && count > 1 && onNavigate ? (
              <>
                <Button
                  size="icon-sm"
                  variant="outline"
                  onClick={() => onNavigate(-1)}
                  disabled={!canPrev}
                  aria-label={t('images.collections.previousImage')}
                  title={t('images.collections.previousImage')}
                >
                  <ChevronLeft className="size-4" />
                </Button>
                <span aria-live="polite">
                  {position + 1}
                  <span> / {count}</span>
                </span>
                <Button
                  size="icon-sm"
                  variant="outline"
                  onClick={() => onNavigate(1)}
                  disabled={!canNext}
                  aria-label={t('images.collections.nextImage')}
                  title={t('images.collections.nextImage')}
                >
                  <ChevronRight className="size-4" />
                </Button>
              </>
            ) : (
              <span className="font-mono text-[11px] text-muted-foreground">
                {assetResolution(asset)} · {imageAssetFormat(asset)}
              </span>
            )}
          </div>

          <TooltipProvider>
            <div className="flex flex-wrap items-center gap-1.5">
              <Button size="sm" onClick={() => onDownload(asset)}>
                <Download className="size-3.5" />
                {t('images.download')}
              </Button>
              {onContinueEdit ? (
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => {
                    onClose()
                    onContinueEdit(asset, effectivePrompt)
                  }}
                >
                  <ImagePlus className="size-3.5" />
                  {t('images.workspace.continueEdit')}
                </Button>
              ) : null}
              {onCopyImage ? (
                <LightboxIconAction
                  label={copiedImage ? t('images.workspace.imageCopied') : t('images.workspace.copyImage')}
                  onClick={() => void handleCopyImage()}
                >
                  {copiedImage ? <Check className="size-4 text-emerald-500" /> : <ClipboardCopy className="size-4" />}
                </LightboxIconAction>
              ) : null}
              {onUsePrompt && effectivePrompt.trim() ? (
                <LightboxIconAction
                  label={t('images.workspace.fillToForm')}
                  onClick={() => onUsePrompt(effectivePrompt)}
                >
                  <Pencil className="size-4" />
                </LightboxIconAction>
              ) : null}
              {onRerun ? (
                <LightboxIconAction label={t('images.rerun')} onClick={() => onRerun(asset)}>
                  <RefreshCcw className="size-4" />
                </LightboxIconAction>
              ) : null}
              {onSaveTemplate ? (
                <LightboxIconAction label={t('images.saveAsTemplate')} onClick={() => onSaveTemplate(asset)}>
                  <Save className="size-4" />
                </LightboxIconAction>
              ) : null}
              {onDelete ? (
                <LightboxIconAction label={t('common.delete')} variant="destructive" onClick={() => onDelete(asset)}>
                  <Trash2 className="size-4" />
                </LightboxIconAction>
              ) : null}
            </div>
          </TooltipProvider>
        </div>
      </DialogContent>
    </Dialog>
  )
}

function PreviewMeta({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0 rounded-lg border border-border/60 bg-muted/40 px-2.5 py-2">
      <div className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground/80">{label}</div>
      <div className="mt-1 break-words font-mono text-[11.5px] font-medium text-foreground">{value}</div>
    </div>
  )
}

function LightboxIconAction({
  label,
  variant = 'outline',
  onClick,
  children,
}: {
  label: string
  variant?: 'outline' | 'destructive'
  onClick: () => void
  children: ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button type="button" size="icon-sm" variant={variant} onClick={onClick} aria-label={label}>
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

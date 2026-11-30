import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ArrowRight,
  BookmarkPlus,
  Check,
  ClipboardCopy,
  Columns3,
  Copy,
  Download,
  Eye,
  FileText,
  Grid2X2,
  Image as ImageIcon,
  ImagePlus,
  Images,
  Plus,
  RectangleHorizontal,
  RectangleVertical,
  RefreshCcw,
  Search,
  Sparkles,
  Square,
  Trash2,
  X,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { StudioArtwork } from './StudioArtwork'
import {
  StudioCollectionEmpty,
  StudioCollectionPagination,
  StudioCollectionSearch,
} from './StudioCollectionChrome'
import { imageAssetOrientation, type ImageOrientation } from '@/lib/imageStudioCollections'
import { assetResolution, imageAssetFormat, resolveAssetAspectRatio } from '@/lib/imageStudioMedia'
import { formatBeijingTime, formatRelativeTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { ImageAsset } from '@/types'

export type GalleryDisplayMode = 'captioned' | 'pure'

const ORIENTATION_OPTIONS: ReadonlyArray<{
  id: ImageOrientation
  icon?: typeof Square
}> = [
  { id: 'all' },
  { id: 'square', icon: Square },
  { id: 'landscape', icon: RectangleHorizontal },
  { id: 'portrait', icon: RectangleVertical },
]

export function GalleryView({
  assets,
  filteredAssets,
  assetTotal,
  assetPage,
  pageSize,
  loading,
  gallerySearch,
  galleryOrientation,
  galleryModel,
  galleryLayout,
  getThumbnailURL,
  promptForAsset,
  onSearchChange,
  onOrientationChange,
  onModelChange,
  onLayoutChange,
  onResetFilters,
  onRefresh,
  onPageChange,
  onContinueCreating,
  onPreview,
  onDownload,
  onCopyImage,
  onContinueEdit,
  onCopyPrompt,
  onRerun,
  onSaveTemplate,
  onDelete,
}: {
  assets: ImageAsset[]
  filteredAssets: ImageAsset[]
  assetTotal: number
  assetPage: number
  pageSize: number
  loading: boolean
  gallerySearch: string
  galleryOrientation: ImageOrientation
  galleryModel: string
  galleryLayout: 'grid' | 'masonry'
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  promptForAsset: (asset: ImageAsset) => string
  onSearchChange: (value: string) => void
  onOrientationChange: (orientation: ImageOrientation) => void
  onModelChange: (model: string) => void
  onLayoutChange: (layout: 'grid' | 'masonry') => void
  onResetFilters: () => void
  onRefresh: () => void
  onPageChange: (page: number) => void
  onContinueCreating: () => void
  onPreview: (asset: ImageAsset) => void
  onDownload: (asset: ImageAsset) => void
  onCopyImage: (asset: ImageAsset) => Promise<void> | void
  onContinueEdit: (asset: ImageAsset) => void
  onCopyPrompt: (asset: ImageAsset) => Promise<void> | void
  onRerun: (asset: ImageAsset) => void
  onSaveTemplate: (asset: ImageAsset) => void
  onDelete: (asset: ImageAsset) => void
}) {
  const { t } = useTranslation()
  const [displayMode, setDisplayMode] = useState<GalleryDisplayMode>('captioned')

  const orientationCounts = useMemo(() => {
    const counts: Record<ImageOrientation, number> = {
      all: assets.length,
      square: 0,
      landscape: 0,
      portrait: 0,
    }
    for (const asset of assets) {
      const orientation = imageAssetOrientation(asset)
      if (orientation !== 'unknown') counts[orientation] += 1
    }
    return counts
  }, [assets])

  const modelStats = useMemo(() => {
    const map = new Map<string, number>()
    for (const asset of assets) {
      const name = asset.model?.trim()
      if (!name) continue
      map.set(name, (map.get(name) ?? 0) + 1)
    }
    return Array.from(map.entries()).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [assets])

  const filtersActive = Boolean(gallerySearch.trim() || galleryOrientation !== 'all' || galleryModel)

  return (
    <section className="studio-collection studio-gallery-full">
      {/* Single Full-Width Integrated Gallery Command Bar */}
      <div className="studio-prompts-command-bar studio-gallery-command-bar">
        <div className="studio-prompts-command-row">
          <div
            className="studio-prompts-scope studio-gallery-orient-scope"
            role="group"
            aria-label={t('images.collections.orientationFilter')}
          >
            {ORIENTATION_OPTIONS.map(({ id, icon: Icon }) => (
              <button
                key={id}
                type="button"
                aria-pressed={galleryOrientation === id}
                onClick={() => onOrientationChange(id)}
              >
                {Icon ? <Icon className="size-3.5" /> : <Images className="size-3.5" />}
                <span>{t(`images.collections.orientation.${id}`)}</span>
                <small>{orientationCounts[id]}</small>
              </button>
            ))}
          </div>

          <StudioCollectionSearch
            value={gallerySearch}
            onChange={onSearchChange}
            placeholder={t('images.collections.searchGallery')}
          />

          <div className="studio-prompts-command-actions studio-gallery-command-actions">
            <span className="studio-gallery-count-pill" aria-live="polite" title={t('images.collections.pageFilters')}>
              <strong>{filteredAssets.length}</strong>
              {assetTotal > filteredAssets.length ? (
                <span>/ {assetTotal}</span>
              ) : null}
            </span>

            {filtersActive ? (
              <button
                type="button"
                className="studio-gallery-reset-pill"
                onClick={onResetFilters}
                title={t('images.collections.resetFilters')}
              >
                <X className="size-3" />
                <span>{t('images.collections.resetFilters')}</span>
              </button>
            ) : null}

            <div className="studio-layout-switch" role="group" aria-label={t('images.collections.cardDisplayMode')}>
              <button
                type="button"
                aria-pressed={displayMode === 'captioned'}
                aria-label={t('images.collections.captionedMode')}
                title={t('images.collections.captionedMode')}
                onClick={() => setDisplayMode('captioned')}
              >
                <FileText className="size-3.5" />
              </button>
              <button
                type="button"
                aria-pressed={displayMode === 'pure'}
                aria-label={t('images.collections.pureWallMode')}
                title={t('images.collections.pureWallMode')}
                onClick={() => setDisplayMode('pure')}
              >
                <ImageIcon className="size-3.5" />
              </button>
            </div>

            <div className="studio-layout-switch" role="group" aria-label={t('images.collections.galleryLayout')}>
              <button
                type="button"
                aria-pressed={galleryLayout === 'grid'}
                aria-label={t('images.collections.gridView')}
                title={t('images.collections.gridView')}
                onClick={() => onLayoutChange('grid')}
              >
                <Grid2X2 className="size-3.5" />
              </button>
              <button
                type="button"
                aria-pressed={galleryLayout === 'masonry'}
                aria-label={t('images.collections.masonryView')}
                title={t('images.collections.masonryView')}
                onClick={() => onLayoutChange('masonry')}
              >
                <Columns3 className="size-3.5" />
              </button>
            </div>

            <Button
              size="icon-sm"
              variant="outline"
              className="h-9 w-9 shrink-0 rounded-[10px]"
              disabled={loading}
              aria-label={t('images.collections.refreshGallery')}
              title={t('images.collections.refreshGallery')}
              onClick={onRefresh}
            >
              <RefreshCcw className={cn('size-3.5', loading && 'animate-spin')} />
            </Button>

            <Button size="sm" className="studio-prompts-cta" onClick={onContinueCreating}>
              <Plus className="size-3.5" />
              <span>{t('images.collections.continueCreating')}</span>
            </Button>
          </div>
        </div>

        {/* Slim Model Filter Rail — only rendered when >= 2 distinct models exist on this page */}
        {modelStats.length >= 2 ? (
          <div className="studio-prompts-tag-rail" role="group" aria-label={t('images.collections.modelFilter')}>
            <span className="inline-flex items-center gap-1 pr-1 text-[11px] font-medium text-muted-foreground">
              <Sparkles className="size-3 text-primary" />
              {t('images.model')}:
            </span>
            <button
              type="button"
              className="studio-library-tag-chip"
              aria-pressed={!galleryModel}
              onClick={() => onModelChange('')}
            >
              <span>{t('images.collections.allModels')}</span>
              <small>{assets.length}</small>
            </button>
            {modelStats.map(([modelName, count]) => (
              <button
                key={modelName}
                type="button"
                className="studio-library-tag-chip font-mono"
                aria-pressed={galleryModel === modelName}
                onClick={() => onModelChange(galleryModel === modelName ? '' : modelName)}
              >
                <span className="truncate">{modelName}</span>
                <small>{count}</small>
              </button>
            ))}
            <span className="ml-auto hidden text-[10.5px] text-muted-foreground sm:inline">
              {t('images.collections.pageFilters')}
            </span>
          </div>
        ) : null}
      </div>

      {/* Artwork Wall */}
      {loading && assets.length === 0 ? (
        <div className="studio-gallery-grid" data-layout="grid" role="status" aria-label={t('common.loading')}>
          <span className="sr-only">{t('common.loading')}</span>
          {Array.from({ length: 8 }, (_, index) => (
            <div key={index} className="studio-gallery-skeleton" aria-hidden="true">
              <div className="studio-gallery-skeleton-media" />
              <div className="studio-gallery-skeleton-copy">
                <span />
                <span />
              </div>
            </div>
          ))}
        </div>
      ) : filteredAssets.length > 0 ? (
        <TooltipProvider delayDuration={240}>
          <div
            className="studio-gallery-grid"
            data-layout={galleryLayout}
            data-display={displayMode}
          >
            {filteredAssets.map(asset => (
              <GalleryAssetCard
                key={asset.id}
                asset={asset}
                imageURL={getThumbnailURL(asset)}
                prompt={promptForAsset(asset)}
                displayMode={displayMode}
                activeModelFilter={galleryModel}
                onSelectModel={modelName => onModelChange(galleryModel === modelName ? '' : modelName)}
                onPreview={() => onPreview(asset)}
                onDownload={() => onDownload(asset)}
                onCopyImage={() => onCopyImage(asset)}
                onContinueEdit={() => onContinueEdit(asset)}
                onCopyPrompt={() => onCopyPrompt(asset)}
                onRerun={() => onRerun(asset)}
                onSaveTemplate={() => onSaveTemplate(asset)}
                onDelete={() => onDelete(asset)}
              />
            ))}
          </div>
        </TooltipProvider>
      ) : filtersActive ? (
        <StudioCollectionEmpty
          icon={Search}
          title={t('images.collections.noMatches')}
          description={t('images.collections.noPageMatches')}
        >
          <Button size="sm" variant="outline" onClick={onResetFilters}>
            <X className="size-3.5" />
            {t('images.collections.resetFilters')}
          </Button>
        </StudioCollectionEmpty>
      ) : (
        <div className="studio-gallery-empty-showcase">
          <div className="studio-gallery-empty-prints" aria-hidden="true">
            <div className="studio-gallery-empty-print is-left">
              <StudioArtwork scene="architecture" className="size-full" />
            </div>
            <div className="studio-gallery-empty-print is-center">
              <StudioArtwork scene="landscape" className="size-full" />
            </div>
            <div className="studio-gallery-empty-print is-right">
              <StudioArtwork scene="product" className="size-full" />
            </div>
          </div>
          <h3>{t('images.collections.emptyGalleryTitle')}</h3>
          <p>{t('images.collections.emptyGalleryDescription')}</p>
          <Button size="sm" className="studio-prompts-cta mt-4" onClick={onContinueCreating}>
            <Sparkles className="size-3.5" />
            <span>{t('images.collections.startCreating')}</span>
            <ArrowRight className="size-3.5" />
          </Button>
        </div>
      )}

      {assetTotal > pageSize || assetPage > 1 ? (
        <StudioCollectionPagination
          page={assetPage}
          pageSize={pageSize}
          total={assetTotal}
          loading={loading}
          onChange={onPageChange}
        />
      ) : null}
    </section>
  )
}

function GalleryAssetCard({
  asset,
  imageURL,
  prompt,
  displayMode,
  activeModelFilter,
  onSelectModel,
  onPreview,
  onDownload,
  onCopyImage,
  onContinueEdit,
  onCopyPrompt,
  onRerun,
  onSaveTemplate,
  onDelete,
}: {
  asset: ImageAsset
  imageURL?: string
  prompt: string
  displayMode: GalleryDisplayMode
  activeModelFilter: string
  onSelectModel: (model: string) => void
  onPreview: () => void
  onDownload: () => void
  onCopyImage: () => Promise<void> | void
  onContinueEdit: () => void
  onCopyPrompt: () => Promise<void> | void
  onRerun: () => void
  onSaveTemplate: () => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const [failedURL, setFailedURL] = useState<string | undefined>()
  const [copiedImage, setCopiedImage] = useState(false)
  const [copiedPrompt, setCopiedPrompt] = useState(false)
  const orientation = imageAssetOrientation(asset)
  const ratio = resolveAssetAspectRatio(asset)
  const displayPrompt = prompt || asset.revised_prompt || asset.filename

  const handleCopyImage = async () => {
    await onCopyImage()
    setCopiedImage(true)
    window.setTimeout(() => setCopiedImage(false), 1600)
  }

  const handleCopyPrompt = async () => {
    await onCopyPrompt()
    setCopiedPrompt(true)
    window.setTimeout(() => setCopiedPrompt(false), 1600)
  }

  return (
    <article className="studio-gallery-card" data-display={displayMode}>
      <div className="studio-gallery-image-wrap">
        <button
          type="button"
          className="studio-gallery-image"
          style={{ '--studio-image-ratio': ratio } as React.CSSProperties}
          onClick={onPreview}
          aria-label={t('images.openPreview')}
        >
          {!imageURL || imageURL === failedURL ? (
            <span className="flex size-full flex-col items-center justify-center gap-2 text-muted-foreground">
              <ImageIcon className="size-5 opacity-60" />
              <span className="text-[10.5px]">
                {t(imageURL ? 'images.collections.imageUnavailable' : 'images.workspace.loadingImage')}
              </span>
            </span>
          ) : (
            <img
              src={imageURL}
              alt={displayPrompt}
              loading="lazy"
              decoding="async"
              onError={() => setFailedURL(imageURL)}
            />
          )}
        </button>

        {/* Top-left subtle spec badges */}
        <div className="studio-gallery-badges">
          <span className="studio-gallery-pill">{assetResolution(asset)}</span>
          <span className="studio-gallery-pill">{imageAssetFormat(asset)}</span>
        </div>

        {/* Top-right isolated utility & danger actions (revealed on hover) */}
        <div className="studio-gallery-top-actions">
          <HoverIconAction
            label={t('images.rerun')}
            onClick={onRerun}
          >
            <RefreshCcw className="size-3.5" />
          </HoverIconAction>
          <HoverIconAction
            label={t('images.collections.deleteImage')}
            danger
            onClick={onDelete}
          >
            <Trash2 className="size-3.5" />
          </HoverIconAction>
        </div>

        {/* Bottom frosted glass action overlay */}
        <div className="studio-gallery-hover-bar is-stacked">
          {displayMode === 'pure' ? (
            <p className="studio-gallery-hover-prompt line-clamp-1" title={displayPrompt}>
              {displayPrompt}
            </p>
          ) : null}
          <div className="studio-gallery-hover-row">
            <button type="button" className="studio-gallery-hover-btn is-primary" onClick={onPreview}>
              <Eye className="size-3.5" />
              <span>{t('images.collections.quickPreview')}</span>
            </button>
            <div className="flex items-center gap-1">
              <HoverIconAction label={t('images.workspace.continueEdit')} onClick={onContinueEdit}>
                <ImagePlus className="size-3.5" />
              </HoverIconAction>
              <HoverIconAction label={t('images.download')} onClick={onDownload}>
                <Download className="size-3.5" />
              </HoverIconAction>
              <HoverIconAction label={t('images.workspace.copyImage')} onClick={() => void handleCopyImage()}>
                {copiedImage ? <Check className="size-3.5 text-emerald-400" /> : <ClipboardCopy className="size-3.5" />}
              </HoverIconAction>
              <HoverIconAction label={t('images.copyPrompt')} onClick={() => void handleCopyPrompt()}>
                {copiedPrompt ? <Check className="size-3.5 text-emerald-400" /> : <Copy className="size-3.5" />}
              </HoverIconAction>
              <HoverIconAction label={t('images.saveAsTemplate')} onClick={onSaveTemplate}>
                <BookmarkPlus className="size-3.5" />
              </HoverIconAction>
            </div>
          </div>
        </div>
      </div>

      {displayMode === 'captioned' ? (
        <div className="studio-gallery-copy">
          <button type="button" onClick={onPreview} title={displayPrompt}>
            <h3 className="line-clamp-1">{displayPrompt}</h3>
          </button>
          <div className="studio-gallery-model">
            {asset.model ? (
              <button
                type="button"
                className={cn(
                  'studio-gallery-model-chip',
                  activeModelFilter === asset.model && 'is-active',
                )}
                onClick={() => onSelectModel(asset.model)}
                title={t('images.collections.filterByModel', { model: asset.model })}
              >
                {asset.model}
              </button>
            ) : (
              <span className="truncate font-mono text-[10px] text-muted-foreground">#{asset.id}</span>
            )}
            <span className="flex shrink-0 items-center gap-1.5 text-[10px] text-muted-foreground">
              {orientation !== 'unknown' ? (
                <span className="studio-gallery-orient-tag">
                  {t(`images.collections.orientation.${orientation}`)}
                </span>
              ) : null}
              <time dateTime={asset.created_at} title={formatBeijingTime(asset.created_at)}>
                {formatRelativeTime(asset.created_at, { variant: 'compact' })}
              </time>
            </span>
          </div>
        </div>
      ) : null}
    </article>
  )
}

function HoverIconAction({
  label,
  danger,
  onClick,
  children,
}: {
  label: string
  danger?: boolean
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          className={cn('studio-gallery-hover-btn is-icon', danger && 'is-danger')}
          aria-label={label}
          onClick={onClick}
        >
          {children}
        </button>
      </TooltipTrigger>
      <TooltipContent side="top" className="text-[11px]">
        {label}
      </TooltipContent>
    </Tooltip>
  )
}

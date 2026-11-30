import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AlertTriangle,
  ArrowRight,
  ArrowUpRight,
  BookmarkPlus,
  Calendar,
  Check,
  CircleAlert,
  ClipboardCopy,
  Clock3,
  Copy,
  Download,
  Eye,
  Grid2X2,
  History,
  Image as ImageIcon,
  ImagePlus,
  Images,
  LayoutList,
  Loader2,
  PanelRightOpen,
  Pencil,
  Plus,
  RefreshCcw,
  RefreshCw,
  Search,
  Sparkles,
  Square,
  Timer,
  Trash2,
  X,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetBody,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import {
  StudioCollectionEmpty,
  StudioCollectionPagination,
  StudioCollectionSearch,
} from './StudioCollectionChrome'
import { formatDuration } from '@/lib/imageStudioMedia'
import { formatBeijingTime, formatRelativeTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { CreateImageJobPayload, ImageAsset, ImageGenerationJob } from '@/types'

export type HistoryStatusFilter = 'all' | 'queued' | 'running' | 'succeeded' | 'failed'
export type HistoryLayoutMode = 'grid' | 'timeline'

const STATUS_TABS: ReadonlyArray<{
  value: HistoryStatusFilter
  dotClass?: string
}> = [
  { value: 'all' },
  { value: 'succeeded', dotClass: 'bg-emerald-500' },
  { value: 'running', dotClass: 'bg-primary animate-pulse' },
  { value: 'queued', dotClass: 'bg-slate-400' },
  { value: 'failed', dotClass: 'bg-destructive' },
]

function parseJobParams(job?: ImageGenerationJob | null): Partial<CreateImageJobPayload> {
  if (!job?.params_json) return {}
  try {
    return JSON.parse(job.params_json) as Partial<CreateImageJobPayload>
  } catch {
    return {}
  }
}

function isJobBusy(job: ImageGenerationJob): boolean {
  return job.status === 'queued' || job.status === 'running'
}

function resolveJobModel(job: ImageGenerationJob): string {
  const params = parseJobParams(job)
  return params.model?.trim() || job.assets?.[0]?.model?.trim() || ''
}

function resolveJobSize(job: ImageGenerationJob): string {
  const params = parseJobParams(job)
  return params.size || job.assets?.[0]?.requested_size || job.assets?.[0]?.actual_size || 'Auto'
}

function formatClockShort(iso: string): string {
  const full = formatBeijingTime(iso)
  const timePart = full.split(' ')[1]
  if (!timePart) return '—'
  return timePart.slice(0, 5)
}

function formatClockFull(iso: string): string {
  return formatBeijingTime(iso).split(' ')[1] || '—'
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

function statusDotClass(status: string): string {
  switch (status) {
    case 'succeeded':
      return 'bg-emerald-400'
    case 'failed':
      return 'bg-red-400'
    case 'running':
      return 'bg-sky-400 animate-pulse'
    default:
      return 'bg-slate-400'
  }
}

export function HistoryView({
  jobs,
  filteredJobs,
  historyGroups,
  historyTotal,
  historyPage,
  pageSize,
  loading,
  historySearch,
  statusFilter,
  historyModel,
  getThumbnailURL,
  onSearchChange,
  onStatusFilterChange,
  onModelChange,
  onResetFilters,
  onRefresh,
  onPageChange,
  onStartCreating,
  onSelectJob,
  onPreviewAsset,
  onDownloadAsset,
  onCopyImage,
  onContinueEdit,
  onCopyPrompt,
  onFillForm,
  onRerun,
  onSaveTemplate,
  onDeleteJob,
  onDeleteAsset,
}: {
  jobs: ImageGenerationJob[]
  filteredJobs: ImageGenerationJob[]
  historyGroups: Array<[string, ImageGenerationJob[]]>
  historyTotal: number
  historyPage: number
  pageSize: number
  loading: boolean
  historySearch: string
  statusFilter: HistoryStatusFilter
  historyModel: string
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  onSearchChange: (value: string) => void
  onStatusFilterChange: (status: HistoryStatusFilter) => void
  onModelChange: (model: string) => void
  onResetFilters: () => void
  onRefresh: () => void
  onPageChange: (page: number) => void
  onStartCreating: () => void
  onSelectJob: (job: ImageGenerationJob) => void
  onPreviewAsset: (asset: ImageAsset) => void
  onDownloadAsset: (asset: ImageAsset) => void
  onCopyImage: (asset: ImageAsset) => Promise<void> | void
  onContinueEdit: (asset: ImageAsset, prompt: string) => void
  onCopyPrompt: (prompt: string) => Promise<void> | void
  onFillForm: (job: ImageGenerationJob) => void
  onRerun: (job: ImageGenerationJob) => void
  onSaveTemplate: (asset: ImageAsset) => void
  onDeleteJob: (job: ImageGenerationJob) => void
  onDeleteAsset: (asset: ImageAsset) => void
}) {
  const { t } = useTranslation()
  const [layoutMode, setLayoutMode] = useState<HistoryLayoutMode>('grid')
  const [inspectedJobId, setInspectedJobId] = useState<number | null>(null)

  const statusCounts = useMemo(() => {
    const counts: Record<HistoryStatusFilter, number> = {
      all: jobs.length,
      succeeded: 0,
      running: 0,
      queued: 0,
      failed: 0,
    }
    for (const job of jobs) {
      if (job.status === 'succeeded' || job.status === 'running' || job.status === 'queued' || job.status === 'failed') {
        counts[job.status] += 1
      }
    }
    return counts
  }, [jobs])

  const modelStats = useMemo(() => {
    const map = new Map<string, number>()
    for (const job of jobs) {
      const name = resolveJobModel(job)
      if (!name) continue
      map.set(name, (map.get(name) ?? 0) + 1)
    }
    return Array.from(map.entries()).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [jobs])

  const inspectedJob = useMemo(
    () => (inspectedJobId == null ? null : jobs.find(job => job.id === inspectedJobId) ?? null),
    [inspectedJobId, jobs],
  )

  const filtersActive = Boolean(historySearch.trim() || statusFilter !== 'all' || historyModel)

  const handleToggleModel = (modelName: string) => {
    onModelChange(historyModel === modelName ? '' : modelName)
  }

  return (
    <section className="studio-collection studio-history-full">
      {/* Integrated Full-Width History Command Bar */}
      <div className="studio-prompts-command-bar studio-history-command-bar">
        <div className="studio-prompts-command-row">
          <div
            className="studio-prompts-scope studio-history-status-scope"
            role="group"
            aria-label={t('images.collections.statusFilter')}
          >
            {STATUS_TABS.map(({ value, dotClass }) => {
              const count = statusCounts[value]
              const active = statusFilter === value
              return (
                <button
                  key={value}
                  type="button"
                  aria-pressed={active}
                  data-empty={value !== 'all' && count === 0 && !active ? 'true' : undefined}
                  onClick={() => onStatusFilterChange(value)}
                >
                  {dotClass ? <span className={cn('size-1.5 rounded-full', dotClass)} aria-hidden="true" /> : <History className="size-3.5" />}
                  <span>{value === 'all' ? t('common.all') : t(`images.status.${value}`)}</span>
                  <small>{count}</small>
                </button>
              )
            })}
          </div>

          <StudioCollectionSearch
            value={historySearch}
            onChange={onSearchChange}
            placeholder={t('images.collections.searchHistory')}
          />

          <div className="studio-prompts-command-actions studio-history-command-actions">
            {filtersActive || historyTotal > filteredJobs.length ? (
              <span className="studio-gallery-count-pill" aria-live="polite" title={t('images.collections.pageOverview')}>
                <strong>{filteredJobs.length}</strong>
                {historyTotal > filteredJobs.length ? <span>/ {historyTotal}</span> : null}
              </span>
            ) : null}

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

            <div className="studio-layout-switch" role="group" aria-label={t('images.collections.viewMode')}>
              <button
                type="button"
                aria-pressed={layoutMode === 'grid'}
                aria-label={t('images.collections.historyGridView')}
                title={t('images.collections.historyGridView')}
                onClick={() => setLayoutMode('grid')}
              >
                <Grid2X2 className="size-3.5" />
              </button>
              <button
                type="button"
                aria-pressed={layoutMode === 'timeline'}
                aria-label={t('images.collections.historyTimelineView')}
                title={t('images.collections.historyTimelineView')}
                onClick={() => setLayoutMode('timeline')}
              >
                <LayoutList className="size-3.5" />
              </button>
            </div>

            <Button
              size="icon-sm"
              variant="outline"
              className="h-9 w-9 shrink-0 rounded-[10px]"
              disabled={loading}
              aria-label={t('images.collections.refreshHistory')}
              title={t('images.collections.refreshHistory')}
              onClick={onRefresh}
            >
              <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
            </Button>

            <Button size="sm" className="studio-prompts-cta" onClick={onStartCreating}>
              <Plus className="size-3.5" />
              <span>{t('images.collections.continueCreating')}</span>
            </Button>
          </div>
        </div>

        {/* Slim Model Filter Rail — mirrors GalleryView when >= 2 models exist on this page */}
        {modelStats.length >= 2 || historyModel ? (
          <div className="studio-prompts-tag-rail" role="group" aria-label={t('images.collections.modelFilter')}>
            <span className="inline-flex items-center gap-1 pr-1 text-[11px] font-medium text-muted-foreground">
              <Sparkles className="size-3 text-primary" />
              {t('images.model')}:
            </span>
            <button
              type="button"
              className="studio-library-tag-chip"
              aria-pressed={!historyModel}
              onClick={() => onModelChange('')}
            >
              <span>{t('images.collections.allModels')}</span>
              <small>{jobs.length}</small>
            </button>
            {modelStats.map(([modelName, count]) => (
              <button
                key={modelName}
                type="button"
                className="studio-library-tag-chip font-mono"
                aria-pressed={historyModel === modelName}
                onClick={() => handleToggleModel(modelName)}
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

      {/* History Content */}
      {loading && jobs.length === 0 ? (
        <div
          className={layoutMode === 'grid' ? 'studio-history-grid' : 'studio-history-skeleton-list'}
          role="status"
          aria-label={t('common.loading')}
        >
          <span className="sr-only">{t('common.loading')}</span>
          {Array.from({ length: layoutMode === 'grid' ? 6 : 4 }, (_, index) =>
            layoutMode === 'grid' ? (
              <div key={index} className="studio-history-skeleton-card" aria-hidden="true">
                <div className="studio-history-skeleton-stage" />
                <div className="studio-history-skeleton-copy">
                  <span />
                  <span />
                  <span />
                </div>
              </div>
            ) : (
              <div key={index} className="studio-history-skeleton-row" aria-hidden="true">
                <div className="studio-history-skeleton-thumb" />
                <div className="studio-history-skeleton-lines">
                  <span />
                  <span />
                  <span />
                </div>
              </div>
            ),
          )}
        </div>
      ) : filteredJobs.length > 0 ? (
        <TooltipProvider delayDuration={240}>
          <div className="studio-history-groups" data-layout={layoutMode}>
            {historyGroups.map(([day, dayJobs]) => {
              const succeededCount = dayJobs.filter(job => job.status === 'succeeded').length
              const activeCount = dayJobs.filter(job => isJobBusy(job)).length
              const failedCount = dayJobs.filter(job => job.status === 'failed').length
              return (
                <section key={day} aria-label={day}>
                  <h3 className="studio-history-date">
                    <span className="studio-history-date-pill">
                      <Calendar className="size-3 text-muted-foreground" aria-hidden="true" />
                      <span>{day}</span>
                    </span>
                    <span className="studio-history-date-count">
                      {t('images.collections.dayJobs', { count: dayJobs.length })}
                    </span>
                    {succeededCount > 0 ? (
                      <span className="studio-history-date-stat is-success">
                        <i aria-hidden="true" />
                        {t('images.collections.completedJobs')} {succeededCount}
                      </span>
                    ) : null}
                    {activeCount > 0 ? (
                      <span className="studio-history-date-stat is-active">
                        <i aria-hidden="true" />
                        {t('images.collections.activeJobs')} {activeCount}
                      </span>
                    ) : null}
                    {failedCount > 0 ? (
                      <span className="studio-history-date-stat is-error">
                        <i aria-hidden="true" />
                        {t('images.collections.failedJobs')} {failedCount}
                      </span>
                    ) : null}
                  </h3>
                  <div className={layoutMode === 'grid' ? 'studio-history-grid' : 'studio-history-list'}>
                    {dayJobs.map(job =>
                      layoutMode === 'grid' ? (
                        <HistoryGridCard
                          key={job.id}
                          job={job}
                          activeModelFilter={historyModel}
                          getThumbnailURL={getThumbnailURL}
                          onSelectModel={handleToggleModel}
                          onSelect={() => onSelectJob(job)}
                          onInspect={() => setInspectedJobId(job.id)}
                          onPreview={onPreviewAsset}
                          onDownload={onDownloadAsset}
                          onCopyImage={onCopyImage}
                          onContinueEdit={asset => onContinueEdit(asset, job.prompt)}
                          onCopyPrompt={() => onCopyPrompt(job.prompt)}
                          onFillForm={() => onFillForm(job)}
                          onRerun={() => onRerun(job)}
                          onSaveTemplate={onSaveTemplate}
                          onDeleteJob={() => onDeleteJob(job)}
                        />
                      ) : (
                        <HistoryTimelineRow
                          key={job.id}
                          job={job}
                          activeModelFilter={historyModel}
                          getThumbnailURL={getThumbnailURL}
                          onSelectModel={handleToggleModel}
                          onSelect={() => onSelectJob(job)}
                          onInspect={() => setInspectedJobId(job.id)}
                          onPreview={onPreviewAsset}
                          onDownload={onDownloadAsset}
                          onContinueEdit={asset => onContinueEdit(asset, job.prompt)}
                          onCopyPrompt={() => onCopyPrompt(job.prompt)}
                          onFillForm={() => onFillForm(job)}
                          onRerun={() => onRerun(job)}
                          onDeleteJob={() => onDeleteJob(job)}
                        />
                      ),
                    )}
                  </div>
                </section>
              )
            })}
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
        <div className="studio-history-empty-showcase">
          <div className="studio-history-empty-badge" aria-hidden="true">
            <History className="size-6" strokeWidth={1.6} />
          </div>
          <h3>{t('images.collections.emptyHistoryTitle')}</h3>
          <p>{t('images.collections.emptyHistoryDescription')}</p>
          <Button size="sm" className="studio-prompts-cta mt-4" onClick={onStartCreating}>
            <Sparkles className="size-3.5" />
            <span>{t('images.collections.startCreating')}</span>
            <ArrowRight className="size-3.5" />
          </Button>
        </div>
      )}

      {historyTotal > pageSize || historyPage > 1 ? (
        <StudioCollectionPagination
          page={historyPage}
          pageSize={pageSize}
          total={historyTotal}
          loading={loading}
          onChange={onPageChange}
        />
      ) : null}

      <HistoryDetailSheet
        job={inspectedJob}
        open={inspectedJob !== null}
        getThumbnailURL={getThumbnailURL}
        onOpenChange={open => {
          if (!open) setInspectedJobId(null)
        }}
        onSelect={job => {
          setInspectedJobId(null)
          onSelectJob(job)
        }}
        onPreview={onPreviewAsset}
        onDownload={onDownloadAsset}
        onCopyImage={onCopyImage}
        onContinueEdit={(asset, prompt) => {
          setInspectedJobId(null)
          onContinueEdit(asset, prompt)
        }}
        onCopyPrompt={onCopyPrompt}
        onFillForm={job => {
          setInspectedJobId(null)
          onFillForm(job)
        }}
        onRerun={job => {
          setInspectedJobId(null)
          onRerun(job)
        }}
        onSaveTemplate={onSaveTemplate}
        onDeleteJob={job => {
          onDeleteJob(job)
        }}
        onDeleteAsset={onDeleteAsset}
      />
    </section>
  )
}

function HistoryGridCard({
  job,
  activeModelFilter,
  getThumbnailURL,
  onSelectModel,
  onSelect,
  onInspect,
  onPreview,
  onDownload,
  onCopyImage,
  onContinueEdit,
  onCopyPrompt,
  onFillForm,
  onRerun,
  onSaveTemplate,
  onDeleteJob,
}: {
  job: ImageGenerationJob
  activeModelFilter: string
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  onSelectModel: (model: string) => void
  onSelect: () => void
  onInspect: () => void
  onPreview: (asset: ImageAsset) => void
  onDownload: (asset: ImageAsset) => void
  onCopyImage: (asset: ImageAsset) => Promise<void> | void
  onContinueEdit: (asset: ImageAsset) => void
  onCopyPrompt: () => Promise<void> | void
  onFillForm: () => void
  onRerun: () => void
  onSaveTemplate: (asset: ImageAsset) => void
  onDeleteJob: () => void
}) {
  const { t } = useTranslation()
  const [copiedPrompt, setCopiedPrompt] = useState(false)
  const [copiedImage, setCopiedImage] = useState(false)
  const [failedURLs, setFailedURLs] = useState<Record<number, boolean>>({})

  const assets = job.assets ?? []
  const primaryAsset = assets[0]
  const secondAsset = assets[1]
  const primaryURL = primaryAsset ? getThumbnailURL(primaryAsset) : undefined
  const secondURL = secondAsset ? getThumbnailURL(secondAsset) : undefined
  const busy = isJobBusy(job)
  const modelName = resolveJobModel(job)
  const sizeLabel = resolveJobSize(job)
  const clockTime = formatClockShort(job.created_at)

  const handleCopyPrompt = async () => {
    await onCopyPrompt()
    setCopiedPrompt(true)
    window.setTimeout(() => setCopiedPrompt(false), 1600)
  }

  const handleCopyImage = async () => {
    if (!primaryAsset) return
    await onCopyImage(primaryAsset)
    setCopiedImage(true)
    window.setTimeout(() => setCopiedImage(false), 1600)
  }

  const hasValidPrimary = Boolean(primaryAsset && primaryURL && !failedURLs[primaryAsset.id])
  const hasMultiPreview = Boolean(assets.length >= 2 && secondAsset && secondURL && !failedURLs[secondAsset.id] && hasValidPrimary)

  return (
    <article className="studio-history-card" data-status={job.status} data-layout="grid">
      {/* Visual Artwork / Status Stage */}
      <div className="studio-history-stage" data-status={job.status}>
        {hasMultiPreview && primaryAsset && secondAsset && primaryURL && secondURL ? (
          <div className="studio-history-stage-mosaic">
            <button
              type="button"
              className="studio-history-stage-tile"
              onClick={() => onPreview(primaryAsset)}
              aria-label={t('images.openPreview')}
            >
              <img
                src={primaryURL}
                alt={job.prompt || primaryAsset.filename}
                loading="lazy"
                decoding="async"
                onError={() => setFailedURLs(prev => ({ ...prev, [primaryAsset.id]: true }))}
              />
            </button>
            <button
              type="button"
              className="studio-history-stage-tile"
              onClick={() => onPreview(secondAsset)}
              aria-label={t('images.openPreview')}
            >
              <img
                src={secondURL}
                alt={job.prompt || secondAsset.filename}
                loading="lazy"
                decoding="async"
                onError={() => setFailedURLs(prev => ({ ...prev, [secondAsset.id]: true }))}
              />
            </button>
          </div>
        ) : hasValidPrimary && primaryAsset && primaryURL ? (
          <button
            type="button"
            className="studio-history-stage-media"
            onClick={() => onPreview(primaryAsset)}
            aria-label={t('images.openPreview')}
          >
            <img
              src={primaryURL}
              alt={job.prompt || primaryAsset.filename}
              loading="lazy"
              decoding="async"
              onError={() => setFailedURLs(prev => ({ ...prev, [primaryAsset.id]: true }))}
            />
          </button>
        ) : (
          <button
            type="button"
            className={cn(
              'studio-history-stage-state',
              job.status === 'running' && 'is-running',
              job.status === 'queued' && 'is-queued',
              job.status === 'failed' && 'is-failed',
            )}
            onClick={job.status === 'failed' ? onInspect : onSelect}
            aria-label={t('images.selectJob')}
          >
            {job.status === 'running' ? (
              <>
                <span className="studio-history-stage-icon is-running">
                  <Loader2 className="size-5 animate-spin text-primary" />
                </span>
                <span className="studio-history-stage-label">{t('images.status.running')}</span>
              </>
            ) : job.status === 'queued' ? (
              <>
                <span className="studio-history-stage-icon">
                  <Clock3 className="size-5 text-muted-foreground" />
                </span>
                <span className="studio-history-stage-label">{t('images.status.queued')}</span>
              </>
            ) : job.status === 'failed' ? (
              <>
                <span className="studio-history-stage-icon is-failed">
                  <CircleAlert className="size-5 text-destructive" />
                </span>
                <p className="studio-history-stage-error line-clamp-3">
                  {job.error_message || t('images.status.failed')}
                </p>
              </>
            ) : (
              <>
                <span className="studio-history-stage-icon">
                  <ImageIcon className="size-5 opacity-55" />
                </span>
                <span className="studio-history-stage-label">
                  {job.status === 'succeeded' && assets.length === 0
                    ? t('images.assetDeletedInHistory')
                    : t('images.collections.imageUnavailable')}
                </span>
              </>
            )}
          </button>
        )}

        {/* Top-Left Minimal Frosted Identity & Status Badge */}
        <div className="studio-history-stage-badges">
          <span className={cn('studio-history-glass-pill', job.status !== 'succeeded' && `is-${job.status}`)}>
            <span className={cn('size-1.5 rounded-full', statusDotClass(job.status))} aria-hidden="true" />
            <span>#{job.id}</span>
            {job.status !== 'succeeded' ? (
              <span className="studio-history-glass-status">
                {t(`images.status.${job.status}`, { defaultValue: job.status })}
              </span>
            ) : null}
          </span>
        </div>

        {/* Top-Right Multi-Output Count Badge */}
        {assets.length > 1 ? (
          <div className="studio-history-stage-count">
            <Images className="size-3" />
            <span>{assets.length}</span>
          </div>
        ) : null}

        {/* Bottom Frosted Glass Hover Bar (Image-Centric Actions) */}
        {primaryAsset ? (
          <div className="studio-history-hover-bar">
            <button
              type="button"
              className="studio-gallery-hover-btn is-primary"
              onClick={() => onPreview(primaryAsset)}
            >
              <Eye className="size-3.5" />
              <span>{t('images.collections.quickPreview')}</span>
            </button>
            <div className="flex items-center gap-1">
              <StageHoverAction label={t('images.workspace.continueEdit')} onClick={() => onContinueEdit(primaryAsset)}>
                <ImagePlus className="size-3.5" />
              </StageHoverAction>
              <StageHoverAction label={t('images.download')} onClick={() => onDownload(primaryAsset)}>
                <Download className="size-3.5" />
              </StageHoverAction>
              <StageHoverAction label={t('images.workspace.copyImage')} onClick={() => void handleCopyImage()}>
                {copiedImage ? <Check className="size-3.5 text-emerald-400" /> : <ClipboardCopy className="size-3.5" />}
              </StageHoverAction>
              <StageHoverAction label={t('images.saveAsTemplate')} onClick={() => onSaveTemplate(primaryAsset)}>
                <BookmarkPlus className="size-3.5" />
              </StageHoverAction>
            </div>
          </div>
        ) : null}
      </div>

      {/* Clean Content Body */}
      <div className="studio-history-card-content">
        <button
          type="button"
          className="studio-history-prompt line-clamp-2"
          title={job.prompt || undefined}
          onClick={onInspect}
        >
          {job.prompt || '—'}
        </button>

        <div className="studio-history-meta-row">
          {modelName ? (
            <button
              type="button"
              className={cn(
                'studio-gallery-model-chip',
                activeModelFilter === modelName && 'is-active',
              )}
              onClick={() => onSelectModel(modelName)}
              title={t('images.collections.filterByModel', { model: modelName })}
            >
              {modelName}
            </button>
          ) : (
            <span className="font-mono text-[10px] text-muted-foreground">—</span>
          )}
          <time
            className="studio-history-time"
            dateTime={job.created_at}
            title={formatBeijingTime(job.created_at)}
          >
            {clockTime} · {formatRelativeTime(job.created_at, { variant: 'compact' })}
          </time>
        </div>

        <div className="studio-history-spec-row">
          <span>
            <Square className="size-2.5" />
            {sizeLabel}
          </span>
          <i aria-hidden="true" />
          <span>
            <Timer className="size-2.5" />
            {busy ? t('images.waiting') : formatDuration(job.duration_ms)}
          </span>
          {assets.length > 1 ? (
            <>
              <i aria-hidden="true" />
              <span>
                <Images className="size-2.5" />
                {t('images.imageCount', { count: assets.length })}
              </span>
            </>
          ) : null}
        </div>

        {job.warning ? (
          <div className="studio-history-warning is-compact">
            <AlertTriangle className="mt-0.5 size-3 shrink-0" />
            <span className="line-clamp-1">{job.warning}</span>
          </div>
        ) : null}
      </div>

      {/* Streamlined Task-Centric Action Footer */}
      <div className="studio-history-footer">
        <div className="flex items-center gap-1">
          <Button size="xs" variant="secondary" className="h-7 rounded-lg px-2.5 text-[11.5px]" onClick={onSelect}>
            <span>{t('images.collections.viewInStudio')}</span>
            <ArrowUpRight className="size-3" />
          </Button>
          <button
            type="button"
            className="studio-history-details-toggle"
            onClick={onInspect}
          >
            <PanelRightOpen className="size-3" />
            <span>{t('images.collections.detailsShort')}</span>
          </button>
        </div>

        <div className="studio-history-icon-actions">
          <HistoryActionIcon label={t('images.workspace.fillToForm')} onClick={onFillForm}>
            <Pencil className="size-3.5" />
          </HistoryActionIcon>
          <HistoryActionIcon label={t('images.copyPrompt')} onClick={() => void handleCopyPrompt()}>
            {copiedPrompt ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
          </HistoryActionIcon>
          <HistoryActionIcon label={t('images.rerun')} onClick={onRerun}>
            <RefreshCcw className="size-3.5" />
          </HistoryActionIcon>
          {!busy ? (
            <>
              <span className="studio-history-action-sep" aria-hidden="true" />
              <HistoryActionIcon label={t('images.deleteJob')} danger onClick={onDeleteJob}>
                <Trash2 className="size-3.5" />
              </HistoryActionIcon>
            </>
          ) : null}
        </div>
      </div>
    </article>
  )
}

function HistoryTimelineRow({
  job,
  activeModelFilter,
  getThumbnailURL,
  onSelectModel,
  onSelect,
  onInspect,
  onPreview,
  onDownload,
  onContinueEdit,
  onCopyPrompt,
  onFillForm,
  onRerun,
  onDeleteJob,
}: {
  job: ImageGenerationJob
  activeModelFilter: string
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  onSelectModel: (model: string) => void
  onSelect: () => void
  onInspect: () => void
  onPreview: (asset: ImageAsset) => void
  onDownload: (asset: ImageAsset) => void
  onContinueEdit: (asset: ImageAsset) => void
  onCopyPrompt: () => Promise<void> | void
  onFillForm: () => void
  onRerun: () => void
  onDeleteJob: () => void
}) {
  const { t } = useTranslation()
  const [copiedPrompt, setCopiedPrompt] = useState(false)
  const [failedURLs, setFailedURLs] = useState<Record<number, boolean>>({})

  const assets = job.assets ?? []
  const primaryAsset = assets[0]
  const primaryURL = primaryAsset ? getThumbnailURL(primaryAsset) : undefined
  const busy = isJobBusy(job)
  const modelName = resolveJobModel(job)
  const sizeLabel = resolveJobSize(job)

  const handleCopyPrompt = async () => {
    await onCopyPrompt()
    setCopiedPrompt(true)
    window.setTimeout(() => setCopiedPrompt(false), 1600)
  }

  return (
    <article className="studio-history-timeline-row" data-status={job.status} data-layout="timeline">
      <button
        type="button"
        className="studio-history-timeline-thumb"
        onClick={() => (primaryAsset ? onPreview(primaryAsset) : onInspect())}
        aria-label={t(primaryAsset ? 'images.openPreview' : 'images.selectJob')}
      >
        {primaryAsset && primaryURL && !failedURLs[primaryAsset.id] ? (
          <img
            src={primaryURL}
            alt={job.prompt || primaryAsset.filename}
            loading="lazy"
            decoding="async"
            onError={() => setFailedURLs(prev => ({ ...prev, [primaryAsset.id]: true }))}
          />
        ) : busy ? (
          <Loader2 className="size-4 animate-spin text-primary" />
        ) : job.status === 'failed' ? (
          <CircleAlert className="size-4 text-destructive/85" />
        ) : (
          <ImageIcon className="size-4 opacity-55" />
        )}
        {assets.length > 1 ? (
          <span className="studio-history-thumb-count">+{assets.length - 1}</span>
        ) : null}
      </button>

      <div className="studio-history-timeline-main">
        <div className="studio-history-timeline-meta">
          <span className="studio-history-id">#{job.id}</span>
          <Badge className={cn(statusBadgeClass(job.status), 'text-[10px]')}>
            {t(`images.status.${job.status}`, { defaultValue: job.status })}
          </Badge>
          {modelName ? (
            <button
              type="button"
              className={cn(
                'studio-gallery-model-chip',
                activeModelFilter === modelName && 'is-active',
              )}
              onClick={() => onSelectModel(modelName)}
              title={t('images.collections.filterByModel', { model: modelName })}
            >
              {modelName}
            </button>
          ) : null}
          <span className="studio-history-timeline-specs">
            <span>{sizeLabel}</span>
            <i aria-hidden="true" />
            <span>{busy ? t('images.waiting') : formatDuration(job.duration_ms)}</span>
            {assets.length > 1 ? (
              <>
                <i aria-hidden="true" />
                <span>{t('images.imageCount', { count: assets.length })}</span>
              </>
            ) : null}
          </span>
        </div>

        <button
          type="button"
          className="studio-history-prompt is-timeline line-clamp-2"
          title={job.prompt || undefined}
          onClick={onInspect}
        >
          {job.prompt || '—'}
        </button>

        {job.error_message ? (
          <div className="studio-history-error is-compact">
            <CircleAlert className="mt-0.5 size-3 shrink-0" />
            <span className="line-clamp-1">{job.error_message}</span>
          </div>
        ) : null}

        {job.warning ? (
          <div className="studio-history-warning is-compact">
            <AlertTriangle className="mt-0.5 size-3 shrink-0" />
            <span className="line-clamp-1">{job.warning}</span>
          </div>
        ) : null}
      </div>

      <div className="studio-history-timeline-side">
        <time
          className="studio-history-time"
          dateTime={job.created_at}
          title={formatBeijingTime(job.created_at)}
        >
          {formatClockFull(job.created_at)} · {formatRelativeTime(job.created_at, { variant: 'compact' })}
        </time>

        <div className="studio-history-timeline-actions">
          <Button size="xs" variant="secondary" className="h-7 rounded-lg px-2.5 text-[11.5px]" onClick={onSelect}>
            <span>{t('images.collections.viewInStudio')}</span>
            <ArrowUpRight className="size-3" />
          </Button>
          <button
            type="button"
            className="studio-history-details-toggle"
            onClick={onInspect}
          >
            <PanelRightOpen className="size-3" />
            <span>{t('images.collections.detailsShort')}</span>
          </button>

          <span className="studio-history-action-sep" aria-hidden="true" />

          <div className="studio-history-icon-actions">
            <HistoryActionIcon label={t('images.workspace.fillToForm')} onClick={onFillForm}>
              <Pencil className="size-3.5" />
            </HistoryActionIcon>
            {primaryAsset ? (
              <>
                <HistoryActionIcon label={t('images.workspace.continueEdit')} onClick={() => onContinueEdit(primaryAsset)}>
                  <ImagePlus className="size-3.5" />
                </HistoryActionIcon>
                <HistoryActionIcon label={t('images.download')} onClick={() => onDownload(primaryAsset)}>
                  <Download className="size-3.5" />
                </HistoryActionIcon>
              </>
            ) : null}
            <HistoryActionIcon label={t('images.copyPrompt')} onClick={() => void handleCopyPrompt()}>
              {copiedPrompt ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
            </HistoryActionIcon>
            <HistoryActionIcon label={t('images.rerun')} onClick={onRerun}>
              <RefreshCcw className="size-3.5" />
            </HistoryActionIcon>
            {!busy ? (
              <HistoryActionIcon label={t('images.deleteJob')} danger onClick={onDeleteJob}>
                <Trash2 className="size-3.5" />
              </HistoryActionIcon>
            ) : null}
          </div>
        </div>
      </div>
    </article>
  )
}

function HistoryDetailSheet({
  job,
  open,
  getThumbnailURL,
  onOpenChange,
  onSelect,
  onPreview,
  onDownload,
  onCopyImage,
  onContinueEdit,
  onCopyPrompt,
  onFillForm,
  onRerun,
  onSaveTemplate,
  onDeleteJob,
  onDeleteAsset,
}: {
  job: ImageGenerationJob | null
  open: boolean
  getThumbnailURL: (asset: ImageAsset) => string | undefined
  onOpenChange: (open: boolean) => void
  onSelect: (job: ImageGenerationJob) => void
  onPreview: (asset: ImageAsset) => void
  onDownload: (asset: ImageAsset) => void
  onCopyImage: (asset: ImageAsset) => Promise<void> | void
  onContinueEdit: (asset: ImageAsset, prompt: string) => void
  onCopyPrompt: (prompt: string) => Promise<void> | void
  onFillForm: (job: ImageGenerationJob) => void
  onRerun: (job: ImageGenerationJob) => void
  onSaveTemplate: (asset: ImageAsset) => void
  onDeleteJob: (job: ImageGenerationJob) => void
  onDeleteAsset: (asset: ImageAsset) => void
}) {
  const { t } = useTranslation()
  const [copiedPrompt, setCopiedPrompt] = useState(false)
  const [copiedAssetId, setCopiedAssetId] = useState<number | null>(null)
  const [failedURLs, setFailedURLs] = useState<Record<number, boolean>>({})

  const params = parseJobParams(job)
  const assets = job?.assets ?? []
  const primaryAsset = assets[0]
  const busy = job ? isJobBusy(job) : false

  const handleCopyPrompt = async () => {
    if (!job) return
    await onCopyPrompt(job.prompt)
    setCopiedPrompt(true)
    window.setTimeout(() => setCopiedPrompt(false), 1600)
  }

  const handleCopyAssetImage = async (asset: ImageAsset) => {
    await onCopyImage(asset)
    setCopiedAssetId(asset.id)
    window.setTimeout(() => setCopiedAssetId(prev => (prev === asset.id ? null : prev)), 1600)
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="sm:w-[min(calc(100%-2rem),480px)] sm:max-w-[min(calc(100%-2rem),480px)]">
        {job ? (
          <>
            <SheetHeader>
              <div className="flex flex-wrap items-center gap-2">
                <SheetTitle className="flex items-center gap-2 text-[15px]">
                  <span className="font-mono text-muted-foreground">#{job.id}</span>
                  <span>{t('images.collections.jobDetails')}</span>
                </SheetTitle>
                <Badge className={cn(statusBadgeClass(job.status), 'text-[10.5px]')}>
                  {t(`images.status.${job.status}`, { defaultValue: job.status })}
                </Badge>
              </div>
              <SheetDescription className="font-mono text-[11.5px]">
                {formatBeijingTime(job.created_at)} · {formatRelativeTime(job.created_at, { variant: 'compact' })}
              </SheetDescription>
            </SheetHeader>

            <SheetBody className="space-y-5">
              {/* Generated Assets Showcase */}
              {assets.length > 0 ? (
                <div>
                  <div className="studio-history-sheet-label">
                    <span>{t('images.collections.generatedOutputs')}</span>
                    <span className="font-mono">{t('images.imageCount', { count: assets.length })}</span>
                  </div>
                  <div className={cn('studio-history-sheet-gallery', assets.length === 1 && 'is-single')}>
                    {assets.map(asset => {
                      const src = getThumbnailURL(asset)
                      const isFailed = !src || failedURLs[asset.id]
                      return (
                        <div key={asset.id} className="studio-history-sheet-asset">
                          <button
                            type="button"
                            className="studio-history-sheet-asset-media"
                            onClick={() => onPreview(asset)}
                            aria-label={t('images.openPreview')}
                          >
                            {!isFailed && src ? (
                              <img
                                src={src}
                                alt={asset.filename}
                                loading="lazy"
                                decoding="async"
                                onError={() => setFailedURLs(prev => ({ ...prev, [asset.id]: true }))}
                              />
                            ) : (
                              <ImageIcon className="size-5 text-muted-foreground opacity-55" />
                            )}
                          </button>
                          <div className="studio-history-sheet-asset-bar">
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn"
                              onClick={() => onPreview(asset)}
                              title={t('images.collections.quickPreview')}
                              aria-label={t('images.collections.quickPreview')}
                            >
                              <Eye className="size-3.5" />
                            </button>
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn"
                              onClick={() => onContinueEdit(asset, job.prompt)}
                              title={t('images.workspace.continueEdit')}
                              aria-label={t('images.workspace.continueEdit')}
                            >
                              <ImagePlus className="size-3.5" />
                            </button>
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn"
                              onClick={() => onDownload(asset)}
                              title={t('images.download')}
                              aria-label={t('images.download')}
                            >
                              <Download className="size-3.5" />
                            </button>
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn"
                              onClick={() => void handleCopyAssetImage(asset)}
                              title={t('images.workspace.copyImage')}
                              aria-label={t('images.workspace.copyImage')}
                            >
                              {copiedAssetId === asset.id ? (
                                <Check className="size-3.5 text-emerald-500" />
                              ) : (
                                <ClipboardCopy className="size-3.5" />
                              )}
                            </button>
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn"
                              onClick={() => onSaveTemplate(asset)}
                              title={t('images.saveAsTemplate')}
                              aria-label={t('images.saveAsTemplate')}
                            >
                              <BookmarkPlus className="size-3.5" />
                            </button>
                            <button
                              type="button"
                              className="studio-history-sheet-mini-btn is-danger ml-auto"
                              onClick={() => onDeleteAsset(asset)}
                              title={t('images.collections.deleteImage')}
                              aria-label={t('images.collections.deleteImage')}
                            >
                              <Trash2 className="size-3.5" />
                            </button>
                          </div>
                        </div>
                      )
                    })}
                  </div>
                </div>
              ) : job.status === 'succeeded' ? (
                <div className="rounded-xl border border-dashed border-border bg-muted/25 px-4 py-5 text-center text-xs text-muted-foreground">
                  {t('images.assetDeletedInHistory')}
                </div>
              ) : null}

              {/* Full Prompt */}
              <div>
                <div className="studio-history-sheet-label">
                  <span>{t('images.prompt')}</span>
                  <button
                    type="button"
                    className="studio-history-sheet-copy-btn"
                    onClick={() => void handleCopyPrompt()}
                  >
                    {copiedPrompt ? <Check className="size-3 text-emerald-500" /> : <Copy className="size-3" />}
                    <span>{t('images.copyPrompt')}</span>
                  </button>
                </div>
                <div className="studio-history-full-prompt">{job.prompt || '—'}</div>
              </div>

              {/* Error / Warning Diagnostics */}
              {job.error_message ? (
                <div className="studio-history-error whitespace-pre-wrap">
                  <CircleAlert className="mt-0.5 size-3.5 shrink-0" />
                  <span>{job.error_message}</span>
                </div>
              ) : null}

              {job.warning ? (
                <div className="studio-history-warning whitespace-pre-wrap">
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
                  <span>{job.warning}</span>
                </div>
              ) : null}

              {/* Structured Parameters Matrix */}
              <dl className="studio-history-sheet-specs">
                <div>
                  <dt>{t('images.model')}</dt>
                  <dd className="font-mono">{resolveJobModel(job) || '—'}</dd>
                </div>
                <div>
                  <dt>{t('images.size')}</dt>
                  <dd className="font-mono">{resolveJobSize(job)}</dd>
                </div>
                <div>
                  <dt>{t('images.duration')}</dt>
                  <dd className="font-mono">{busy ? t('images.waiting') : formatDuration(job.duration_ms)}</dd>
                </div>
                <div>
                  <dt>{t('images.quality')}</dt>
                  <dd>{params.quality || 'auto'}</dd>
                </div>
                <div>
                  <dt>{t('images.format')}</dt>
                  <dd className="font-mono">
                    {(params.output_format || primaryAsset?.output_format || '—').toUpperCase()}
                  </dd>
                </div>
                <div>
                  <dt>{t('images.apiKey')}</dt>
                  <dd>{job.api_key_name || job.api_key_masked || '—'}</dd>
                </div>
              </dl>
            </SheetBody>

            <SheetFooter>
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" className="flex-1 rounded-xl" onClick={() => onSelect(job)}>
                  <span>{t('images.collections.viewInStudio')}</span>
                  <ArrowUpRight className="size-3.5" />
                </Button>
                <Button size="sm" variant="outline" className="rounded-xl" onClick={() => onFillForm(job)}>
                  <Pencil className="size-3.5" />
                  <span>{t('images.workspace.fillToForm')}</span>
                </Button>
                <Button size="sm" variant="outline" className="rounded-xl" onClick={() => onRerun(job)}>
                  <RefreshCcw className="size-3.5" />
                  <span>{t('images.rerun')}</span>
                </Button>
                {!busy ? (
                  <Button
                    size="icon-sm"
                    variant="outline"
                    className="h-8 w-8 shrink-0 rounded-xl hover:border-destructive/40 hover:bg-destructive/10 hover:text-destructive"
                    onClick={() => onDeleteJob(job)}
                    title={t('images.deleteJob')}
                    aria-label={t('images.deleteJob')}
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                ) : null}
              </div>
            </SheetFooter>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}

function StageHoverAction({
  label,
  onClick,
  children,
}: {
  label: string
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          className="studio-gallery-hover-btn is-icon"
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

function HistoryActionIcon({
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
          className={cn(
            'studio-history-action-icon',
            danger && 'is-danger',
          )}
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

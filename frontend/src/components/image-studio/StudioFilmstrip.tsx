import { useRef } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ArrowUpRight,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  History,
  Image as ImageIcon,
  Loader2,
  RefreshCcw,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { formatRelativeTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { ImageAsset, ImageGenerationJob } from '@/types'

export function StudioFilmstrip({
  jobs,
  activeJobId,
  loading,
  getThumbnailSrc,
  onSelect,
  onRefresh,
  onViewAll,
  title,
  viewAllLabel,
  emptyLabel,
}: {
  jobs: ImageGenerationJob[]
  activeJobId?: number | null
  loading: boolean
  getThumbnailSrc: (asset: ImageAsset) => string | undefined
  onSelect: (job: ImageGenerationJob) => void
  onRefresh?: () => void
  onViewAll: () => void
  title?: string
  viewAllLabel?: string
  emptyLabel?: string
}) {
  const { t } = useTranslation()
  const scrollRef = useRef<HTMLDivElement>(null)

  const scrollBy = (delta: number) => {
    scrollRef.current?.scrollBy({ left: delta, behavior: 'smooth' })
  }

  return (
    <section className="studio-filmstrip" aria-label={title || t('images.recentJobs')}>
      <div className="studio-filmstrip-header">
        <div className="flex items-center gap-2">
          <h2>
            <History className="size-3.5 text-primary/85" />
            {title || t('images.recentJobs')}
          </h2>
          {jobs.length > 0 ? (
            <span className="studio-filmstrip-count">{jobs.length}</span>
          ) : null}
        </div>
        <div className="flex items-center gap-1">
          {jobs.length > 4 ? (
            <div className="hidden items-center gap-0.5 sm:flex">
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('common.prev')}
                onClick={() => scrollBy(-280)}
              >
                <ChevronLeft className="size-3.5" />
              </Button>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('common.next')}
                onClick={() => scrollBy(280)}
              >
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          ) : null}
          <Button size="xs" variant="ghost" onClick={onViewAll}>
            {viewAllLabel || t('images.viewAllJobs')}
            <ArrowUpRight className="size-3" />
          </Button>
          {onRefresh ? (
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t('images.workspace.refreshJobs')}
              onClick={onRefresh}
            >
              <RefreshCcw className={cn('size-3', loading && 'animate-spin')} />
            </Button>
          ) : null}
        </div>
      </div>

      <div ref={scrollRef} className="studio-filmstrip-track">
        {loading && jobs.length === 0 ? (
          <div className="studio-filmstrip-empty" role="status">
            <Loader2 className="size-3.5 animate-spin" />
            <span>{t('common.loading')}</span>
          </div>
        ) : jobs.length === 0 ? (
          <div className="studio-filmstrip-empty">
            <ImageIcon className="size-4 opacity-60" />
            <span>{emptyLabel || t('images.workspace.noRecentJobs')}</span>
          </div>
        ) : (
          jobs.map(job => {
            const thumb = job.assets?.[0]
            const thumbURL = thumb ? getThumbnailSrc(thumb) : undefined
            const busy = job.status === 'queued' || job.status === 'running'
            const failed = job.status === 'failed'
            const active = activeJobId === job.id
            const relTime = formatRelativeTime(job.created_at, { variant: 'compact' })

            return (
              <button
                key={job.id}
                type="button"
                className="studio-filmstrip-item"
                aria-pressed={active}
                data-status={job.status}
                onClick={() => onSelect(job)}
                title={`${job.prompt || `#${job.id}`} · ${relTime}`}
              >
                <span className="studio-filmstrip-thumb">
                  {thumbURL ? (
                    <img src={thumbURL} alt={job.prompt || `#${job.id}`} loading="lazy" decoding="async" />
                  ) : busy ? (
                    <Loader2 className="size-4 animate-spin text-primary" />
                  ) : failed ? (
                    <CircleAlert className="size-4 text-destructive/80" />
                  ) : (
                    <ImageIcon className="size-4 text-muted-foreground" />
                  )}
                  <span className={cn('studio-filmstrip-dot', `studio-dot-${job.status}`)} />
                </span>
                <span className="studio-filmstrip-meta">
                  <span className="studio-filmstrip-prompt">{job.prompt || `#${job.id}`}</span>
                  <span className="studio-filmstrip-time">{relTime}</span>
                </span>
              </button>
            )
          })
        )}
      </div>
    </section>
  )
}

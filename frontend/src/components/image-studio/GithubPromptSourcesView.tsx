import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AlertTriangle,
  ArrowUpRight,
  BookmarkPlus,
  CheckCircle2,
  Copy,
  ExternalLink,
  GitBranch,
  Info,
  Link2,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Settings2,
  Trash2,
  Wand2,
} from 'lucide-react'
import { api } from '@/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  StudioCollectionEmpty,
  StudioCollectionLoading,
  StudioCollectionPagination,
  StudioCollectionSearch,
} from './StudioCollectionChrome'
import { useToast } from '@/hooks/useToast'
import { useConfirmDialog } from '@/hooks/useConfirmDialog'
import { formatBeijingTime, formatRelativeTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { ImagePromptSource, ImagePromptSourceItem, ImagePromptSourceSyncResult } from '@/types'

const PAGE_SIZE = 48
const SYNC_CONCURRENCY = 2

type SyncOutcome =
  | { ok: true; source: ImagePromptSource; result: ImagePromptSourceSyncResult }
  | { ok: false; source: ImagePromptSource; error: string }

type SyncJob = { src: ImagePromptSource; force: boolean; resolve: (outcome: SyncOutcome | null) => void }

const REMOTE_SYNC_POLL_MS = 3000

function safeHref(url?: string): string | undefined {
  return url && /^https?:\/\//i.test(url) ? url : undefined
}

export function GithubPromptSourcesView({
  onApply,
  onSaveAsTemplate,
  onCopyPrompt,
}: {
  onApply: (item: ImagePromptSourceItem) => void
  onSaveAsTemplate: (item: ImagePromptSourceItem) => Promise<void>
  onCopyPrompt: (text: string) => void
}) {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const { confirm, confirmDialog } = useConfirmDialog()

  const [sources, setSources] = useState<ImagePromptSource[]>([])
  const [sourcesLoading, setSourcesLoading] = useState(true)
  const [items, setItems] = useState<ImagePromptSourceItem[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [itemsLoading, setItemsLoading] = useState(true)
  const [sourceFilter, setSourceFilter] = useState(0)
  const [search, setSearch] = useState('')
  const [debouncedSearch, setDebouncedSearch] = useState('')
  const [syncingIds, setSyncingIds] = useState<Set<number>>(() => new Set())
  const [syncAllProgress, setSyncAllProgress] = useState<{ done: number; total: number } | null>(null)
  const [manageOpen, setManageOpen] = useState(false)
  const [savingItemId, setSavingItemId] = useState<number | null>(null)
  const [itemsVersion, setItemsVersion] = useState(0)
  const itemsRequest = useRef(0)
  // One sync queue for every entry point (row button, "update all", auto
  // sync after adding), so concurrency stays bounded and a source already
  // queued or running is not synced twice.
  const syncQueue = useRef<SyncJob[]>([])
  const syncPending = useRef<Set<number>>(new Set())
  const syncWorkers = useRef(0)
  const syncProgress = useRef({ done: 0, total: 0 })

  const sourceById = useMemo(() => new Map(sources.map(src => [src.id, src])), [sources])
  const enabledSources = useMemo(() => sources.filter(src => src.enabled), [sources])

  const loadSources = useCallback(async () => {
    try {
      const res = await api.getImagePromptSources()
      setSources(res.sources)
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      setSourcesLoading(false)
    }
  }, [showToast, t])

  // itemsVersion is a refresh trigger: bumping it re-runs this loader with
  // the current filters instead of a stale captured copy.
  const loadItems = useCallback(async () => {
    void itemsVersion
    const requestID = ++itemsRequest.current
    setItemsLoading(true)
    try {
      const res = await api.getImagePromptSourceItems({
        sourceId: sourceFilter || undefined,
        q: debouncedSearch.trim() || undefined,
        page,
        pageSize: PAGE_SIZE,
      })
      if (requestID !== itemsRequest.current) return
      if (res.items.length === 0 && res.total > 0 && page > 1) {
        // The page emptied under us (sync, disable, delete): jump to the
        // last page that still has items.
        setPage(Math.max(1, Math.ceil(res.total / PAGE_SIZE)))
        return
      }
      setItems(res.items)
      setTotal(res.total)
    } catch (err) {
      if (requestID !== itemsRequest.current) return
      showToast(err instanceof Error ? err.message : t('images.loadFailed'), 'error')
    } finally {
      if (requestID === itemsRequest.current) setItemsLoading(false)
    }
  }, [debouncedSearch, page, showToast, sourceFilter, t, itemsVersion])

  const refreshItems = useCallback(() => setItemsVersion(v => v + 1), [])

  useEffect(() => {
    void loadSources()
  }, [loadSources])

  useEffect(() => {
    void loadItems()
  }, [loadItems])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedSearch(search)
      setPage(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [search])

  // Another tab or admin is syncing a source: poll until it finishes, then
  // refresh the items once.
  const remoteSyncing = sources.some(src => src.syncing && !syncingIds.has(src.id))
  useEffect(() => {
    if (!remoteSyncing) return
    const timer = window.setInterval(() => void loadSources(), REMOTE_SYNC_POLL_MS)
    return () => {
      window.clearInterval(timer)
      refreshItems()
    }
  }, [remoteSyncing, loadSources, refreshItems])

  // A filter pointing at a deleted or disabled source falls back to "all".
  useEffect(() => {
    if (sourceFilter && !enabledSources.some(src => src.id === sourceFilter)) {
      setSourceFilter(0)
      setPage(1)
    }
  }, [enabledSources, sourceFilter])

  const replaceSource = (next: ImagePromptSource) => {
    setSources(prev => prev.map(src => (src.id === next.id ? next : src)))
  }

  const markSyncing = (id: number, on: boolean) => {
    setSyncingIds(prev => {
      const next = new Set(prev)
      if (on) next.add(id)
      else next.delete(id)
      return next
    })
  }

  const syncOne = async (src: ImagePromptSource, force = false): Promise<SyncOutcome> => {
    markSyncing(src.id, true)
    try {
      const res = await api.syncImagePromptSource(src.id, force)
      replaceSource(res.source)
      return { ok: true, source: res.source, result: res.result }
    } catch (err) {
      return { ok: false, source: src, error: err instanceof Error ? err.message : String(err) }
    } finally {
      markSyncing(src.id, false)
    }
  }

  const runSyncWorker = async () => {
    for (let job = syncQueue.current.shift(); job; job = syncQueue.current.shift()) {
      const outcome = await syncOne(job.src, job.force)
      syncPending.current.delete(job.src.id)
      syncProgress.current.done += 1
      setSyncAllProgress({ ...syncProgress.current })
      job.resolve(outcome)
    }
    syncWorkers.current -= 1
    if (syncWorkers.current === 0) {
      syncProgress.current = { done: 0, total: 0 }
      setSyncAllProgress(null)
      void loadSources()
      refreshItems()
    }
  }

  // enqueueSync resolves with the outcome, or null when the source was
  // already queued or running.
  const enqueueSync = (src: ImagePromptSource, force: boolean) =>
    new Promise<SyncOutcome | null>(resolve => {
      if (syncPending.current.has(src.id)) {
        resolve(null)
        return
      }
      syncPending.current.add(src.id)
      syncQueue.current.push({ src, force, resolve })
      syncProgress.current.total += 1
      setSyncAllProgress({ ...syncProgress.current })
      while (syncWorkers.current < SYNC_CONCURRENCY && syncQueue.current.length > 0) {
        syncWorkers.current += 1
        void runSyncWorker()
      }
    })

  const syncMany = async (list: ImagePromptSource[], force = false) => {
    if (list.length === 0) {
      showToast(t('images.promptSources.noEnabled'), 'info')
      return
    }
    const outcomes = (await Promise.all(list.map(src => enqueueSync(src, force)))).filter(
      (outcome): outcome is SyncOutcome => outcome !== null,
    )
    if (outcomes.length === 0) return

    if (outcomes.length === 1) {
      const only = outcomes[0]
      if (!only.ok) showToast(`${only.source.name}: ${only.error}`, 'error')
      else if (only.result.status === 'unchanged') showToast(t('images.promptSources.syncUnchanged', { name: only.source.name }), 'info')
      else showToast(t('images.promptSources.syncDone', { name: only.source.name, count: only.result.item_count }), 'success')
      return
    }
    const failed = outcomes.filter(o => !o.ok)
    const unchanged = outcomes.filter(o => o.ok && o.result.status === 'unchanged').length
    showToast(
      t('images.promptSources.syncAllDone', { ok: outcomes.length - failed.length - unchanged, unchanged, failed: failed.length }),
      failed.length ? 'error' : 'success',
    )
  }

  const addSources = async (urls: string): Promise<boolean> => {
    try {
      const res = await api.createImagePromptSources(urls)
      if (res.errors.length) {
        showToast(
          `${t('images.promptSources.addErrors', { count: res.errors.length })}: ${res.errors.map(e => `${e.url} (${e.error})`).join('; ')}`,
          res.created.length ? 'warning' : 'error',
        )
      }
      if (res.created.length) {
        setSources(prev => [...prev, ...res.created])
        showToast(t('images.promptSources.added', { count: res.created.length }), 'success')
        void syncMany(res.created)
      }
      return res.errors.length === 0
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
      return false
    }
  }

  const updateSource = async (src: ImagePromptSource, patch: { ref?: string; path?: string; name?: string; enabled?: boolean }) => {
    try {
      const res = await api.updateImagePromptSource(src.id, patch)
      replaceSource(res.source)
      setPage(1)
      refreshItems()
      return true
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.saveFailed'), 'error')
      return false
    }
  }

  const deleteSource = async (src: ImagePromptSource) => {
    const ok = await confirm({
      title: t('images.promptSources.deleteTitle'),
      description: `${src.name}\n${t('images.promptSources.deleteDesc', { count: src.item_count })}`,
      confirmText: t('common.delete'),
      tone: 'destructive',
    })
    if (!ok) return
    try {
      await api.deleteImagePromptSource(src.id)
      setSources(prev => prev.filter(item => item.id !== src.id))
      setPage(1)
      refreshItems()
    } catch (err) {
      showToast(err instanceof Error ? err.message : t('images.deleteFailed'), 'error')
    }
  }

  const saveAsTemplate = async (item: ImagePromptSourceItem) => {
    if (savingItemId) return
    setSavingItemId(item.id)
    try {
      await onSaveAsTemplate(item)
    } finally {
      setSavingItemId(null)
    }
  }

  const syncingAll = syncAllProgress !== null
  const hasSources = sources.length > 0
  const searching = debouncedSearch.trim() !== ''

  return (
    <section className="studio-collection studio-prompts-full">
      <div className="studio-prompts-command-bar">
        <div className="studio-prompts-command-row">
          <div className="studio-prompts-scope studio-source-scope" role="group" aria-label={t('images.promptSources.allSources')}>
            <button
              type="button"
              aria-pressed={sourceFilter === 0}
              onClick={() => {
                setSourceFilter(0)
                setPage(1)
              }}
            >
              <GitBranch className="size-3.5" />
              <span>{t('images.promptSources.allSources')}</span>
              <small>{enabledSources.reduce((sum, src) => sum + src.item_count, 0)}</small>
            </button>
            {enabledSources.map(src => (
              <button
                key={src.id}
                type="button"
                aria-pressed={sourceFilter === src.id}
                title={src.url}
                onClick={() => {
                  setSourceFilter(src.id)
                  setPage(1)
                }}
              >
                {syncingIds.has(src.id) ? <Loader2 className="size-3 animate-spin" /> : null}
                {src.last_status === 'error' && !syncingIds.has(src.id) ? <AlertTriangle className="size-3 text-amber-500" /> : null}
                <span className="max-w-[160px] truncate">{src.name}</span>
                <small>{src.item_count}</small>
              </button>
            ))}
          </div>

          <StudioCollectionSearch
            value={search}
            onChange={setSearch}
            placeholder={t('images.promptSources.search')}
          />

          <div className="studio-prompts-command-actions">
            <Button
              size="sm"
              variant="outline"
              disabled={enabledSources.length === 0}
              onClick={() => void syncMany(enabledSources)}
              title={t('images.promptSources.syncAllHint')}
            >
              <RefreshCw className={cn('size-3.5', syncingAll && 'animate-spin')} />
              {syncAllProgress
                ? t('images.promptSources.syncingProgress', { done: syncAllProgress.done, total: syncAllProgress.total })
                : t('images.promptSources.syncAll')}
            </Button>
            <Button size="sm" className="studio-prompts-cta" onClick={() => setManageOpen(true)}>
              <Settings2 className="size-3.5" />
              {t('images.promptSources.manage')}
            </Button>
          </div>
        </div>
      </div>

      {sourcesLoading || (itemsLoading && items.length === 0) ? (
        <StudioCollectionLoading />
      ) : !hasSources ? (
        <StudioCollectionEmpty
          icon={GitBranch}
          title={t('images.promptSources.emptyTitle')}
          description={t('images.promptSources.emptyDesc')}
        >
          <Button size="sm" onClick={() => setManageOpen(true)}>
            <Plus className="size-3.5" />
            {t('images.promptSources.addRepos')}
          </Button>
        </StudioCollectionEmpty>
      ) : items.length === 0 ? (
        searching ? (
          <StudioCollectionEmpty
            icon={Search}
            title={t('images.collections.noMatches')}
            description={t('images.promptSources.noMatchesDesc')}
          />
        ) : (
          <StudioCollectionEmpty
            icon={RefreshCw}
            title={t('images.promptSources.noItems')}
            description={t('images.promptSources.noItemsDesc')}
          >
            <Button size="sm" variant="outline" onClick={() => void syncMany(enabledSources)}>
              <RefreshCw className={cn('size-3.5', syncingAll && 'animate-spin')} />
              {t('images.promptSources.syncAll')}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setManageOpen(true)}>
              <Settings2 className="size-3.5" />
              {t('images.promptSources.manage')}
            </Button>
          </StudioCollectionEmpty>
        )
      ) : (
        <>
          <div className={cn('studio-template-grid studio-template-grid-wide', itemsLoading && 'opacity-60')}>
            {items.map(item => (
              <SourceItemCard
                key={item.id}
                item={item}
                sourceName={sourceById.get(item.source_id)?.name ?? ''}
                saving={savingItemId === item.id}
                onApply={() => onApply(item)}
                onSave={() => void saveAsTemplate(item)}
                onCopy={() => onCopyPrompt(item.prompt)}
                onTagClick={tag => setSearch(tag)}
              />
            ))}
          </div>
          {total > PAGE_SIZE ? (
            <StudioCollectionPagination page={page} pageSize={PAGE_SIZE} total={total} loading={itemsLoading} onChange={setPage} />
          ) : null}
        </>
      )}

      <PromptSourceManagerDialog
        open={manageOpen}
        sources={sources}
        syncingIds={syncingIds}
        onClose={() => setManageOpen(false)}
        onAdd={addSources}
        onSync={(src, force) => void syncMany([src], force)}
        onUpdate={updateSource}
        onDelete={src => void deleteSource(src)}
      />
      {confirmDialog}
    </section>
  )
}

function SourceItemCard({
  item,
  sourceName,
  saving,
  onApply,
  onSave,
  onCopy,
  onTagClick,
}: {
  item: ImagePromptSourceItem
  sourceName: string
  saving: boolean
  onApply: () => void
  onSave: () => void
  onCopy: () => void
  onTagClick: (tag: string) => void
}) {
  const { t } = useTranslation()
  const sourceHref = safeHref(item.source_url)
  const originHref = safeHref(item.origin_url)
  return (
    <article className="studio-template-card studio-source-card">
      <span className="studio-template-accent-bar studio-template-accent-default" aria-hidden="true" />
      <div className="studio-template-card-top">
        <div className="flex min-w-0 items-center gap-2">
          <span className="studio-template-symbol">
            <GitBranch className="size-3.5" />
          </span>
          <span className="truncate text-[11px] font-medium text-muted-foreground" title={item.file_path}>
            {sourceName}
          </span>
        </div>
        {sourceHref ? (
          <a
            href={sourceHref}
            target="_blank"
            rel="noopener noreferrer"
            className="studio-template-favorite"
            aria-label={t('images.promptSources.viewSource')}
            title={t('images.promptSources.viewSource')}
          >
            <ExternalLink className="size-3.5" />
          </a>
        ) : null}
      </div>

      <div className="studio-template-body">
        <h3 className="studio-source-card-title line-clamp-1" title={item.title}>
          {item.title || t('images.untitledTemplate')}
        </h3>
        <div className="studio-template-prompt-box group">
          <p className="line-clamp-4 whitespace-pre-line break-words">{item.prompt}</p>
          <button
            type="button"
            className="studio-template-copy-btn"
            onClick={onCopy}
            aria-label={t('images.copyPrompt')}
            title={t('images.copyPrompt')}
          >
            <Copy className="size-3" />
          </button>
        </div>
      </div>

      <div className="studio-template-tags">
        {item.tags.slice(0, 3).map(tag => (
          <button key={tag} type="button" className="studio-template-tag-pill" onClick={() => onTagClick(tag)} title={tag}>
            # {tag}
          </button>
        ))}
        {item.tags.length === 0 ? <span className="studio-template-tag-empty">{t('images.collections.untagged')}</span> : null}
      </div>

      <div className="studio-template-spec-row">
        <div className="studio-template-specs min-w-0">
          <span className="truncate" title={item.file_path}>{item.file_path}</span>
          {item.model ? <span className="truncate">{item.model}</span> : null}
        </div>
        {originHref ? (
          <a href={originHref} target="_blank" rel="noopener noreferrer" className="studio-source-origin" title={originHref}>
            <Link2 className="size-3" />
            {t('images.promptSources.viewOrigin')}
          </a>
        ) : null}
      </div>

      <div className="studio-template-footer">
        <Button size="sm" variant="secondary" onClick={onApply}>
          <Wand2 className="size-3.5" />
          <span>{t('images.promptSources.use')}</span>
          <ArrowUpRight className="size-3.5" />
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          disabled={saving}
          onClick={onSave}
          aria-label={t('images.promptSources.saveTemplate')}
          title={t('images.promptSources.saveTemplate')}
        >
          {saving ? <Loader2 className="size-3.5 animate-spin" /> : <BookmarkPlus className="size-3.5" />}
        </Button>
        <Button size="icon-sm" variant="ghost" onClick={onCopy} aria-label={t('images.copyPrompt')} title={t('images.copyPrompt')}>
          <Copy className="size-3.5" />
        </Button>
      </div>
    </article>
  )
}

function PromptSourceManagerDialog({
  open,
  sources,
  syncingIds,
  onClose,
  onAdd,
  onSync,
  onUpdate,
  onDelete,
}: {
  open: boolean
  sources: ImagePromptSource[]
  syncingIds: Set<number>
  onClose: () => void
  onAdd: (urls: string) => Promise<boolean>
  onSync: (src: ImagePromptSource, force: boolean) => void
  onUpdate: (src: ImagePromptSource, patch: { ref?: string; path?: string; name?: string; enabled?: boolean }) => Promise<boolean>
  onDelete: (src: ImagePromptSource) => void
}) {
  const { t } = useTranslation()
  const [urls, setUrls] = useState('')
  const [adding, setAdding] = useState(false)
  const [editingId, setEditingId] = useState<number | null>(null)

  const submit = async () => {
    if (!urls.trim() || adding) return
    setAdding(true)
    try {
      if (await onAdd(urls)) setUrls('')
    } finally {
      setAdding(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={next => { if (!next) onClose() }}>
      <DialogContent className="!flex max-h-[calc(100dvh-1rem)] !w-[min(860px,calc(100vw-1rem))] !max-w-none flex-col gap-0 overflow-hidden p-0 sm:p-0">
        <DialogHeader className="border-b border-border bg-muted/20 px-5 py-4 pr-12">
          <DialogTitle className="flex items-center gap-2 text-[15px]">
            <span className="flex size-7 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20">
              <GitBranch className="size-4" />
            </span>
            {t('images.promptSources.dialogTitle')}
          </DialogTitle>
          <DialogDescription>{t('images.promptSources.dialogDesc')}</DialogDescription>
        </DialogHeader>

        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-5">
          <div className="space-y-2">
            <label htmlFor="prompt-source-urls" className="text-[13px] font-medium">
              {t('images.promptSources.urlsLabel')}
            </label>
            <textarea
              id="prompt-source-urls"
              value={urls}
              onChange={e => setUrls(e.target.value)}
              onKeyDown={e => {
                if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) void submit()
              }}
              rows={4}
              spellCheck={false}
              placeholder={t('images.promptSources.urlsPlaceholder')}
              className="w-full resize-y rounded-lg border border-input bg-background px-3 py-2 font-mono text-[12.5px] leading-relaxed outline-none transition-[border-color,box-shadow] placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50"
            />
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-[11.5px] text-muted-foreground">{t('images.promptSources.urlsHint')}</p>
              <Button size="sm" disabled={!urls.trim() || adding} onClick={() => void submit()}>
                {adding ? <Loader2 className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />}
                {t('images.promptSources.add')}
              </Button>
            </div>
          </div>

          <div className="studio-source-formats">
            <div className="flex items-center gap-1.5 font-medium text-foreground">
              <Info className="size-3.5 text-primary" />
              {t('images.promptSources.formatsTitle')}
            </div>
            <ul>
              <li>{t('images.promptSources.formatMarkdown')}</li>
              <li>{t('images.promptSources.formatJSON')}</li>
              <li>{t('images.promptSources.formatCSV')}</li>
              <li>{t('images.promptSources.formatLimits')}</li>
            </ul>
          </div>

          {sources.length > 0 ? (
            <ul className="studio-source-list">
              {sources.map(src => (
                <SourceRow
                  key={src.id}
                  source={src}
                  syncing={syncingIds.has(src.id) || src.syncing}
                  editing={editingId === src.id}
                  onEdit={() => setEditingId(src.id)}
                  onCancelEdit={() => setEditingId(null)}
                  onSave={async patch => {
                    if (await onUpdate(src, patch)) setEditingId(null)
                  }}
                  onToggle={enabled => void onUpdate(src, { enabled })}
                  onSync={force => onSync(src, force)}
                  onDelete={() => onDelete(src)}
                />
              ))}
            </ul>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function SourceRow({
  source,
  syncing,
  editing,
  onEdit,
  onCancelEdit,
  onSave,
  onToggle,
  onSync,
  onDelete,
}: {
  source: ImagePromptSource
  syncing: boolean
  editing: boolean
  onEdit: () => void
  onCancelEdit: () => void
  onSave: (patch: { ref: string; path: string; name: string }) => Promise<void>
  onToggle: (enabled: boolean) => void
  onSync: (force: boolean) => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const [name, setName] = useState(source.name)
  const [ref, setRef] = useState(source.ref)
  const [path, setPath] = useState(source.path)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (editing) {
      setName(source.name)
      setRef(source.ref)
      setPath(source.path)
    }
  }, [editing, source.name, source.path, source.ref])

  const statusKey = source.last_status || 'never'
  const StatusIcon = source.last_status === 'error' ? AlertTriangle : source.last_status ? CheckCircle2 : Info

  return (
    <li className="studio-source-row" data-disabled={!source.enabled}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex min-w-0 items-center gap-2">
            <strong className="truncate text-[13.5px]">{source.name}</strong>
            <span className={cn('studio-source-status', `is-${statusKey}`)}>
              {syncing ? <Loader2 className="size-3 animate-spin" /> : <StatusIcon className="size-3" />}
              {syncing ? t('images.promptSources.syncing') : t(`images.promptSources.status.${statusKey}`)}
            </span>
          </div>
          <a
            href={safeHref(source.url)}
            target="_blank"
            rel="noopener noreferrer"
            className="block truncate font-mono text-[11.5px] text-muted-foreground hover:text-primary"
          >
            {source.url}
          </a>
          <p className="text-[11.5px] text-muted-foreground">
            {t('images.promptSources.itemCount', { count: source.item_count })}
            {source.last_synced_at ? (
              <>
                {' · '}
                <span title={formatBeijingTime(source.last_synced_at)}>
                  {t('images.promptSources.syncedAt', { time: formatRelativeTime(source.last_synced_at, { variant: 'compact' }) })}
                </span>
              </>
            ) : null}
            {source.files_scanned > 0 ? (
              <>
                {' · '}
                {t('images.promptSources.filesSummary', { scanned: source.files_scanned, matched: source.files_matched })}
              </>
            ) : null}
            {source.last_commit_sha ? <span className="font-mono"> · {source.last_commit_sha.slice(0, 7)}</span> : null}
          </p>
          {source.last_status === 'error' && source.last_error ? (
            <p className="studio-source-error">{source.last_error}</p>
          ) : null}
          {source.last_status !== 'error' && source.last_warnings.length > 0 ? (
            <p className="studio-source-warning">{source.last_warnings.join('；')}</p>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Switch
            checked={source.enabled}
            onCheckedChange={onToggle}
            aria-label={t('images.promptSources.enabled')}
            title={t('images.promptSources.enabled')}
          />
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={syncing}
            onClick={e => onSync(e.shiftKey)}
            aria-label={t('images.promptSources.sync')}
            title={t('images.promptSources.syncHint')}
          >
            <RefreshCw className={cn('size-3.5', syncing && 'animate-spin')} />
          </Button>
          <Button size="icon-sm" variant="ghost" onClick={editing ? onCancelEdit : onEdit} aria-label={t('common.edit')} title={t('common.edit')}>
            <Pencil className="size-3.5" />
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={syncing}
            className="text-muted-foreground hover:text-destructive"
            onClick={onDelete}
            aria-label={t('common.delete')}
            title={t('common.delete')}
          >
            <Trash2 className="size-3.5" />
          </Button>
        </div>
      </div>

      {editing ? (
        <div className="mt-3 grid gap-2 sm:grid-cols-[1fr_1fr_1.4fr_auto] sm:items-end">
          <label className="space-y-1 text-[11.5px] text-muted-foreground">
            <span>{t('images.promptSources.name')}</span>
            <Input value={name} onChange={e => setName(e.target.value)} placeholder={`${source.owner}/${source.repo}`} />
          </label>
          <label className="space-y-1 text-[11.5px] text-muted-foreground">
            <span>{t('images.promptSources.ref')}</span>
            <Input value={ref} onChange={e => setRef(e.target.value)} placeholder={t('images.promptSources.refPlaceholder')} />
          </label>
          <label className="space-y-1 text-[11.5px] text-muted-foreground">
            <span>{t('images.promptSources.path')}</span>
            <Input value={path} onChange={e => setPath(e.target.value)} placeholder={t('images.promptSources.pathPlaceholder')} />
          </label>
          <div className="flex gap-1.5">
            <Button
              size="sm"
              disabled={saving}
              onClick={async () => {
                setSaving(true)
                try {
                  await onSave({ name, ref, path })
                } finally {
                  setSaving(false)
                }
              }}
            >
              {saving ? <Loader2 className="size-3.5 animate-spin" /> : null}
              {t('common.save')}
            </Button>
            <Button size="sm" variant="ghost" onClick={onCancelEdit}>
              {t('common.cancel')}
            </Button>
          </div>
        </div>
      ) : null}
    </li>
  )
}

import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, Images, Loader2, Search, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { assetResolution } from '@/lib/imageStudioMedia'
import { cn } from '@/lib/utils'
import type { ImageAsset } from '@/types'

export function GalleryReferencePickerDialog({
  open,
  assets,
  loading,
  confirming,
  maxImages,
  currentCount,
  getThumbnailSrc,
  getPrompt,
  onClose,
  onConfirm,
}: {
  open: boolean
  assets: ImageAsset[]
  loading: boolean
  confirming: boolean
  maxImages: number
  currentCount: number
  getThumbnailSrc: (asset: ImageAsset) => string | undefined
  getPrompt?: (asset: ImageAsset) => string
  onClose: () => void
  onConfirm: (selectedAssets: ImageAsset[]) => Promise<void> | void
}) {
  const { t } = useTranslation()
  const [selectedIDs, setSelectedIDs] = useState<Set<number>>(() => new Set())
  const [query, setQuery] = useState('')
  const remaining = Math.max(0, maxImages - currentCount)

  const filteredAssets = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return assets
    return assets.filter(asset => {
      const text = [asset.filename, asset.model, asset.revised_prompt, getPrompt?.(asset), `#${asset.id}`]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return text.includes(q)
    })
  }, [assets, getPrompt, query])

  const toggleAsset = (assetID: number) => {
    setSelectedIDs(prev => {
      const next = new Set(prev)
      if (next.has(assetID)) {
        next.delete(assetID)
        return next
      }
      if (next.size >= remaining) return prev
      next.add(assetID)
      return next
    })
  }

  const handleOpenChange = (next: boolean) => {
    if (!next && !confirming) {
      setSelectedIDs(new Set())
      setQuery('')
      onClose()
    }
  }

  const handleConfirm = async () => {
    const chosen = assets.filter(asset => selectedIDs.has(asset.id)).slice(0, remaining)
    if (chosen.length === 0) {
      handleOpenChange(false)
      return
    }
    await onConfirm(chosen)
    setSelectedIDs(new Set())
    setQuery('')
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="flex max-h-[min(88dvh,740px)] w-[min(760px,calc(100vw-1.5rem))] max-w-none flex-col gap-0 overflow-hidden p-0 sm:p-0">
        <DialogHeader className="shrink-0 border-b border-border px-5 py-4">
          <DialogTitle>{t('imageStudioPortal.pickFromGallery')}</DialogTitle>
          <DialogDescription>
            {t('imageStudioPortal.pickFromGalleryDesc', { remaining, max: maxImages })}
          </DialogDescription>
        </DialogHeader>

        {assets.length > 0 ? (
          <div className="shrink-0 border-b border-border/70 bg-muted/20 px-5 py-2.5">
            <div className="studio-collection-search">
              <Search className="size-3.5" aria-hidden="true" />
              <input
                type="search"
                value={query}
                onChange={e => setQuery(e.target.value)}
                placeholder={t('images.collections.searchGallery')}
                aria-label={t('images.collections.searchGallery')}
              />
              {query ? (
                <button type="button" onClick={() => setQuery('')} aria-label={t('images.collections.clearSearch')}>
                  <X className="size-3.5" />
                </button>
              ) : null}
            </div>
          </div>
        ) : null}

        <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
          {loading ? (
            <div className="flex items-center justify-center py-16 text-muted-foreground">
              <Loader2 className="size-6 animate-spin" />
            </div>
          ) : filteredAssets.length === 0 ? (
            <div className="flex flex-col items-center gap-2 rounded-2xl border border-dashed border-border py-14 text-center">
              <Images className="size-8 text-muted-foreground/50" />
              <div className="text-sm font-medium text-muted-foreground">
                {query ? t('images.collections.noMatches') : t('imageStudioPortal.emptyGallery')}
              </div>
              {!query ? (
                <p className="max-w-xs text-xs text-muted-foreground">
                  {t('imageStudioPortal.pickFromGalleryEmptyHint')}
                </p>
              ) : null}
            </div>
          ) : (
            <div className="grid grid-cols-3 gap-2.5 sm:grid-cols-4">
              {filteredAssets.map(asset => {
                const src = getThumbnailSrc(asset)
                const selected = selectedIDs.has(asset.id)
                const disabled = !selected && selectedIDs.size >= remaining
                return (
                  <button
                    key={asset.id}
                    type="button"
                    disabled={disabled}
                    onClick={() => toggleAsset(asset.id)}
                    className={cn(
                      'group relative aspect-square overflow-hidden rounded-xl border text-left transition-all',
                      selected
                        ? 'border-primary ring-2 ring-primary/35'
                        : 'border-border/75 hover:border-primary/40',
                      disabled && 'cursor-not-allowed opacity-45',
                    )}
                  >
                    <div className="image-studio-checkerboard size-full">
                      {src ? (
                        <img
                          loading="lazy"
                          decoding="async"
                          src={src}
                          alt={asset.filename}
                          className="size-full object-cover transition-transform duration-300 group-hover:scale-105"
                        />
                      ) : (
                        <div className="flex size-full items-center justify-center text-muted-foreground">
                          <Loader2 className="size-4 animate-spin" />
                        </div>
                      )}
                    </div>
                    <div
                      className={cn(
                        'absolute right-1.5 top-1.5 flex size-6 items-center justify-center rounded-full border shadow-sm transition-colors',
                        selected
                          ? 'border-primary bg-primary text-primary-foreground'
                          : 'border-white/40 bg-black/45 text-white/90',
                      )}
                    >
                      {selected ? <Check className="size-3.5" /> : null}
                    </div>
                    <div className="absolute inset-x-0 bottom-0 flex items-center justify-between gap-1 bg-gradient-to-t from-black/75 via-black/35 to-transparent px-2 py-1.5">
                      <span className="truncate font-mono text-[10px] text-white/90">#{asset.id}</span>
                      <span className="truncate font-mono text-[9px] text-white/75">{assetResolution(asset)}</span>
                    </div>
                  </button>
                )
              })}
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center justify-between gap-2 border-t border-border bg-muted/15 px-5 py-3">
          <div className="text-xs tabular-nums text-muted-foreground">
            {t('imageStudioPortal.gallerySelectedCount', { count: selectedIDs.size })}
            {remaining > 0 ? ` / ${remaining}` : ''}
          </div>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={confirming}
              onClick={() => handleOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="button"
              size="sm"
              disabled={confirming || selectedIDs.size === 0}
              onClick={() => void handleConfirm()}
            >
              {confirming ? <Loader2 className="size-3.5 animate-spin" /> : <Check className="size-3.5" />}
              {t('imageStudioPortal.addSelected')}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

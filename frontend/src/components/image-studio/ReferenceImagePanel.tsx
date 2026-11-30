import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { FolderOpen, Plus, Trash2, Upload, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export function ReferenceImagePanel({
  images,
  maxImages,
  onFiles,
  onRemove,
  onClearAll,
  onOpenGalleryPicker,
}: {
  images: string[]
  maxImages: number
  onFiles: (files: FileList | File[]) => void
  onRemove: (index: number) => void
  onClearAll?: () => void
  onOpenGalleryPicker?: () => void
}) {
  const { t } = useTranslation()
  const [dragging, setDragging] = useState(false)
  const dragDepth = useRef(0)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const full = images.length >= maxImages

  const onDragEnter = (e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current += 1
    setDragging(true)
  }
  const onDragLeave = (e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current = Math.max(0, dragDepth.current - 1)
    if (dragDepth.current === 0) setDragging(false)
  }
  const onDragOver = (e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
  }
  const onDrop = (e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current = 0
    setDragging(false)
    if (e.dataTransfer.files?.length) onFiles(e.dataTransfer.files)
  }

  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
          {t('images.inputImage')}
          <span className="rounded-full bg-muted px-1.5 py-0.5 font-mono text-[10px] font-medium tabular-nums text-muted-foreground">
            {images.length}/{maxImages}
          </span>
        </span>
        <div className="flex items-center gap-0.5">
          {images.length > 0 && onClearAll ? (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              className="text-muted-foreground hover:text-destructive"
              onClick={onClearAll}
              title={t('images.workspace.clearReferences')}
            >
              <Trash2 className="size-3" />
              {t('images.clearSelection')}
            </Button>
          ) : null}
          {images.length > 0 && onOpenGalleryPicker ? (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              onClick={onOpenGalleryPicker}
              disabled={full}
            >
              <FolderOpen className="size-3" />
              {t('imageStudioPortal.fromGalleryShort')}
            </Button>
          ) : null}
        </div>
      </div>

      <input
        ref={fileInputRef}
        type="file"
        accept="image/*"
        multiple
        className="hidden"
        onChange={e => {
          if (e.target.files?.length) onFiles(e.target.files)
          e.target.value = ''
        }}
      />

      <div
        className={cn(
          'studio-ref-dropzone',
          dragging && 'studio-ref-dropzone-active',
          images.length > 0 && 'studio-ref-dropzone-filled',
        )}
        onDragEnter={onDragEnter}
        onDragLeave={onDragLeave}
        onDragOver={onDragOver}
        onDrop={onDrop}
      >
        {images.length === 0 ? (
          <div className="flex w-full flex-col items-center gap-2 text-center">
            <span className="studio-ref-upload-icon">
              <Upload className="size-4" />
            </span>
            <div>
              <div className="text-xs font-semibold text-foreground">{t('images.dropImageTitle')}</div>
              <div className="mt-0.5 text-[11px] text-muted-foreground">
                {t('images.workspace.pasteImageHint')}
              </div>
            </div>
            <div className="flex flex-wrap items-center justify-center gap-1.5 pt-0.5">
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => fileInputRef.current?.click()}
              >
                <Upload className="size-3" />
                {t('images.upload')}
              </Button>
              {onOpenGalleryPicker ? (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={onOpenGalleryPicker}
                >
                  <FolderOpen className="size-3" />
                  {t('imageStudioPortal.fromGallery')}
                </Button>
              ) : null}
            </div>
          </div>
        ) : (
          <div className="flex w-full flex-wrap gap-2">
            {images.map((dataURL, index) => (
              <div key={`${index}-${dataURL.slice(0, 32)}`} className="studio-ref-thumb group">
                <img src={dataURL} alt={`Input ${index + 1}`} />
                <span className="studio-ref-index">{index + 1}</span>
                <button
                  type="button"
                  className="studio-ref-remove"
                  onClick={() => onRemove(index)}
                  title={t('images.removeImage')}
                  aria-label={t('images.removeImage')}
                >
                  <X className="size-2.5" />
                </button>
              </div>
            ))}
            {!full ? (
              <>
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="studio-ref-add"
                  title={t('images.upload')}
                  aria-label={t('images.upload')}
                >
                  <Plus className="size-3.5" />
                  <span>{t('images.upload')}</span>
                </button>
                {onOpenGalleryPicker ? (
                  <button
                    type="button"
                    onClick={onOpenGalleryPicker}
                    className="studio-ref-add"
                    title={t('imageStudioPortal.fromGallery')}
                    aria-label={t('imageStudioPortal.fromGallery')}
                  >
                    <FolderOpen className="size-3.5" />
                    <span>{t('imageStudioPortal.fromGalleryShort')}</span>
                  </button>
                ) : null}
              </>
            ) : null}
          </div>
        )}
      </div>
    </div>
  )
}

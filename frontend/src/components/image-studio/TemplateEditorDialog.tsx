import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { LayoutTemplate, Loader2, Save } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { ModelTierSelector } from './ModelTierSelector'
import { AspectRatioGrid } from './AspectRatioGrid'
import { StylePresetGrid } from './StylePresetGrid'
import {
  aspectFromSize,
  imageQualityOptions,
  normalizeImageQualityForModel,
  sizeForAspect,
} from '@/lib/imageStudioModels'

export type TemplateEditorDraft = {
  id: number | null
  name: string
  tags: string
  prompt: string
  model: string
  size: string
  quality: string
  outputFormat: string
  background: string
  style: string
}

const FORMAT_OPTIONS = [
  { label: 'PNG', value: 'png' },
  { label: 'WebP', value: 'webp' },
  { label: 'JPEG', value: 'jpeg' },
]

export function TemplateEditorDialog({
  open,
  draft,
  saving,
  onClose,
  onChange,
  onSave,
  onApplyStylePreset,
}: {
  open: boolean
  draft: TemplateEditorDraft
  saving: boolean
  onClose: () => void
  onChange: (patch: Partial<TemplateEditorDraft>) => void
  onSave: () => void
  onApplyStylePreset: () => void
}) {
  const { t } = useTranslation()
  const editing = Boolean(draft.id)
  const backgroundOptions = useMemo(
    () => [
      { label: t('images.backgroundOptions.auto'), value: 'auto' },
      { label: t('images.backgroundOptions.opaque'), value: 'opaque' },
      { label: t('images.backgroundOptions.transparent'), value: 'transparent' },
    ],
    [t],
  )

  const changeModel = (value: string) => {
    onChange({
      model: value,
      size: sizeForAspect(value, aspectFromSize(draft.size)),
      quality: normalizeImageQualityForModel(draft.quality, value),
    })
  }

  return (
    <Dialog open={open} onOpenChange={nextOpen => { if (!nextOpen && !saving) onClose() }}>
      <DialogContent className="!flex max-h-[calc(100dvh-1rem)] !w-[min(1000px,calc(100vw-1rem))] !max-w-none flex-col gap-0 overflow-hidden p-0 sm:p-0">
        <DialogHeader className="border-b border-border bg-muted/20 px-5 py-4 pr-12">
          <DialogTitle className="flex items-center gap-2 text-[15px]">
            <span className="flex size-7 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20">
              <LayoutTemplate className="size-4" />
            </span>
            {editing ? t('images.editTemplate') : t('images.createTemplate')}
          </DialogTitle>
          <DialogDescription>{t('images.templateDialogDesc')}</DialogDescription>
        </DialogHeader>

        <div className="grid min-h-0 flex-1 gap-5 overflow-y-auto p-5 lg:grid-cols-[minmax(0,1fr)_344px]">
          <main className="space-y-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <EditorField label={t('images.templateName')}>
                <Input
                  value={draft.name}
                  onChange={e => onChange({ name: e.target.value })}
                  placeholder={t('images.templateName')}
                />
              </EditorField>
              <EditorField label={t('images.templateTags')}>
                <Input
                  value={draft.tags}
                  onChange={e => onChange({ tags: e.target.value })}
                  placeholder={t('images.templateTags')}
                />
              </EditorField>
            </div>

            <div>
              <div className="studio-field-heading">
                <label htmlFor="template-editor-prompt">{t('images.prompt')}</label>
                <span className="tabular-nums">{t('images.promptChars', { count: draft.prompt.length })}</span>
              </div>
              <div className="studio-prompt-editor">
                <textarea
                  id="template-editor-prompt"
                  value={draft.prompt}
                  onChange={e => onChange({ prompt: e.target.value })}
                  onKeyDown={e => {
                    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                      e.preventDefault()
                      if (!saving && draft.prompt.trim()) onSave()
                    }
                  }}
                  className="!min-h-[250px]"
                  placeholder={t('images.promptPlaceholder')}
                />
                <div className="studio-prompt-footer">
                  <span>{t('images.collections.editorPromptHint')}</span>
                  <kbd>⌘ / Ctrl + S</kbd>
                </div>
              </div>
            </div>

            <StylePresetGrid
              value={draft.style}
              onChange={value => onChange({ style: value })}
              onApply={onApplyStylePreset}
              studio
            />
          </main>

          <aside className="space-y-4 rounded-2xl border border-border/80 bg-muted/20 p-4">
            <div>
              <h3 className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                {t('images.templateDetails')}
              </h3>
              <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                {t('images.newTemplateHint')}
              </p>
            </div>

            <ModelTierSelector value={draft.model} onChange={changeModel} />
            <AspectRatioGrid
              model={draft.model}
              size={draft.size}
              onChange={size => onChange({ size })}
            />

            <div className="grid grid-cols-2 gap-3 border-t border-border/70 pt-3">
              <EditorField label={t('images.quality')}>
                <Select
                  value={draft.quality}
                  onValueChange={value => onChange({ quality: value })}
                  options={imageQualityOptions(draft.model).map(option => ({
                    ...option,
                    label: t(`images.workspace.quality.${option.value}`, { defaultValue: option.label }),
                  }))}
                  compact
                />
              </EditorField>
              <EditorField label={t('images.format')}>
                <Select
                  value={draft.outputFormat}
                  onValueChange={value => onChange({ outputFormat: value })}
                  options={FORMAT_OPTIONS}
                  compact
                />
              </EditorField>
              <div className="col-span-2">
                <EditorField label={t('images.background')}>
                  <Select
                    value={draft.background}
                    onValueChange={value => onChange({ background: value })}
                    options={backgroundOptions}
                    compact
                  />
                </EditorField>
              </div>
              <div className="col-span-2">
                <EditorField label={t('images.style')}>
                  <Input
                    value={draft.style}
                    onChange={e => onChange({ style: e.target.value })}
                    placeholder={t('images.stylePlaceholder')}
                  />
                </EditorField>
              </div>
            </div>
          </aside>
        </div>

        <DialogFooter className="border-t border-border bg-muted/15 px-5 py-3.5">
          <Button variant="outline" disabled={saving} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button disabled={saving || !draft.prompt.trim()} onClick={onSave}>
            {saving ? <Loader2 className="size-4 animate-spin" /> : <Save className="size-4" />}
            {editing ? t('images.updateTemplate') : t('images.saveTemplate')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function EditorField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block space-y-1.5">
      <span className="text-xs font-semibold text-muted-foreground">{label}</span>
      {children}
    </label>
  )
}

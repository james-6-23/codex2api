import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { LayoutTemplate, Loader2, Save, Search, Star, X } from 'lucide-react'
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
import { IMAGE_STYLE_PRESETS } from '@/lib/imageStudioModels'
import { STYLE_PRESET_ICONS } from './StylePresetGrid'
import { cn } from '@/lib/utils'
import type { ImagePromptTemplate } from '@/types'

export function QuickTemplatePicker({
  templates,
  selectedId,
  onSelect,
  onClear,
}: {
  templates: ImagePromptTemplate[]
  selectedId: number | null
  onSelect: (template: ImagePromptTemplate) => void
  onClear: () => void
}) {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    const sorted = [...templates].sort((a, b) => Number(b.favorite) - Number(a.favorite) || b.usage_count - a.usage_count)
    if (!q) return sorted.slice(0, 12)
    return sorted.filter(item =>
      [item.name, item.prompt, item.model, ...item.tags].join(' ').toLowerCase().includes(q),
    )
  }, [query, templates])

  return (
    <div id="studio-template-picker" className="studio-quick-template-panel animate-image-studio-fade-in">
      <div className="studio-quick-template-search">
        <Search className="size-3.5 text-muted-foreground" aria-hidden="true" />
        <input
          type="search"
          value={query}
          onChange={e => setQuery(e.target.value)}
          placeholder={t('images.searchTemplates')}
          aria-label={t('images.searchTemplates')}
        />
        {query ? (
          <button type="button" onClick={() => setQuery('')} aria-label={t('images.collections.clearSearch')}>
            <X className="size-3" />
          </button>
        ) : null}
        {selectedId ? (
          <button
            type="button"
            className="text-[10.5px] font-medium text-muted-foreground hover:text-foreground"
            onClick={onClear}
          >
            {t('images.clearSelection')}
          </button>
        ) : null}
      </div>

      <div className="studio-quick-template-list">
        {filtered.length === 0 ? (
          <div className="py-5 text-center text-xs text-muted-foreground">
            {templates.length === 0 ? t('images.noTemplates') : t('images.collections.noMatches')}
          </div>
        ) : (
          filtered.map(template => {
            const preset = IMAGE_STYLE_PRESETS.find(item => item.value === template.style?.trim())
            const Icon = preset ? STYLE_PRESET_ICONS[preset.id] : LayoutTemplate
            const active = selectedId === template.id
            return (
              <button
                key={template.id}
                type="button"
                className={cn('studio-quick-template-item', active && 'is-active')}
                onClick={() => onSelect(template)}
              >
                <span className="studio-quick-template-icon">
                  <Icon className="size-3.5" />
                </span>
                <span className="min-w-0 flex-1 text-left">
                  <span className="flex items-center gap-1.5">
                    <span className="truncate text-xs font-semibold text-foreground">
                      {template.name || t('images.untitledTemplate')}
                    </span>
                    {template.favorite ? (
                      <Star className="size-3 shrink-0 fill-amber-400 text-amber-500" />
                    ) : null}
                  </span>
                  <span className="mt-0.5 block truncate text-[11px] text-muted-foreground">
                    {template.prompt}
                  </span>
                </span>
              </button>
            )
          })
        )}
      </div>
    </div>
  )
}

export function SaveTemplateDialog({
  open,
  prompt,
  model,
  size,
  name,
  tags,
  saving,
  onNameChange,
  onTagsChange,
  onClose,
  onSave,
}: {
  open: boolean
  prompt: string
  model: string
  size: string
  name: string
  tags: string
  saving: boolean
  onNameChange: (value: string) => void
  onTagsChange: (value: string) => void
  onClose: () => void
  onSave: () => void
}) {
  const { t } = useTranslation()

  return (
    <Dialog open={open} onOpenChange={next => { if (!next && !saving) onClose() }}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className="flex size-7 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20">
              <Save className="size-4" />
            </span>
            {t('images.saveAsTemplate')}
          </DialogTitle>
          <DialogDescription>{t('images.workspace.saveTemplateDialogDesc')}</DialogDescription>
        </DialogHeader>

        <div className="space-y-3 py-1">
          <label className="block space-y-1.5">
            <span className="text-xs font-semibold text-muted-foreground">{t('images.templateName')}</span>
            <Input
              autoFocus
              value={name}
              onChange={e => onNameChange(e.target.value)}
              placeholder={prompt.trim().slice(0, 28) || t('images.templateName')}
            />
          </label>
          <label className="block space-y-1.5">
            <span className="text-xs font-semibold text-muted-foreground">{t('images.templateTags')}</span>
            <Input
              value={tags}
              onChange={e => onTagsChange(e.target.value)}
              placeholder={t('images.templateTags')}
            />
          </label>
          <div className="rounded-xl border border-border/75 bg-muted/30 p-3">
            <div className="mb-1.5 flex items-center justify-between text-[10.5px] text-muted-foreground">
              <span className="font-semibold">{t('images.prompt')}</span>
              <span className="font-mono">
                {model} · {size === 'auto' ? 'Auto' : size}
              </span>
            </div>
            <p className="line-clamp-3 text-xs leading-relaxed text-foreground/85">{prompt}</p>
          </div>
        </div>

        <DialogFooter>
          <Button type="button" variant="outline" disabled={saving} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="button" disabled={saving || !prompt.trim()} onClick={onSave}>
            {saving ? <Loader2 className="size-3.5 animate-spin" /> : <Save className="size-3.5" />}
            {t('images.saveTemplate')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

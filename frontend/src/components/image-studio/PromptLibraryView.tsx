import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  ArrowUpRight,
  BookmarkPlus,
  ChevronDown,
  Copy,
  CopyPlus,
  FolderOpen,
  Grid2X2,
  LayoutList,
  LayoutTemplate,
  Loader2,
  Pencil,
  Plus,
  RefreshCcw,
  Search,
  Sparkles,
  Star,
  Tag,
  Trash2,
  Wand2,
  X,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Select } from '@/components/ui/select'
import { StudioArtwork, type StudioScene } from './StudioArtwork'
import {
  StudioCollectionEmpty,
  StudioCollectionLoading,
  StudioCollectionSearch,
} from './StudioCollectionChrome'
import { STYLE_PRESET_ICONS } from './StylePresetGrid'
import { IMAGE_STYLE_PRESETS } from '@/lib/imageStudioModels'
import type { ImageTemplateSort } from '@/lib/imageStudioCollections'
import { formatBeijingTime, formatRelativeTime } from '@/utils/time'
import { cn } from '@/lib/utils'
import type { ImagePromptTemplate } from '@/types'

export type PromptStarter = {
  readonly id: StudioScene
  readonly styleID: (typeof IMAGE_STYLE_PRESETS)[number]['id']
  readonly size: string
  readonly ratioLabel: string
}

export function PromptLibraryView({
  templates,
  filteredTemplates,
  allTags,
  loading,
  selectedTemplateId,
  templateSearch,
  selectedTag,
  favoritesOnly,
  templateSort,
  starters,
  importingStarters,
  savingStarterID,
  onSearchChange,
  onTagChange,
  onFavoritesOnlyChange,
  onSortChange,
  onResetFilters,
  onNewTemplate,
  onOpenStarter,
  onUseStarter,
  onSaveStarter,
  onImportAllStarters,
  onApply,
  onFavorite,
  onEdit,
  onDuplicate,
  onCopyPrompt,
  onDelete,
}: {
  templates: ImagePromptTemplate[]
  filteredTemplates: ImagePromptTemplate[]
  allTags: string[]
  loading: boolean
  selectedTemplateId: number | null
  templateSearch: string
  selectedTag: string
  favoritesOnly: boolean
  templateSort: ImageTemplateSort
  starters: readonly PromptStarter[]
  importingStarters: boolean
  savingStarterID: string | null
  onSearchChange: (value: string) => void
  onTagChange: (tag: string) => void
  onFavoritesOnlyChange: (value: boolean) => void
  onSortChange: (sort: ImageTemplateSort) => void
  onResetFilters: () => void
  onNewTemplate: () => void
  onOpenStarter: (starter: PromptStarter) => void
  onUseStarter: (starter: PromptStarter) => void
  onSaveStarter: (starter: PromptStarter) => void
  onImportAllStarters: () => void
  onApply: (template: ImagePromptTemplate) => void
  onFavorite: (template: ImagePromptTemplate) => void
  onEdit: (template: ImagePromptTemplate) => void
  onDuplicate: (template: ImagePromptTemplate) => void
  onCopyPrompt: (text: string) => void
  onDelete: (template: ImagePromptTemplate) => void
}) {
  const { t } = useTranslation()
  const [viewMode, setViewMode] = useState<'grid' | 'list'>('grid')
  const [startersDrawerOpen, setStartersDrawerOpen] = useState(false)
  const favoriteCount = templates.filter(item => item.favorite).length
  const filtersActive = Boolean(templateSearch.trim() || selectedTag || favoritesOnly)

  const tagCount = (tag: string) =>
    templates.filter(template =>
      template.tags.some(item => item.normalize('NFKC').trim().toLowerCase() === tag.normalize('NFKC').toLowerCase()),
    ).length

  const filteredStarters = templateSearch.trim()
    ? starters.filter(starter => {
        const q = templateSearch.trim().toLowerCase()
        const hay = [
          t(`images.workspace.starters.${starter.id}.title`),
          t(`images.workspace.starters.${starter.id}.subtitle`),
          t(`images.workspace.starters.${starter.id}.prompt`),
          t(`images.stylePreset.${starter.styleID}`),
        ]
          .join(' ')
          .toLowerCase()
        return hay.includes(q)
      })
    : starters

  const renderStarterGrid = (items: readonly PromptStarter[]) => (
    <div className="studio-starter-showcase-grid">
      {items.map(starter => {
        const preset = IMAGE_STYLE_PRESETS.find(item => item.id === starter.styleID)
        const Icon = preset ? STYLE_PRESET_ICONS[preset.id] : Sparkles
        const savingThis = savingStarterID === starter.id
        return (
          <article key={starter.id} className="studio-starter-showcase group">
            <button
              type="button"
              className="studio-starter-cover"
              onClick={() => onOpenStarter(starter)}
              aria-label={t('images.collections.editStarter')}
            >
              <StudioArtwork scene={starter.id} className="size-full" />
              <span className="studio-starter-style-pill">
                <Icon className="size-3" />
                {preset ? t(`images.stylePreset.${preset.id}`) : ''}
              </span>
              <span className="studio-starter-ratio-pill">{starter.ratioLabel}</span>
            </button>
            <div className="studio-starter-content">
              <button
                type="button"
                className="text-left"
                onClick={() => onOpenStarter(starter)}
              >
                <div className="studio-starter-title-row">
                  <strong>{t(`images.workspace.starters.${starter.id}.title`)}</strong>
                  <span>{t(`images.workspace.starters.${starter.id}.subtitle`)}</span>
                </div>
                <p className="line-clamp-2">{t(`images.workspace.starters.${starter.id}.prompt`)}</p>
              </button>
              <div className="studio-starter-actions">
                <Button
                  size="xs"
                  variant="secondary"
                  className="flex-1 justify-between"
                  onClick={() => onUseStarter(starter)}
                >
                  <span className="inline-flex items-center gap-1.5">
                    <Wand2 className="size-3" />
                    {t('images.collections.useTemplate')}
                  </span>
                  <ArrowUpRight className="size-3" />
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  disabled={savingThis || importingStarters}
                  onClick={() => onSaveStarter(starter)}
                  title={t('images.collections.saveToLibrary')}
                >
                  {savingThis ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : (
                    <BookmarkPlus className="size-3" />
                  )}
                  <span>{t('images.collections.saveToLibrary')}</span>
                </Button>
                <Button
                  size="icon-xs"
                  variant="ghost"
                  onClick={() => onOpenStarter(starter)}
                  title={t('images.collections.editStarter')}
                  aria-label={t('images.collections.editStarter')}
                >
                  <Pencil className="size-3" />
                </Button>
              </div>
            </div>
          </article>
        )
      })}
    </div>
  )

  return (
    <section className="studio-collection studio-prompts-full">
      {/* Single Integrated Full-Width Command Bar (zero wasted whitespace) */}
      <div className="studio-prompts-command-bar">
        <div className="studio-prompts-command-row">
          <div className="studio-prompts-scope" role="group" aria-label={t('images.collections.myLibrary')}>
            <button
              type="button"
              aria-pressed={!favoritesOnly && !selectedTag}
              onClick={() => {
                onFavoritesOnlyChange(false)
                onTagChange('')
              }}
            >
              <FolderOpen className="size-3.5" />
              <span>{t('images.collections.allTemplates')}</span>
              <small>{templates.length}</small>
            </button>
            <button
              type="button"
              aria-pressed={favoritesOnly}
              onClick={() => {
                onFavoritesOnlyChange(true)
                onTagChange('')
              }}
            >
              <Star className="size-3.5" />
              <span>{t('images.collections.favorites')}</span>
              <small>{favoriteCount}</small>
            </button>
          </div>

          <StudioCollectionSearch
            value={templateSearch}
            onChange={onSearchChange}
            placeholder={t('images.searchTemplates')}
          />

          <div className="studio-prompts-command-actions">
            <label className="studio-collection-sort">
              <span className="sr-only">{t('images.collections.sortTemplates')}</span>
              <Select
                value={templateSort}
                onValueChange={value => onSortChange(value as ImageTemplateSort)}
                options={['updated', 'used', 'name'].map(value => ({
                  value,
                  label: t(`images.collections.sort.${value}`),
                }))}
                compact
              />
            </label>
            <div className="studio-layout-switch" role="group" aria-label={t('images.collections.viewMode')}>
              <button
                type="button"
                aria-pressed={viewMode === 'grid'}
                aria-label={t('images.collections.gridView')}
                title={t('images.collections.gridView')}
                onClick={() => setViewMode('grid')}
              >
                <Grid2X2 className="size-3.5" />
              </button>
              <button
                type="button"
                aria-pressed={viewMode === 'list'}
                aria-label={t('images.collections.listView')}
                title={t('images.collections.listView')}
                onClick={() => setViewMode('list')}
              >
                <LayoutList className="size-3.5" />
              </button>
            </div>
            <Button size="sm" className="studio-prompts-cta" onClick={onNewTemplate}>
              <Plus className="size-3.5" />
              {t('images.newTemplate')}
            </Button>
          </div>
        </div>

        {/* Inline Tag Rail (only shown when tags exist) */}
        {allTags.length > 0 ? (
          <div className="studio-prompts-tag-rail" aria-label={t('images.collections.tags')}>
            <button
              type="button"
              className="studio-library-tag-chip"
              aria-pressed={!selectedTag}
              onClick={() => onTagChange('')}
            >
              <span>{t('common.all')}</span>
            </button>
            {allTags.map(tag => {
              const active = selectedTag === tag
              return (
                <button
                  key={tag}
                  type="button"
                  className="studio-library-tag-chip"
                  aria-pressed={active}
                  onClick={() => {
                    onTagChange(active ? '' : tag)
                    onFavoritesOnlyChange(false)
                  }}
                >
                  <Tag className="size-3 shrink-0 opacity-70" />
                  <span className="truncate">{tag}</span>
                  <small>{tagCount(tag)}</small>
                </button>
              )
            })}
            {filtersActive ? (
              <button type="button" className="studio-text-action ml-auto" onClick={onResetFilters}>
                <X className="size-3" />
                {t('images.collections.resetFilters')}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>

      {/* Content Area */}
      {loading ? (
        <StudioCollectionLoading />
      ) : filteredTemplates.length > 0 ? (
        <>
          {viewMode === 'grid' ? (
            <div className="studio-template-grid studio-template-grid-wide">
              {filteredTemplates.map(template => (
                <PromptTemplateCard
                  key={template.id}
                  template={template}
                  active={selectedTemplateId === template.id}
                  onApply={() => onApply(template)}
                  onFavorite={() => onFavorite(template)}
                  onEdit={() => onEdit(template)}
                  onDuplicate={() => onDuplicate(template)}
                  onCopyPrompt={() => onCopyPrompt(template.prompt)}
                  onTagClick={tag => {
                    onTagChange(selectedTag === tag ? '' : tag)
                    onFavoritesOnlyChange(false)
                  }}
                  onDelete={() => onDelete(template)}
                />
              ))}
              {!filtersActive ? (
                <button type="button" className="studio-template-add" onClick={onNewTemplate}>
                  <span>
                    <Plus className="size-5" />
                  </span>
                  <strong>{t('images.collections.addTemplate')}</strong>
                  <small>{t('images.collections.addTemplateHint')}</small>
                </button>
              ) : null}
            </div>
          ) : (
            <div className="studio-template-list">
              {filteredTemplates.map(template => (
                <PromptTemplateRow
                  key={template.id}
                  template={template}
                  active={selectedTemplateId === template.id}
                  onApply={() => onApply(template)}
                  onFavorite={() => onFavorite(template)}
                  onEdit={() => onEdit(template)}
                  onDuplicate={() => onDuplicate(template)}
                  onCopyPrompt={() => onCopyPrompt(template.prompt)}
                  onDelete={() => onDelete(template)}
                />
              ))}
            </div>
          )}

          {/* Collapsible Curated Starters Shelf when user already has templates */}
          <div className="studio-starters-shelf">
            <div className="studio-starters-shelf-head">
              <button
                type="button"
                className="studio-starters-shelf-toggle"
                aria-expanded={startersDrawerOpen}
                onClick={() => setStartersDrawerOpen(open => !open)}
              >
                <Sparkles className="size-3.5 text-primary" />
                <span>{t('images.collections.curatedShelfTitle', { count: starters.length })}</span>
                <ChevronDown className={cn('size-3.5 transition-transform', startersDrawerOpen && 'rotate-180')} />
              </button>
              {startersDrawerOpen ? (
                <Button
                  size="xs"
                  variant="outline"
                  disabled={importingStarters}
                  onClick={onImportAllStarters}
                >
                  {importingStarters ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : (
                    <BookmarkPlus className="size-3" />
                  )}
                  {t('images.collections.importStarters')}
                </Button>
              ) : null}
            </div>
            {startersDrawerOpen ? (
              <div className="mt-3 animate-image-studio-fade-in">
                {renderStarterGrid(starters)}
              </div>
            ) : null}
          </div>
        </>
      ) : filtersActive && templates.length > 0 ? (
        <StudioCollectionEmpty
          icon={Search}
          title={t('images.collections.noMatches')}
          description={t('images.collections.noTemplateMatches')}
        >
          <Button size="sm" variant="outline" onClick={onResetFilters}>
            <RefreshCcw className="size-3.5" />
            {t('images.collections.resetFilters')}
          </Button>
        </StudioCollectionEmpty>
      ) : (
        /* Full-Width 8-Card Curated Prompt Showcase (zero dead whitespace!) */
        <div className="studio-starters-showcase-wrap animate-image-studio-fade-in">
          <div className="studio-starters-strip">
            <div className="flex min-w-0 items-center gap-2.5">
              <span className="studio-onboarding-kicker">
                <Sparkles className="size-3" />
                {t('images.collections.starterKicker')}
              </span>
              <span className="truncate text-xs text-muted-foreground">
                {t('images.collections.starterBannerHint')}
              </span>
            </div>
            <Button
              size="xs"
              variant="outline"
              disabled={importingStarters}
              onClick={onImportAllStarters}
              className="shrink-0"
            >
              {importingStarters ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <BookmarkPlus className="size-3.5 text-primary" />
              )}
              {t('images.collections.importStarters')}
            </Button>
          </div>

          {filteredStarters.length > 0 ? (
            renderStarterGrid(filteredStarters)
          ) : (
            <StudioCollectionEmpty
              icon={Search}
              title={t('images.collections.noMatches')}
              description={t('images.collections.noTemplateMatches')}
            >
              <Button size="sm" variant="outline" onClick={onResetFilters}>
                <RefreshCcw className="size-3.5" />
                {t('images.collections.resetFilters')}
              </Button>
            </StudioCollectionEmpty>
          )}
        </div>
      )}
    </section>
  )
}

function PromptTemplateCard({
  template,
  active,
  onApply,
  onFavorite,
  onEdit,
  onDuplicate,
  onCopyPrompt,
  onTagClick,
  onDelete,
}: {
  template: ImagePromptTemplate
  active: boolean
  onApply: () => void
  onFavorite: () => void
  onEdit: () => void
  onDuplicate: () => void
  onCopyPrompt: () => void
  onTagClick: (tag: string) => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const preset = IMAGE_STYLE_PRESETS.find(item => item.value === template.style?.trim())
  const Icon = preset ? STYLE_PRESET_ICONS[preset.id] : LayoutTemplate

  return (
    <article className="studio-template-card" data-active={active}>
      <span
        className={cn('studio-template-accent-bar', preset ? preset.swatch : 'studio-template-accent-default')}
        aria-hidden="true"
      />
      <div className="studio-template-card-top">
        <div className="flex min-w-0 items-center gap-2">
          <span className={cn('studio-template-symbol', preset && preset.swatch)}>
            <Icon className="size-3.5" />
          </span>
          <span className="truncate text-[11px] font-medium text-muted-foreground">
            {preset ? t(`images.stylePreset.${preset.id}`) : t('images.collections.customTemplate')}
          </span>
        </div>
        <button
          type="button"
          className="studio-template-favorite"
          onClick={onFavorite}
          aria-label={t(template.favorite ? 'images.collections.removeFavorite' : 'images.favorite')}
          aria-pressed={template.favorite}
          title={t(template.favorite ? 'images.collections.removeFavorite' : 'images.favorite')}
        >
          <Star className="size-4" fill={template.favorite ? 'currentColor' : 'none'} />
        </button>
      </div>

      <div className="studio-template-body">
        <button type="button" className="studio-template-title-btn" onClick={onEdit} title={t('images.editTemplate')}>
          <h3 className="line-clamp-1">{template.name || t('images.untitledTemplate')}</h3>
        </button>
        <div className="studio-template-prompt-box group">
          <button type="button" className="w-full text-left" onClick={onEdit} title={t('images.editTemplate')}>
            <p className="line-clamp-3">{template.prompt}</p>
          </button>
          <button
            type="button"
            className="studio-template-copy-btn"
            onClick={e => {
              e.stopPropagation()
              onCopyPrompt()
            }}
            aria-label={t('images.copyPrompt')}
            title={t('images.copyPrompt')}
          >
            <Copy className="size-3" />
          </button>
        </div>
      </div>

      <div className="studio-template-tags">
        {template.tags.slice(0, 4).map(tag => (
          <button
            key={tag}
            type="button"
            className="studio-template-tag-pill"
            onClick={() => onTagClick(tag)}
            title={tag}
          >
            # {tag}
          </button>
        ))}
        {template.tags.length > 4 ? (
          <span className="studio-template-tag-more" title={template.tags.slice(4).join(', ')}>
            +{template.tags.length - 4}
          </span>
        ) : null}
        {template.tags.length === 0 ? (
          <span className="studio-template-tag-empty">{t('images.collections.untagged')}</span>
        ) : null}
      </div>

      <div className="studio-template-spec-row">
        <div className="studio-template-specs">
          <span>{template.model || 'gpt-image-2'}</span>
          {template.size ? <span>{template.size.replace('x', '×')}</span> : null}
          {template.output_format ? <span>{template.output_format.toUpperCase()}</span> : null}
        </div>
        <span className="studio-template-usage" title={formatBeijingTime(template.updated_at)}>
          {t('images.collections.templateUses', { count: template.usage_count })} · {formatRelativeTime(template.updated_at, { variant: 'compact' })}
        </span>
      </div>

      <div className="studio-template-footer">
        <Button size="sm" variant="secondary" onClick={onApply}>
          <Wand2 className="size-3.5" />
          <span>{t('images.collections.useTemplate')}</span>
          <ArrowUpRight className="size-3.5" />
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          onClick={onDuplicate}
          aria-label={t('images.collections.duplicateTemplate')}
          title={t('images.collections.duplicateTemplate')}
        >
          <CopyPlus className="size-3.5" />
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          onClick={onEdit}
          aria-label={t('images.editTemplate')}
          title={t('images.editTemplate')}
        >
          <Pencil className="size-3.5" />
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          className="text-muted-foreground hover:text-destructive"
          onClick={onDelete}
          aria-label={t('images.deleteTemplateTitle')}
          title={t('images.deleteTemplateTitle')}
        >
          <Trash2 className="size-3.5" />
        </Button>
      </div>
    </article>
  )
}

function PromptTemplateRow({
  template,
  active,
  onApply,
  onFavorite,
  onEdit,
  onDuplicate,
  onCopyPrompt,
  onDelete,
}: {
  template: ImagePromptTemplate
  active: boolean
  onApply: () => void
  onFavorite: () => void
  onEdit: () => void
  onDuplicate: () => void
  onCopyPrompt: () => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const preset = IMAGE_STYLE_PRESETS.find(item => item.value === template.style?.trim())
  const Icon = preset ? STYLE_PRESET_ICONS[preset.id] : LayoutTemplate

  return (
    <article className="studio-template-row" data-active={active}>
      <span className={cn('studio-template-symbol shrink-0', preset && preset.swatch)}>
        <Icon className="size-4" />
      </span>
      <button type="button" className="min-w-0 flex-1 text-left" onClick={onEdit}>
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="truncate text-[13.5px] font-semibold text-foreground">
            {template.name || t('images.untitledTemplate')}
          </h3>
          <span className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
            {template.model || 'gpt-image-2'}
          </span>
          {template.size ? (
            <span className="rounded-md border border-border/70 px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
              {template.size.replace('x', '×')}
            </span>
          ) : null}
        </div>
        <p className="mt-1 line-clamp-1 text-xs text-muted-foreground">{template.prompt}</p>
      </button>
      <div className="flex shrink-0 items-center gap-1">
        <button
          type="button"
          className="studio-template-favorite"
          onClick={onFavorite}
          aria-pressed={template.favorite}
          aria-label={t(template.favorite ? 'images.collections.removeFavorite' : 'images.favorite')}
        >
          <Star className="size-3.5" fill={template.favorite ? 'currentColor' : 'none'} />
        </button>
        <Button size="sm" variant="secondary" onClick={onApply}>
          <Wand2 className="size-3.5" />
          <span className="hidden sm:inline">{t('images.collections.useTemplate')}</span>
        </Button>
        <Button size="icon-sm" variant="ghost" onClick={onCopyPrompt} title={t('images.copyPrompt')} aria-label={t('images.copyPrompt')}>
          <Copy className="size-3.5" />
        </Button>
        <Button size="icon-sm" variant="ghost" onClick={onDuplicate} title={t('images.collections.duplicateTemplate')} aria-label={t('images.collections.duplicateTemplate')}>
          <CopyPlus className="size-3.5" />
        </Button>
        <Button size="icon-sm" variant="ghost" onClick={onEdit} title={t('images.editTemplate')} aria-label={t('images.editTemplate')}>
          <Pencil className="size-3.5" />
        </Button>
        <Button size="icon-sm" variant="ghost" className="text-muted-foreground hover:text-destructive" onClick={onDelete} title={t('images.deleteTemplateTitle')} aria-label={t('images.deleteTemplateTitle')}>
          <Trash2 className="size-3.5" />
        </Button>
      </div>
    </article>
  )
}

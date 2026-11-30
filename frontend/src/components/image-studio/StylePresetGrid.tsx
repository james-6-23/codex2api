import { useTranslation } from 'react-i18next'
import {
  Check,
  Clapperboard,
  LayoutTemplate,
  Monitor,
  Package,
  Palette,
  ShoppingBag,
  Sparkles,
  Sticker,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { IMAGE_STYLE_PRESETS, type ImageStylePresetId } from '@/lib/imageStudioModels'
import { cn } from '@/lib/utils'

export const STYLE_PRESET_ICONS: Record<ImageStylePresetId, LucideIcon> = {
  cinematic: Clapperboard,
  commerce: ShoppingBag,
  sticker: Sticker,
  toy: Package,
  icon: LayoutTemplate,
  poster: Palette,
  anime: Sparkles,
  wallpaper: Monitor,
}

export function StylePresetGrid({
  value,
  onChange,
  onApply,
  compact = false,
  studio = false,
}: {
  value: string
  onChange: (value: string) => void
  onApply?: () => void
  compact?: boolean
  studio?: boolean
}) {
  const { t } = useTranslation()

  const togglePreset = (presetValue: string) => {
    if (value.trim() === presetValue) {
      onChange('')
      return
    }
    onChange(presetValue)
    onApply?.()
  }

  return (
    <div className={cn('space-y-2', compact && 'space-y-1.5')}>
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-muted-foreground">
          <Sparkles className="size-3.5 text-primary/80" />
          {t('images.stylePresets')}
        </div>
        {value.trim() ? (
          <button
            type="button"
            className="text-[11px] font-medium text-muted-foreground transition hover:text-foreground"
            onClick={() => onChange('')}
          >
            {t('images.clearStyle')}
          </button>
        ) : null}
      </div>
      <div
        className={cn(
          studio
            ? 'studio-style-grid'
            : 'flex gap-2 overflow-x-auto pb-1 [-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden',
          !studio && (compact ? 'snap-x snap-mandatory' : 'sm:flex-wrap sm:overflow-visible sm:pb-0'),
        )}
      >
        {IMAGE_STYLE_PRESETS.map(preset => {
          const active = value.trim() === preset.value
          const Icon = STYLE_PRESET_ICONS[preset.id]
          return (
            <button
              key={preset.id}
              type="button"
              onClick={() => togglePreset(preset.value)}
              aria-pressed={active}
              className={cn(
                'studio-style-card group',
                !studio && 'w-[84px] shrink-0 snap-start',
              )}
            >
              <span className={cn('studio-style-swatch', preset.swatch)}>
                <Icon className="relative size-4 transition-transform duration-200 group-hover:scale-110" strokeWidth={1.75} />
                {active ? (
                  <span className="studio-style-check" aria-hidden="true">
                    <Check className="size-2.5" strokeWidth={3} />
                  </span>
                ) : null}
              </span>
              <span className="studio-style-name">
                {t(`images.stylePreset.${preset.id}`)}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}

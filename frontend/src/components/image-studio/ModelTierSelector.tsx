import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Sparkles } from 'lucide-react'
import { Select } from '@/components/ui/select'
import {
  IMAGE_BASE_MODELS,
  IMAGE_SIZE_TIERS,
  composeImageModelTier,
  splitImageModelTier,
  type ImageSizeTier,
} from '@/lib/imageStudioModels'

export function ModelTierSelector({
  value,
  onChange,
  priceBadge,
  label,
}: {
  value: string
  onChange: (nextModel: string) => void
  priceBadge?: string | null
  label?: string
}) {
  const { t } = useTranslation()
  const { baseModel, tier } = useMemo(() => splitImageModelTier(value), [value])

  const baseOptions = useMemo(() => {
    const known = IMAGE_BASE_MODELS.map(item => ({ label: item, value: item }))
    if (known.some(opt => opt.value === baseModel)) return known
    return [{ label: baseModel, value: baseModel }, ...known]
  }, [baseModel])

  const handleBaseChange = (nextBase: string) => {
    onChange(composeImageModelTier(nextBase, tier))
  }

  const handleTierChange = (nextTier: ImageSizeTier) => {
    if (nextTier === tier) return
    onChange(composeImageModelTier(baseModel, nextTier))
  }

  return (
    <div className="studio-model-tier">
      <div className="studio-field-heading">
        <div>{label || t('images.model')}</div>
        {priceBadge ? (
          <span className="studio-inline-price" title={priceBadge}>
            <Sparkles className="size-3 text-primary" />
            {priceBadge}
          </span>
        ) : (
          <span className="font-mono uppercase">{tier}</span>
        )}
      </div>
      <div className="studio-model-tier-row">
        <div className="min-w-0 flex-1">
          <Select value={baseModel} onValueChange={handleBaseChange} options={baseOptions} compact />
        </div>
        <div
          className="studio-tier-switch"
          role="group"
          aria-label={t('images.workspace.resolutionTier')}
        >
          {IMAGE_SIZE_TIERS.map(item => {
            const active = tier === item
            return (
              <button
                key={item}
                type="button"
                aria-pressed={active}
                onClick={() => handleTierChange(item)}
                title={t(`images.workspace.tierHint.${item}`)}
              >
                {item.toUpperCase()}
              </button>
            )
          })}
        </div>
      </div>
    </div>
  )
}

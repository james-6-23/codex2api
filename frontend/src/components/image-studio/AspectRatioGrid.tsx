import { useTranslation } from 'react-i18next'
import { Sparkles } from 'lucide-react'
import {
  ASPECT_RATIO_IDS,
  aspectFromSize,
  sizeForAspect,
  type AspectRatioId,
} from '@/lib/imageStudioModels'

function AspectGlyph({ aspect }: { aspect: AspectRatioId }) {
  if (aspect === 'auto') {
    return <Sparkles className="size-4" strokeWidth={1.7} aria-hidden="true" />
  }
  const dims =
    aspect === '1:1'
      ? { width: 15, height: 15 }
      : aspect === '16:9'
        ? { width: 20, height: 12 }
        : { width: 12, height: 20 }
  return (
    <span className="studio-aspect-glyph-box" aria-hidden="true">
      <span
        className="studio-aspect-frame"
        style={{ width: `${dims.width}px`, height: `${dims.height}px` }}
      />
    </span>
  )
}

export function AspectRatioGrid({
  model,
  size,
  onChange,
  label,
  adaptiveLabel,
}: {
  model: string
  size: string
  onChange: (nextSize: string) => void
  label?: string
  adaptiveLabel?: string
}) {
  const { t } = useTranslation()
  const selectedAspect = aspectFromSize(size)

  return (
    <div>
      <div className="studio-field-heading">
        <div>{label || t('images.aspectRatio')}</div>
        <span className="font-mono">
          {size === 'auto'
            ? adaptiveLabel || t('images.workspace.adaptiveSize')
            : size.replace('x', ' × ')}
        </span>
      </div>
      <div className="studio-ratios" role="group" aria-label={label || t('images.aspectRatio')}>
        {ASPECT_RATIO_IDS.map(aspect => {
          const aspectKey =
            aspect === '1:1'
              ? 'square'
              : aspect === '16:9'
                ? 'landscape'
                : aspect === '9:16'
                  ? 'portrait'
                  : 'auto'
          const aspectLabel = t(`images.aspect.${aspectKey}`)
          return (
            <button
              key={aspect}
              type="button"
              aria-pressed={selectedAspect === aspect}
              onClick={() => onChange(sizeForAspect(model, aspect))}
            >
              <AspectGlyph aspect={aspect} />
              <span>{aspectLabel}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}

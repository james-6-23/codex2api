export const IMAGE_BASE_MODELS = [
  'gpt-image-2.6-flare',
  'gpt-image-2.6-sunburst',
  'gpt-image-2.6',
  'gpt-image-2.5-flare',
  'gpt-image-2.5-sunburst',
  'gpt-image-2',
] as const

export const IMAGE_SIZE_TIERS = ['1k', '2k', '4k'] as const
export type ImageSizeTier = (typeof IMAGE_SIZE_TIERS)[number]

export const IMAGE_MODELS = IMAGE_BASE_MODELS.flatMap(model =>
  ['', '-2k', '-4k'].map(suffix => ({ label: model + suffix, value: model + suffix })),
)

export const IMAGE_SIZE_OPTIONS = [
  { label: 'Auto', value: 'auto' },
  { label: '1024x1024', value: '1024x1024' },
  { label: '1536x864', value: '1536x864' },
  { label: '864x1536', value: '864x1536' },
  { label: '2048x2048', value: '2048x2048' },
  { label: '2560x1440', value: '2560x1440' },
  { label: '1440x2560', value: '1440x2560' },
  { label: '3840x2160', value: '3840x2160' },
  { label: '2160x3840', value: '2160x3840' },
  { label: '2880x2880', value: '2880x2880' },
] as const

const SIZE_2K_VALUES = new Set(['auto', '2048x2048', '2560x1440', '1440x2560'])
const SIZE_4K_VALUES = new Set(['auto', '3840x2160', '2160x3840', '2880x2880'])

export const ASPECT_RATIO_IDS = ['auto', '1:1', '16:9', '9:16'] as const
export type AspectRatioId = (typeof ASPECT_RATIO_IDS)[number]

const ASPECT_RATIO_SIZE_MAP: Record<ImageSizeTier, Record<Exclude<AspectRatioId, 'auto'>, string>> = {
  '1k': {
    '1:1': '1024x1024',
    '16:9': '1536x864',
    '9:16': '864x1536',
  },
  '2k': {
    '1:1': '2048x2048',
    '16:9': '2560x1440',
    '9:16': '1440x2560',
  },
  '4k': {
    '1:1': '2880x2880',
    '16:9': '3840x2160',
    '9:16': '2160x3840',
  },
}

const SIZE_TO_ASPECT: Record<string, AspectRatioId> = {
  auto: 'auto',
  '1024x1024': '1:1',
  '2048x2048': '1:1',
  '2880x2880': '1:1',
  '1536x864': '16:9',
  '2560x1440': '16:9',
  '3840x2160': '16:9',
  '864x1536': '9:16',
  '1440x2560': '9:16',
  '2160x3840': '9:16',
}

export function imageSizeTierForModel(model: string): ImageSizeTier {
  const lower = model.trim().toLowerCase()
  if (lower.endsWith('-4k')) return '4k'
  if (lower.endsWith('-2k')) return '2k'
  return '1k'
}

export function splitImageModelTier(model: string): { baseModel: string; tier: ImageSizeTier } {
  const trimmed = model.trim() || 'gpt-image-2'
  const lower = trimmed.toLowerCase()
  if (lower.endsWith('-4k')) {
    return { baseModel: trimmed.slice(0, -3) || 'gpt-image-2', tier: '4k' }
  }
  if (lower.endsWith('-2k')) {
    return { baseModel: trimmed.slice(0, -3) || 'gpt-image-2', tier: '2k' }
  }
  return { baseModel: trimmed, tier: '1k' }
}

export function composeImageModelTier(baseModel: string, tier: ImageSizeTier): string {
  const cleanBase = splitImageModelTier(baseModel).baseModel
  if (tier === '1k') return cleanBase
  return `${cleanBase}-${tier}`
}

export function isImage25Model(model: string): boolean {
  return /^(gpt-image-2\.[56]-(?:flare|sunburst)|gpt-image-2\.6)(-\d{4}-\d{2}-\d{2})?$/.test(
    model.trim().toLowerCase().replace(/-(2k|4k)$/, ''),
  )
}

export function imageQualityOptions(model: string) {
  const values = ['auto', 'low', 'medium', 'high']
  if (isImage25Model(model)) values.push('xhigh', 'max')
  return values.map(value => ({ label: value === 'auto' ? 'Auto' : value, value }))
}

// 仅调整工作台的模型切换；公共 API 保留调用方显式传入的质量。
export function normalizeImageQualityForModel(quality: string, model: string): string {
  return (quality === 'xhigh' || quality === 'max') && !isImage25Model(model) ? 'high' : quality
}

export function sizeOptionsForModel(model: string) {
  switch (imageSizeTierForModel(model)) {
    case '2k':
      return IMAGE_SIZE_OPTIONS.filter(option => SIZE_2K_VALUES.has(option.value))
    case '4k':
      return IMAGE_SIZE_OPTIONS.filter(option => SIZE_4K_VALUES.has(option.value))
    default:
      return [...IMAGE_SIZE_OPTIONS]
  }
}

export function aspectFromSize(size?: string): AspectRatioId {
  const normalized = (size || '').trim().toLowerCase().replace(/\s*×\s*/g, 'x') || 'auto'
  return SIZE_TO_ASPECT[normalized] ?? 'auto'
}

export function sizeForAspect(model: string, aspect: AspectRatioId): string {
  if (aspect === 'auto') return 'auto'
  return ASPECT_RATIO_SIZE_MAP[imageSizeTierForModel(model)][aspect]
}

export function normalizeImageSizeForModel(model: string, size?: string): string {
  const value = (size || '').trim() || 'auto'
  if (sizeOptionsForModel(model).some(option => option.value === value)) return value
  return sizeForAspect(model, aspectFromSize(value))
}

export function aspectRatioToCss(size?: string): string {
  const normalized = (size || '').trim().toLowerCase()
  const match = /^(\d+)\s*[x×]\s*(\d+)$/.exec(normalized)
  if (match) {
    const w = Number(match[1])
    const h = Number(match[2])
    if (w > 0 && h > 0) return `${w} / ${h}`
  }
  switch (aspectFromSize(size)) {
    case '1:1':
      return '1 / 1'
    case '16:9':
      return '16 / 9'
    case '9:16':
      return '9 / 16'
    default:
      return '4 / 3'
  }
}

export const IMAGE_STYLE_PRESETS = [
  {
    id: 'cinematic',
    value: 'Cinematic realistic photography, natural light, subtle film grain, rich but controlled color grading, soft shadows, professional composition, high detail.',
    swatch: 'studio-swatch-cinematic',
  },
  {
    id: 'commerce',
    value: 'Clean commercial product photography, premium studio lighting, crisp edges, realistic materials, neutral background, catalog-ready composition, high detail.',
    swatch: 'studio-swatch-commerce',
  },
  {
    id: 'sticker',
    value: 'Cute sticker illustration, bold clean outline, simple readable shapes, vibrant colors, playful expression, isolated subject, transparent-background friendly.',
    swatch: 'studio-swatch-sticker',
  },
  {
    id: 'toy',
    value: 'Premium 3D designer toy style, soft rounded forms, glossy vinyl material, studio render lighting, collectible figure presentation, charming details.',
    swatch: 'studio-swatch-toy',
  },
  {
    id: 'icon',
    value: 'Modern flat vector icon style, geometric shapes, simple silhouette, balanced negative space, clean edges, limited color palette, app-icon ready.',
    swatch: 'studio-swatch-icon',
  },
  {
    id: 'poster',
    value: 'Vintage editorial poster style, bold typography space, textured print grain, strong focal composition, retro color palette, dramatic visual hierarchy.',
    swatch: 'studio-swatch-poster',
  },
  {
    id: 'anime',
    value: 'Polished anime illustration style, expressive character design, clean line art, soft cel shading, luminous color accents, detailed atmosphere.',
    swatch: 'studio-swatch-anime',
  },
  {
    id: 'wallpaper',
    value: 'Minimal premium wallpaper style, spacious composition, refined lighting, elegant color contrast, calm background depth, suitable for desktop or mobile wallpaper.',
    swatch: 'studio-swatch-wallpaper',
  },
] as const

export type ImageStylePresetId = (typeof IMAGE_STYLE_PRESETS)[number]['id']

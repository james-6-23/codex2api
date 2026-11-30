import type { ImageAsset } from '../types'

export function blobToDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result || ''))
    reader.onerror = () => reject(new Error('Failed to read image'))
    reader.readAsDataURL(blob)
  })
}

export function extractImageFilesFromClipboard(clipboardData: DataTransfer | null): File[] {
  if (!clipboardData) return []
  const files: File[] = []
  if (clipboardData.items?.length) {
    for (const item of Array.from(clipboardData.items)) {
      if (item.kind === 'file' && item.type.startsWith('image/')) {
        const file = item.getAsFile()
        if (file) files.push(file)
      }
    }
  }
  if (files.length === 0 && clipboardData.files?.length) {
    for (const file of Array.from(clipboardData.files)) {
      if (file.type.startsWith('image/')) files.push(file)
    }
  }
  return files
}

async function convertBlobToPNG(blob: Blob): Promise<Blob> {
  if (blob.type === 'image/png') return blob
  const url = URL.createObjectURL(blob)
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image()
      el.onload = () => resolve(el)
      el.onerror = () => reject(new Error('Failed to decode image'))
      el.src = url
    })
    const canvas = document.createElement('canvas')
    canvas.width = img.naturalWidth || img.width
    canvas.height = img.naturalHeight || img.height
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('Canvas unavailable')
    ctx.drawImage(img, 0, 0)
    const pngBlob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/png'))
    if (!pngBlob) throw new Error('Failed to encode PNG')
    return pngBlob
  } finally {
    URL.revokeObjectURL(url)
  }
}

export async function copyImageBlobToClipboard(blob: Blob): Promise<void> {
  if (typeof navigator === 'undefined' || !navigator.clipboard?.write || typeof ClipboardItem === 'undefined') {
    throw new Error('Clipboard image copy is not supported in this browser')
  }
  const pngBlob = await convertBlobToPNG(blob)
  await navigator.clipboard.write([new ClipboardItem({ 'image/png': pngBlob })])
}

export function assetResolution(asset: Pick<ImageAsset, 'actual_size' | 'width' | 'height' | 'requested_size'>): string {
  return asset.actual_size || (asset.width > 0 && asset.height > 0 ? `${asset.width}x${asset.height}` : asset.requested_size || '-')
}

export function imageAssetFormat(asset: Pick<ImageAsset, 'output_format' | 'mime_type'>): string {
  const outputFormat = asset.output_format?.trim()
  if (outputFormat) return outputFormat.toUpperCase()
  const mimeType = asset.mime_type?.trim()
  if (mimeType) return mimeType.replace(/^image\//i, '').toUpperCase()
  return '-'
}

export function resolveAssetAspectRatio(asset: Pick<ImageAsset, 'actual_size' | 'width' | 'height'>): number {
  const actualSize = /^(\d+)\s*[x×]\s*(\d+)$/i.exec(asset.actual_size?.trim() || '')
  const width = asset.width || Number(actualSize?.[1])
  const height = asset.height || Number(actualSize?.[2])
  return width > 0 && height > 0 ? width / height : 1
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '-'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(2)} MB`
}

export function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return '-'
  if (ms < 1000) return `${ms} ms`
  return `${(ms / 1000).toFixed(1)} s`
}

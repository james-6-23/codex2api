import test from 'node:test'
import assert from 'node:assert/strict'
import {
  IMAGE_MODELS,
  aspectFromSize,
  aspectRatioToCss,
  composeImageModelTier,
  imageQualityOptions,
  imageSizeTierForModel,
  normalizeImageQualityForModel,
  normalizeImageSizeForModel,
  sizeForAspect,
  sizeOptionsForModel,
  splitImageModelTier,
} from './imageStudioModels.ts'

test('2.5 and 2.6 snapshots and resolution aliases retain their quality when reused', () => {
  for (const model of [
    'gpt-image-2.5-flare',
    'gpt-image-2.5-sunburst-4k',
    'gpt-image-2.5-flare-2026-09-08-2k',
    'gpt-image-2.6-flare',
    'gpt-image-2.6-sunburst-4k',
    'gpt-image-2.6',
    'gpt-image-2.6-2k',
  ]) {
    assert.equal(normalizeImageQualityForModel('max', model), 'max')
    assert.ok(imageQualityOptions(model).some(option => option.value === 'xhigh'))
  }
  assert.ok(IMAGE_MODELS.some(option => option.value === 'gpt-image-2.5-sunburst-4k'))
  assert.ok(IMAGE_MODELS.some(option => option.value === 'gpt-image-2.6-sunburst-4k'))
  assert.ok(IMAGE_MODELS.some(option => option.value === 'gpt-image-2.6-flare-2k'))
  assert.ok(IMAGE_MODELS.some(option => option.value === 'gpt-image-2.6-4k'))
})

test('switching back to an older or unknown model normalizes only the new qualities', () => {
  for (const model of [
    'gpt-image-2',
    'gpt-image-2-4k',
    'gpt-image-2.50-flare',
    'gpt-image-2.5-unknown',
    'gpt-image-2.6-unknown',
  ]) {
    assert.equal(normalizeImageQualityForModel('max', model), 'high')
    assert.equal(normalizeImageQualityForModel('xhigh', model), 'high')
    assert.equal(normalizeImageQualityForModel('auto', model), 'auto')
    assert.ok(!imageQualityOptions(model).some(option => option.value === 'max'))
  }
})

test('splitImageModelTier and composeImageModelTier round-trip base models and tiers', () => {
  assert.deepEqual(splitImageModelTier('gpt-image-2.6-flare'), { baseModel: 'gpt-image-2.6-flare', tier: '1k' })
  assert.deepEqual(splitImageModelTier('gpt-image-2.6-flare-2k'), { baseModel: 'gpt-image-2.6-flare', tier: '2k' })
  assert.deepEqual(splitImageModelTier('gpt-image-2.6-sunburst-4k'), { baseModel: 'gpt-image-2.6-sunburst', tier: '4k' })
  assert.equal(composeImageModelTier('gpt-image-2.6-flare-2k', '4k'), 'gpt-image-2.6-flare-4k')
  assert.equal(composeImageModelTier('gpt-image-2.6-flare-4k', '1k'), 'gpt-image-2.6-flare')
  assert.equal(imageSizeTierForModel('gpt-image-2-4k'), '4k')
})

test('aspect ratio and resolution tiers map accurately across 1k, 2k, and 4k', () => {
  assert.equal(sizeForAspect('gpt-image-2.6', '16:9'), '1536x864')
  assert.equal(sizeForAspect('gpt-image-2.6-2k', '16:9'), '2560x1440')
  assert.equal(sizeForAspect('gpt-image-2.6-4k', '16:9'), '3840x2160')
  assert.equal(sizeForAspect('gpt-image-2.6-4k', '1:1'), '2880x2880')
  assert.equal(aspectFromSize('2560x1440'), '16:9')
  assert.equal(aspectFromSize('2160 × 3840'), '9:16')
  assert.equal(normalizeImageSizeForModel('gpt-image-2.6-4k', '1536x864'), '3840x2160')
  assert.equal(normalizeImageSizeForModel('gpt-image-2.6-2k', '1024x1024'), '2048x2048')
  assert.equal(sizeOptionsForModel('gpt-image-2.6-4k').length, 4)
  assert.equal(aspectRatioToCss('3840x2160'), '3840 / 2160')
  assert.equal(aspectRatioToCss('auto'), '4 / 3')
})

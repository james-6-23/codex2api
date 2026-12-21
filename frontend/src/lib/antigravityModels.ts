import type { AntigravityQuotaSnapshot } from '../types'

// Google API-key forms accept public Interactions model names. OAuth uses
// the separately synchronized Cloud Code catalog and its own fallback.
export const GOOGLE_INTERACTIONS_DEFAULT_MODELS = [
  'gemini-4-hydrogen', 'gemini-4-neon', 'gemini-4-carbon',
  'gemini-3.8-flash', 'gemini-3.5-flash-lite',
]

// Fallback only: account-synchronized model discovery takes precedence.
// These are public gateway IDs, never Cloud Code's private backing IDs.
// Claude is omitted: available Claude IDs differ per account and only the
// synchronized catalog knows them.
export const ANTIGRAVITY_DEFAULT_MODELS = [
  'gemini-4-hydrogen-low', 'gemini-4-hydrogen-medium', 'gemini-4-hydrogen-high', 'gemini-4-hydrogen-xhigh',
  'gemini-3.1-pro-low', 'gemini-3.1-pro-high',
  'gpt-oss-120b-medium',
]

// antigravityModelVersion 取 gemini-<major>.<minor>-… 里的数字版本;解析不出返回 0。
export function antigravityModelVersion(model: string): number {
  const match = /^gemini-(\d+(?:\.\d+)?)/.exec(model.trim().toLowerCase())
  return match ? Number.parseFloat(match[1]) : 0
}

// Google publishes disabled placeholders as model IDs. Derive their state from
// the current ID so a later catalog entry without this segment recovers normally.
export function isAntigravityDisabledModel(model: string): boolean {
  return /(?:^|[-_])disabled(?:[-_]|$)/i.test(model.trim())
}

// A projected catalog is the current admin model list, including models with
// unknown quota. Older snapshots lack it: only recover disabled placeholders
// from account.models so historical ordinary models do not reappear.
export function antigravityDisplayCatalogModels(
  models: readonly string[],
  quota?: AntigravityQuotaSnapshot | null,
): string[] {
  const catalog = Array.isArray(quota?.catalog_model_ids)
    ? quota.catalog_model_ids
    : models.filter(isAntigravityDisabledModel)
  return [...new Set(catalog.map(model => model.trim()).filter(Boolean))]
}

// A catalog refresh must also clear a previously selected disabled model.
export function resolveAntigravityTestModelSelection(models: readonly string[], current = ''): string {
  const available = models.filter(model => !isAntigravityDisabledModel(model))
  return available.includes(current) ? current : available[0] ?? ''
}

// 测连候选跟随最新已投影目录;有目录但没有额度的模型也允许测试。
// 旧快照没有 catalog_model_ids 时保留额度列表优先的规则,只从账号目录补
// disabled 占位供额度展示,不恢复历史普通模型。没有额度快照时才使用完整账号目录。
// 测连下拉跳过禁用占位和生图模型。首选依次为系统设置里该渠道的
// 测试模型、版本最新的 flash 低档(只有 Google API Key 账号还有)、
// gemini-4-hydrogen-low;与后端自动选模规则一致。
export function orderAntigravityTestModels(
  models: readonly string[],
  preferred = '',
  quota?: AntigravityQuotaSnapshot,
): string[] {
  const quotaModels = quota?.models
  const source = quotaModels == null ? models : Array.isArray(quotaModels)
    ? quotaModels.map((info) => {
      const record = info as unknown as Record<string, unknown>
      return ['model', 'model_id', 'modelId', 'name', 'id']
        .map((key) => record[key])
        .find((value): value is string => typeof value === 'string' && value.trim() !== '') ?? ''
    })
    : Object.keys(quotaModels)
  const catalog = antigravityDisplayCatalogModels(models, quota)
  const currentCatalog = new Set(catalog.map(model => model.toLowerCase()))
  const authoritativeCatalog = Array.isArray(quota?.catalog_model_ids)
  const candidates = [...source, ...catalog]
    .map((m) => m.trim())
    .filter((m) => m && !m.toLowerCase().includes('image') && !isAntigravityDisabledModel(m))
    .filter((m) => !authoritativeCatalog || currentCatalog.has(m.toLowerCase()))
  const available = [...new Set(candidates)]
  const configured = available.find((m) => m.toLowerCase() === preferred.trim().toLowerCase())
  let first = configured
  if (!first) {
    for (const m of available) {
      const lower = m.toLowerCase()
      if (!lower.includes('flash') || !lower.endsWith('-low')) continue
      if (!first || antigravityModelVersion(m) > antigravityModelVersion(first)) first = m
    }
  }
  // OAuth 账号不再公开 flash,改用所有套餐都有的最低思考档。
  if (!first) first = available.find((m) => m.toLowerCase() === 'gemini-4-hydrogen-low')
  if (!first) return available
  return [first, ...available.filter((m) => m !== first)]
}

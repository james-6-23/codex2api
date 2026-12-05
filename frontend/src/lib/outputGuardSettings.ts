export const KIB = 1024
export const MIB = 1024 * 1024
export const MIN_OUTPUT_GUARD_TOOL_BYTES = 16 * KIB
export const MAX_OUTPUT_GUARD_TOOL_BYTES = 4 * MIB
export const MIN_OUTPUT_GUARD_TOOL_DELTAS = 256
export const MAX_OUTPUT_GUARD_TOOL_DELTAS = 65536
export const MIN_OUTPUT_GUARD_CHANNEL_BYTES = 128 * KIB
export const MAX_OUTPUT_GUARD_CHANNEL_BYTES = 16 * MIB
export const MIN_OUTPUT_GUARD_REQUEST_BYTES = 256 * KIB
export const MAX_OUTPUT_GUARD_REQUEST_BYTES = 64 * MIB

export interface OutputGuardSettingsValues {
  output_guard_enabled: boolean
  output_guard_max_tool_argument_bytes: number
  output_guard_max_tool_argument_deltas: number
  output_guard_max_channel_bytes: number
  output_guard_max_request_bytes: number
}

export const DEFAULT_OUTPUT_GUARD_SETTINGS: OutputGuardSettingsValues = {
  output_guard_enabled: false,
  output_guard_max_tool_argument_bytes: 256 * KIB,
  output_guard_max_tool_argument_deltas: 4096,
  output_guard_max_channel_bytes: 2 * MIB,
  output_guard_max_request_bytes: 4 * MIB,
}

export const OUTPUT_GUARD_KEYS = [
  'output_guard_enabled',
  'output_guard_max_tool_argument_bytes',
  'output_guard_max_tool_argument_deltas',
  'output_guard_max_channel_bytes',
  'output_guard_max_request_bytes',
] as const

export function isOutputGuardKey(key: string): boolean {
  return OUTPUT_GUARD_KEYS.indexOf(key as (typeof OUTPUT_GUARD_KEYS)[number]) !== -1
}

/**
 * 整表单保存前剔除 guard 写入字段：guard 只允许走自动保存（按 key 打补丁）
 * 路径。整表单提交会把手动打开页面时读到的陈旧快照连同新一轮 generation
 * 一起上送，可能覆盖其他管理员刚改过、甚至刚关闭的 guard 配置。
 */
export function omitOutputGuardFields<T extends object>(settings: T): T {
  const payload = { ...settings }
  for (const key of OUTPUT_GUARD_KEYS) {
    Reflect.deleteProperty(payload, key)
  }
  return payload
}

/** 可选翻译函数；未提供时（如 node 测试环境）回退为中文文案。 */
export type OutputGuardTranslator = (key: string, options?: Record<string, unknown>) => string

function translateOr(
  translate: OutputGuardTranslator | undefined,
  key: string,
  fallback: string,
  options?: Record<string, unknown>,
): string {
  return translate ? translate(key, options) : fallback
}

export function validateOutputGuardHierarchy(settings: {
  output_guard_max_tool_argument_bytes: number
  output_guard_max_channel_bytes: number
  output_guard_max_request_bytes: number
}, translate?: OutputGuardTranslator): string | null {
  if (settings.output_guard_max_tool_argument_bytes > settings.output_guard_max_channel_bytes) {
    return translateOr(translate, 'settings.outputGuard.validation.toolGtChannel', '工具参数上限不能大于单通道上限 (tool <= channel)')
  }
  if (settings.output_guard_max_channel_bytes > settings.output_guard_max_request_bytes) {
    return translateOr(translate, 'settings.outputGuard.validation.channelGtRequest', '单通道上限不能大于单请求上限 (channel <= request)')
  }
  return null
}

export function validateOutputGuardRanges(settings: {
  output_guard_max_tool_argument_bytes?: number
  output_guard_max_tool_argument_deltas?: number
  output_guard_max_channel_bytes?: number
  output_guard_max_request_bytes?: number
}, translate?: OutputGuardTranslator): string | null {
  const tool = settings.output_guard_max_tool_argument_bytes
  if (tool !== undefined && (tool < MIN_OUTPUT_GUARD_TOOL_BYTES || tool > MAX_OUTPUT_GUARD_TOOL_BYTES)) {
    return translateOr(translate, 'settings.outputGuard.validation.toolBytesRange', `工具参数字节范围必须在 ${MIN_OUTPUT_GUARD_TOOL_BYTES} ~ ${MAX_OUTPUT_GUARD_TOOL_BYTES} 之间`, { min: MIN_OUTPUT_GUARD_TOOL_BYTES, max: MAX_OUTPUT_GUARD_TOOL_BYTES })
  }
  const deltas = settings.output_guard_max_tool_argument_deltas
  if (deltas !== undefined && (deltas < MIN_OUTPUT_GUARD_TOOL_DELTAS || deltas > MAX_OUTPUT_GUARD_TOOL_DELTAS)) {
    return translateOr(translate, 'settings.outputGuard.validation.toolDeltasRange', `工具 Delta 次数必须在 ${MIN_OUTPUT_GUARD_TOOL_DELTAS} ~ ${MAX_OUTPUT_GUARD_TOOL_DELTAS} 之间`, { min: MIN_OUTPUT_GUARD_TOOL_DELTAS, max: MAX_OUTPUT_GUARD_TOOL_DELTAS })
  }
  const channel = settings.output_guard_max_channel_bytes
  if (channel !== undefined && (channel < MIN_OUTPUT_GUARD_CHANNEL_BYTES || channel > MAX_OUTPUT_GUARD_CHANNEL_BYTES)) {
    return translateOr(translate, 'settings.outputGuard.validation.channelBytesRange', `单通道字节范围必须在 ${MIN_OUTPUT_GUARD_CHANNEL_BYTES} ~ ${MAX_OUTPUT_GUARD_CHANNEL_BYTES} 之间`, { min: MIN_OUTPUT_GUARD_CHANNEL_BYTES, max: MAX_OUTPUT_GUARD_CHANNEL_BYTES })
  }
  const request = settings.output_guard_max_request_bytes
  if (request !== undefined && (request < MIN_OUTPUT_GUARD_REQUEST_BYTES || request > MAX_OUTPUT_GUARD_REQUEST_BYTES)) {
    return translateOr(translate, 'settings.outputGuard.validation.requestBytesRange', `单请求字节范围必须在 ${MIN_OUTPUT_GUARD_REQUEST_BYTES} ~ ${MAX_OUTPUT_GUARD_REQUEST_BYTES} 之间`, { min: MIN_OUTPUT_GUARD_REQUEST_BYTES, max: MAX_OUTPUT_GUARD_REQUEST_BYTES })
  }
  return null
}

/**
 * 从响应或表单中保留 guard 字段：
 * 比较服务器响应的 output_guard_config_generation 与本地 generation。
 * 若服务器响应更新（更大），说明其他管理员在页面打开期间修改了 guard，采纳服务器 guard 字段与 generation；
 * 否则保留本地表单的 guard 字段与 generation（保持对在途 autosave 的保护）。
 */
export function preserveOutputGuardFields<T extends object>(
  updated: T,
  current: T,
): T {
  const updatedGen = (updated as Record<string, unknown>).output_guard_config_generation
  const currentGen = (current as Record<string, unknown>).output_guard_config_generation

  const serverGen = typeof updatedGen === 'number' && Number.isFinite(updatedGen) ? updatedGen : -1
  const localGen = typeof currentGen === 'number' && Number.isFinite(currentGen) ? currentGen : -1

  if (serverGen > localGen) {
    return { ...updated }
  }

  const result = { ...updated }
  for (const key of OUTPUT_GUARD_KEYS) {
    if (Object.prototype.hasOwnProperty.call(current, key)) {
      result[key as keyof T] = current[key as keyof T]
    }
  }
  if (Object.prototype.hasOwnProperty.call(current, 'output_guard_config_generation')) {
    (result as Record<string, unknown>).output_guard_config_generation =
      (current as Record<string, unknown>).output_guard_config_generation
  }
  return result
}

/**
 * 手动保存成功时刷新确认快照：
 * 1. 把非 guard 字段从表单复制到确认快照；
 * 2. 若服务器响应中的 output_guard_config_generation 大于确认快照中的 generation，
 *    说明服务器已提交并确认了更新的 guard 配置，确认快照同步采纳服务器响应中的 guard 字段与 generation；
 * 3. 否则保留确认快照中已有的 guard 字段与 generation，
 *    避免把在途 autosave 的未确认 guard 值带进确认快照（该 autosave 失败时回滚会恢复被拒值）。
 */
export function preserveConfirmedGuardFields<T extends object>(
  currentForm: T,
  confirmed: T | null,
  serverResponse?: T | null,
): T {
  const result = { ...currentForm }

  const serverGenRaw = serverResponse ? (serverResponse as Record<string, unknown>).output_guard_config_generation : undefined
  const confirmedGenRaw = confirmed ? (confirmed as Record<string, unknown>).output_guard_config_generation : undefined

  const serverGen = typeof serverGenRaw === 'number' && Number.isFinite(serverGenRaw) ? serverGenRaw : -1
  const confirmedGen = typeof confirmedGenRaw === 'number' && Number.isFinite(confirmedGenRaw) ? confirmedGenRaw : -1

  if (serverGen > confirmedGen && serverResponse) {
    for (const key of OUTPUT_GUARD_KEYS) {
      if (Object.prototype.hasOwnProperty.call(serverResponse, key)) {
        result[key as keyof T] = serverResponse[key as keyof T]
      }
    }
    if (Object.prototype.hasOwnProperty.call(serverResponse, 'output_guard_config_generation')) {
      (result as Record<string, unknown>).output_guard_config_generation =
        (serverResponse as Record<string, unknown>).output_guard_config_generation
    }
    return result
  }

  if (confirmed) {
    for (const key of OUTPUT_GUARD_KEYS) {
      if (Object.prototype.hasOwnProperty.call(confirmed, key)) {
        result[key as keyof T] = confirmed[key as keyof T]
      }
    }
    if (Object.prototype.hasOwnProperty.call(confirmed, 'output_guard_config_generation')) {
      (result as Record<string, unknown>).output_guard_config_generation =
        (confirmed as Record<string, unknown>).output_guard_config_generation
    }
  }

  return result
}

export function bytesToKiB(bytes: number): number { return Math.round(bytes / KIB) }
export function kibToBytes(kib: number): number { return kib * KIB }
export function bytesToMiB(bytes: number): number { return Math.round(bytes / MIB) }
export function mibToBytes(mib: number): number { return mib * MIB }

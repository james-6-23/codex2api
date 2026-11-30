export const isValidCodexModelID = (id: string) =>
  /^[\p{L}\p{N}._:/@+-]+$/u.test(id) && [...id].length <= 255

const modelKey = (model: string) => model.trim().toLowerCase()

export function mergeModelLists(current: string[], incoming: string[]): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const model of [...current, ...incoming]) {
    const key = modelKey(model)
    if (key && !seen.has(key)) {
      seen.add(key)
      result.push(model.trim())
    }
  }
  return result
}

export function syncedModelDraft(original: string[], draft: string[], fetched: string[], saved: boolean): string[] {
  if (!saved) return mergeModelLists(draft, fetched)
  const originalKeys = new Set(original.map(modelKey))
  const draftKeys = new Set(draft.map(modelKey))
  // Reapply the user's pending edits to the newly persisted upstream list.
  const kept = fetched.filter(model => !originalKeys.has(modelKey(model)) || draftKeys.has(modelKey(model)))
  const added = draft.filter(model => !originalKeys.has(modelKey(model)))
  return mergeModelLists(kept, added)
}

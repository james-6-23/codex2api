import type { APIKeyRow, UpdateAccountSchedulerRequest } from "../types";

export function schedulerAPIKeyOptions(apiKeys: APIKeyRow[], originalKeyIDs?: number[]) {
  if (!originalKeyIDs?.length) return apiKeys;
  const listed = new Set(apiKeys.map(({ id }) => id));
  // The directory can omit keys that are still in the account's allowlist.
  return [...apiKeys, ...[...new Set(originalKeyIDs)].filter((id) => !listed.has(id)).map((id) => ({ id }))];
}

export async function saveAccountScheduler({
  payload,
  originalKeyIDs,
  keyDraft,
  apiKeysReady,
  confirmClear,
  save,
}: {
  payload: Omit<UpdateAccountSchedulerRequest, "allowed_api_key_ids">;
  originalKeyIDs?: number[];
  keyDraft: number[] | null;
  apiKeysReady: boolean;
  confirmClear: () => Promise<boolean>;
  save: (payload: UpdateAccountSchedulerRequest) => Promise<unknown>;
}): Promise<boolean> {
  if (apiKeysReady && keyDraft !== null) {
    const original = new Set(originalKeyIDs);
    const selected = new Set(keyDraft);
    if (selected.size !== original.size || [...selected].some((id) => !original.has(id))) {
      if (selected.size === 0 && !(await confirmClear())) return false;
      await save({ ...payload, allowed_api_key_ids: [...selected] });
      return true;
    }
  }
  await save(payload);
  return true;
}

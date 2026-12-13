import assert from "node:assert/strict";
import test from "node:test";

import { api, buildUsageLogSearchParams } from "../api.ts";

test("usage chart keeps the same dimensions and time range as the stats card", async (t) => {
  const storage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true, value: { getItem: () => null },
  });
  t.after(() => {
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });
  const queries = {};
  t.mock.method(globalThis, "fetch", async (path) => {
    const url = new URL(path, "http://localhost");
    queries[url.pathname] = Object.fromEntries(url.searchParams);
    return Response.json({});
  });
  const filters = {
    start: "2026-08-05T00:00:00Z", end: "2026-08-05T01:00:00Z",
    channel: "codex", accountId: "24", apiKeyId: "12", stream: "false",
    model: "gpt-5.5", q: "a+b", viaWebsocket: "false",
  };
  await api.getUsageStats(filters);
  await api.getChartData({ ...filters, bucketMinutes: 5 });
  assert.deepEqual(queries["/api/admin/usage/chart-data"], {
    ...queries["/api/admin/usage/stats"], bucket_minutes: "5",
  });
});

test("usage log search params include diagnostic and traffic filters", () => {
  const params = buildUsageLogSearchParams({
    start: "2026-08-05T00:00:00Z",
    end: "2026-08-05T01:00:00Z",
    q: "rate limit",
    model: "gpt-5.6-sol",
    endpoint: "/v1/responses",
    apiKeyId: "12",
    accountId: "34",
    fast: "true",
    stream: "true",
    compact: "true",
    hasCompactionHistory: "true",
    channel: "codex",
    status: "5xx",
    errorOnly: "true",
    errorKind: "server",
    retry: "true",
    viaWebsocket: "false",
    includeCanceled: "true",
  });

  assert.deepEqual(Object.fromEntries(params), {
    start: "2026-08-05T00:00:00Z",
    end: "2026-08-05T01:00:00Z",
    q: "rate limit",
    model: "gpt-5.6-sol",
    endpoint: "/v1/responses",
    api_key_id: "12",
    account_id: "34",
    fast: "true",
    stream: "true",
    compact: "true",
    has_compaction_history: "true",
    channel: "codex",
    status: "5xx",
    error_only: "true",
    error_kind: "server",
    retry: "true",
    via_websocket: "false",
    include_canceled: "true",
  });
});

test("usage log search params omit empty optional filters", () => {
  const params = buildUsageLogSearchParams({
    start: "2026-08-05T00:00:00Z",
    end: "2026-08-05T01:00:00Z",
    q: "",
    status: "",
    retry: "",
  });

  assert.deepEqual(Object.fromEntries(params), {
    start: "2026-08-05T00:00:00Z",
    end: "2026-08-05T01:00:00Z",
  });
});

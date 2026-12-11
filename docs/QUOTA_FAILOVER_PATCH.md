# 额度耗尽时的会话续聊切换补丁

## 原因与修正

原逻辑把携带 `X-Codex-Turn-State` 的活跃回合固定在原账号。即使账号已被上游确认耗尽额度，也可能直接返回 429；原测试明确要求这种行为。

补丁允许 HTTP 和 WebSocket 在上下文能够完整重放时解除这项绑定，使用现有调度器选择有额度、符合模型和 API Key 分组权限的账号。切换时清理旧的回合状态及旧 `previous_response_id`，保留已重建的历史、工具调用和工具结果。

另修正周限额冷却来源判定：`usage_limit`、`usage_limited`、`rate_limited_7d` 是上游明确的限额结果，不能因冷却时间恰好等于周窗口重置时间而被误判成本地用量快照。

只收到本地 WHAM 100% 快照、而上游尚未拒绝当前回合时，保留原有继续完成回合的逻辑。

## 行为边界

- 请求尚未产生客户端可见内容时，限额失败使用现有有限重试预算切换账号。HTTP 429 和流内 `response.failed` 均覆盖。
- 原账号处于短时瞬时限流（`MarkTransientRateLimited`）且剩余冻结不超过原地等待阈值（默认 5 秒，且未被本次请求硬排除）时，保留原账号亲和等待恢复以保护 prompt cache；超过阈值时再按可迁移规则切换或返回 `429` + `Retry-After`。
- 原账号在请求开始前就已确认无额度时，直接进入可用账号调度，不先发送一次必败请求。
- 带 `previous_response_id` 的 WebSocket 请求先按原有 owner 隔离、缓存和大小限制恢复完整历史。不会使用丢失历史的 fail-open 模式来完成本补丁的切换。
- 加密 reasoning 会先随请求转发（替代账号拒绝时现有重试路径可能移除后重试）；同兼容域（如 `codex:openai`、同上游 URL 的 `responses:<url>`，不含按单账号隔离的 `grok:account:*`）内的全量请求允许携带加密 compaction 状态切号，并强制用兼容域过滤器防止跨域。
- 当切号确实不可执行（如 `item_reference`、孤立工具结果、单账号隔离域加密 compaction、或瞬时限流）且客户端并未携带 `previous_response_id`（或原账号仅处于短时瞬时限流）时，返回 `429 rate_limit_reached`（瞬时限流附带 `Retry-After`），不再伪造 `409 previous_response_not_found`。仅当客户端显式携带 `previous_response_id` 且原账号为真实长周期限额耗尽、无法重建上下文时，才返回 `409 previous_response_not_found`。
- 已经向客户端发送真实内容后不重放同一输出，避免重复文字、工具调用或副作用。因此不能承诺任意阶段的错误都绝对无感。
- 账号全部耗尽、没有权限使用其他账号，或重试预算已用完时仍会返回错误。
- 普通请求保持实时流式输出，不启用整段回答缓存或无限重试。

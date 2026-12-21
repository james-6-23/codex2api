# Codex2API 配置说明

本文档详细说明 Codex2API 的所有配置项及其作用。

## 目录

- [配置层级](#配置层级)
- [环境变量配置](#环境变量配置)
- [系统设置（数据库）](#系统设置数据库)
  - [Responses 上下文缓存](#responses-上下文缓存)
  - [调度配置](#调度配置)
  - [代理配置](#代理配置)
  - [OpenAI Responses 中转账号的请求身份](#openai-responses-中转账号的请求身份)
  - [WebSocket 连接池与 1009 降级](#websocket-连接池与-1009-降级)
  - [WebSocket 会话降级与恢复](#websocket-会话降级与恢复)
- [API Key 来源 IP 白名单](#api-key-来源-ip-白名单)
- [API Key 模型周请求次数预算](#api-key-模型周请求次数预算)
- [模型与价格自动更新](#模型与价格自动更新)
- [生图按张计费](#生图按张计费)
- [降智检测与目标分组](#降智检测与目标分组)
- [Codex 出站 attestation](#codex-出站-attestation)
- [配置文件示例](#配置文件示例)
- [配置优先级](#配置优先级)
- [配置验证](#配置验证)
- [常见问题](#常见问题)

---

## 配置层级

Codex2API 采用三层配置架构：

```text
┌─────────────────────────────────────────────────────────────┐
│  Layer 1: 环境变量 / .env 文件                               │
│  - 数据库连接、端口、基础认证                                 │
│  - 物理层基础设施配置                                        │
└─────────────────────────────────────────────────────────────┘
                              ↓
┌─────────────────────────────────────────────────────────────┐
│  Layer 2: 系统设置（数据库 SystemSettings 表）               │
│  - 业务参数：并发、限流、测试配置                             │
│  - 运行时可通过管理后台修改                                  │
└─────────────────────────────────────────────────────────────┘
                              ↓
┌─────────────────────────────────────────────────────────────┐
│  Layer 3: 运行时内存状态                                     │
│  - 账号池状态、调度评分、冷却状态                             │
│  - 程序重启后从数据库恢复                                    │
└─────────────────────────────────────────────────────────────┘
```

---

## 环境变量配置

### 核心服务配置

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `CODEX_PORT` | 否 | 8080 | HTTP 服务端口 |
| `BIND_HOST` | 否 | `127.0.0.1`（SQLite）/ `0.0.0.0`（PostgreSQL） | Docker 端口发布绑定地址（非进程监听地址，由 `CODEX_BIND` 控制）。SQLite compose 默认 `127.0.0.1` 仅本机访问；标准 compose 默认 `0.0.0.0` 所有网络接口 |
| `CODEX_MAX_REQUEST_BODY_SIZE_MB` | 否 | 48 | HTTP 请求体上限。后台 MP4 动态壁纸上传最大 40MB，默认值为 multipart 上传预留余量 |
| `CODEX_REQUEST_MEMORY_BUDGET_MB` | 否 | 至少 128 | 单进程 HTTP/WS 逻辑正文总预算（MiB），包括读入/解压、排队和处理中正文及 Realtime 会话正文；默认取 128 与单请求上限的较大值，显式配置不能小于单请求上限，重启生效。预算不足时 HTTP 返回 503 和 `Retry-After: 1`，WS 关闭码为 1013。不是 RSS 硬上限，账号导入的流式 multipart 路径仍按独立导入上限处理 |
| `ADMIN_SECRET` | 否 | - | 管理后台登录密钥 |
| `CODEX_TRUSTED_PROXIES` | 否 | 回环及私有 IPv4 网段 | 用逗号分隔可信反向代理的 IP 或 CIDR。设为 `none` 可忽略转发头，详见[来源 IP 白名单](#api-key-来源-ip-白名单) |
| `CODEX_ALLOW_ANONYMOUS` | 否 | `false` | 设为 `true` 时，未配置任何对外 API Key 也允许 `/v1/*` 直接调用（仅限内网测试场景） |
| `CODEX_SCHEDULER_ENGINE` | 否 | 空 | 调度引擎强制值：`legacy` / `shadow` / `indexed`。设置后优先于数据库配置，适合容器级灰度或紧急回退 |
| `CODEX_SCHEDULER_MAX_WAITERS` | 否 | `4096` | 本实例账号调度等待请求总上限，正整数，重启生效。队列满立即返回可重试的 503 |
| `CODEX_SCHEDULER_MAX_WAITERS_PER_KEY` | 否 | `256` | 本实例每个 API Key 的调度等待上限，正整数，重启生效；匿名请求共用一个计数 |
| `FAST_SCHEDULER_ENABLED` | 否 | `false` | 旧版兼容开关；未设置 `CODEX_SCHEDULER_ENGINE` 且数据库没有 `SchedulerEngine` 时，`true` 映射为 `indexed` |
| `TZ` | 否 | UTC | 时区，如 `Asia/Shanghai` |

### Codex 上游稳定性配置

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `SSE_IDLE_TIMEOUT_SECONDS` | 否 | `180` | 上游 HTTP SSE 单次阻塞读取的最长等待秒数。设置为 0 关闭。 |
| `IMAGE_SSE_IDLE_TIMEOUT_SECONDS` | 否 | `900` | 明确的 Codex 生图请求使用独立的 SSE 等待时间，0 关闭。 |
| `NON_STREAM_DISCONNECT_TIMEOUT_SECONDS` | 否 | `30` | 下游非流式请求断开后，等待当前上游请求返回用量的最长秒数。0 表示随客户端断开立即取消。 |
| `CODEX_UPSTREAM_TRANSPORT` | 否 | `http` | Codex 上游协议：`http` / `auto` / `ws`。HTTP 入站在 `auto` 下仍走 HTTP 上游 |
| `CODEX_PROXY_URL` | 否 | - | 全局代理 URL，适用于需要为所有 Codex 上游请求统一配置代理的场景 |
| `USE_WEBSOCKET` | 否 | `false` | 旧版开关；未设置 `CODEX_UPSTREAM_TRANSPORT` 时，`true` 等价于 `CODEX_UPSTREAM_TRANSPORT=ws` |
| `CODEX_TRANSPORT_MODE` | 否 | `standard` | Codex HTTP transport：默认标准 Go TLS；`utls_chrome` 可回滚旧 Chrome uTLS 行为 |
| `CODEX_WS_SEND_USER_AGENT` | 否 | `true` | WS 握手是否发送 Codex `User-Agent`/`Version`；设为 `false` 可关闭 |
| `CODEX_WS_USAGE_FRAME_PERSIST_SECONDS` | 否 | `30` | WS 逐帧用量快照落库的最小间隔（秒），正整数，重启生效。内存快照每帧更新；落库由每账号合并的异步 worker 执行，不阻塞上游响应流；跨自动暂停阈值、5pp 变化或 100% 时仍强制落库。大号池可按数据库承压调大 |
| `CODEX_WS_USAGE_FRAME_INGEST` | 否 | `true` | 是否消费 WS 上游每轮及终态后连接级 `codex.rate_limits` / `codex.response.metadata` 配额帧；设为 `false` 时回退到 WHAM 探针与 HTTP 响应头，重启生效 |
| `CODEX_SESSION_AFFINITY_TTL` | 否 | `1h` | Codex 会话到账号/代理的黏性 TTL，支持 `1h`、`90m` 或秒数 |
| `CODEX_COMPACTION_AFFINITY_TTL` | 否 | `168h` | 加密压缩状态的来源亲和 TTL。缓存仅保存密文的 SHA-256 摘要、来源账号和兼容域；已知状态不会跨 Codex 官方、不同 Responses 中转或 Grok 上游流转 |
| `CODEX_FINGERPRINT_DEBUG` | 否 | `false` | 输出脱敏指纹策略诊断日志，不记录 token |
| `CODEX_REQUEST_COMPRESSION` | 否 | 跟随系统设置 | 覆盖系统设置「Codex HTTP 请求体压缩」。`zstd`/`on`/`true`/`1` 强制开启，`off`/`false`/`0` 强制关闭，未设置或取值无法识别时以系统设置为准。作为部署级逃生阀存在：DB 不可达或后台打不开时仍可整机切换 |
| `CODEX_MULTI_AGENT_V2_COMPAT` | 否 | `false` | 实验性：为官方 Codex 客户端的 Multi-Agent v2 协作工具启用明文参数兼容。仅原生 Codex 账号生效，重启生效；开启后匹配的 v2 子任务正文会以明文发送。详见 `docs/CODEX_MULTI_AGENT_V2_COMPAT.md` |
| `CODEX_TELEMETRY_ENABLED` | 否 | 跟随系统设置 | 设为 `false` 时无视管理后台「客户端遥测」开关，部署层强制关闭模拟遥测外发 |
| `CODEX_STATSIG_API_KEY` | 否 | 内置公开 key | 覆盖 Codex Desktop/CLI 共用的公开 Statsig SDK key，仅遥测开启时使用 |
| `CODEX_SESSION_HEADER_MODE` | 否 | `native` | 出站会话头形态。`native` 发真实客户端的 `session-id` / `thread-id` / `x-client-request-id`；`legacy` 回退到旧的 `Session_id`（WS 另带 `Conversation_id`） |
| `CODEX_SESSION_HEADER_ALIGN_CONVERGED` | 否 | `false` | 开启后 `session-id` 头改用指纹收敛后的会话身份，与 turn metadata 的 `session_id` 对齐。默认关：请求体 `prompt_cache_key` 始终独立隔离，但上游是否也拿该头参与缓存分组无法从客户端源码确认 |
| `DOWNSTREAM_HTTP_KEEPALIVE_INTERVAL` | 否 | `30s` | 下游 HTTP/SSE 保活周期，使用 Go duration；`0` 关闭。流式端点从首个心跳起建立 SSE 200，发送注释或 Messages ping；非流式端点发送 HTTP 102，但 Codex/GPT Images 除外：其非流式请求不发送中间响应，直接等待最终 JSON |
| `DOWNSTREAM_WS_KEEPALIVE_INTERVAL` | 否 | `45s` | 下游 WebSocket Ping 周期，使用 Go duration；`0` 关闭。覆盖 Responses、Realtime 与 Live Sideband |

配额帧读路径只更新内存和调度器；用量、credits、套餐及冷却的写库共用后台合并路径。并发观测锁争用时，每账号最多保留 64 个待应用 partial 帧，按原始时间顺序处理；溢出保留最新的有界尾部，并通过已有探针补齐权威快照。停机丢弃未完成的缓存写，重启后由探针重建。冷却写失败会在后续观测重试，不重复计入失败次数。

> `CODEX_UPSTREAM_TRANSPORT` 只控制 HTTP 入站请求转发到 Codex 上游时使用 `http` 还是 `ws`。客户端侧 WebSocket 入口独立可用：使用 `GET ws://<host>/v1/responses` 建连，首帧发送 `response.create` JSON，服务端会通过 Codex 上游 WS 返回 Responses 事件帧。
>
> WS 传输下，服务端会消费上游每轮下发的 `codex.rate_limits` 帧，以及响应终态后 1–2 秒补发的连接级用量帧，实时更新账号的 5h/7d 用量快照；自动暂停阈值不再需要等待 WHAM 探针周期即可生效。这些帧随对话本身下发，不产生额外上游请求。

这三项超时在进程启动时读取，有效范围为 0–3600 秒。SSE 超时从阻塞读取响应体开始计时，不计入处理数据或写入下游的时间。上游仍发送心跳字节时会重新计时。长推理沿用 Persistent 静默豁免设置。首字超时及请求总期限仍然有效。

Responses、Chat Completions 和 Messages 非流式请求在补读期间继续占用当前账号并发槽位，拿到终态后按实际用量结算。流式请求仍使用 5 秒补读窗口。请求期限到达或会话被抢占时停止等待。若上游在窗口内未返回用量，网关无法保证取得完整计费数据。

### Antigravity 调度开关

Antigravity 渠道的首绑 / Fresh 选号默认启用加权避险：候选账号按并发占用、已用配额与近期限流惩罚打分，刚被上游 429 的账号排到队尾，从而把新会话摊到健康账号上。

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `ANTIGRAVITY_ENABLE_EXPERIMENTAL_INTERACTIONS` | 否 | `false` | 开启后，Google API Key 账号可参与模型发现及 Responses、Chat 和 Messages 调度。关闭时仍可手动探测。原生 Gemini 路由仅支持 OAuth。[协议与验证说明](ANTIGRAVITY.md#gemini-interactions-with-an-api-key) |
| `ANTIGRAVITY_BALANCED_AFFINITY` | 否 | `true` | 加权避险开关。取 `0` / `false` / `off` / `none` / `no`（大小写不敏感）时关闭，回退为原有 round-robin；其它值按开启处理。进程启动时读取一次，改动需重启生效。冷却正确性修复不受该开关影响、始终生效：public / wire 冷却写入（Gemini 配额耗尽时追加 family 键）、共享 wire / family 冷却不被更短事件缩短、跨实例冷却过滤（Antigravity 候选查三键） |
| `ANTIGRAVITY_DISABLE_VERSION_SYNC` | 否 | `false` | 关闭 Antigravity 客户端版本同步。默认启动时及每 6 小时读取一次官方更新清单，只升不降；读取失败沿用当前版本 |
| `ANTIGRAVITY_USER_AGENT` | 否 | - | 固定发往 Cloud Code 的完整 `User-Agent`。设置后不再同步版本 |

### OpenCode 上游配置

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `OPENCODE_USER_AGENT_VERSION` | 否 | `1.19.6` | OpenCode 上游请求（模型同步、Go 用量查询与代理转发）默认发送的 `User-Agent: opencode/<version>` 版本号，用于通过 Cloudflare WAF 校验；若账号自定义请求头中显式配置了 `User-Agent`，以账号配置为准 |

### 数据库配置

#### PostgreSQL 模式

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `DATABASE_DRIVER` | 是 | postgres | 固定值: postgres |
| `DATABASE_HOST` | 是 | - | PostgreSQL 主机地址 |
| `DATABASE_PORT` | 否 | 5432 | PostgreSQL 端口 |
| `DATABASE_USER` | 是 | - | PostgreSQL 用户名 |
| `DATABASE_PASSWORD` | 是 | - | PostgreSQL 密码 |
| `DATABASE_NAME` | 是 | - | PostgreSQL 数据库名 |
| `DATABASE_SCHEMA` | 否 | - | PostgreSQL schema；适合 Supabase 等多项目共享 database 的场景。配置后启动时自动 `CREATE SCHEMA IF NOT EXISTS` 并将所有连接的 `search_path` 指向该 schema。仅允许字母/数字/下划线，长度 ≤63；留空保持默认（通常是 `public`）。|
| `DATABASE_SSLMODE` | 否 | disable | SSL 模式: disable/require/verify-full |

#### SQLite 模式

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `DATABASE_DRIVER` | 是 | sqlite | 固定值: sqlite |
| `DATABASE_PATH` | 是 | - | SQLite 数据库文件路径，如 `/data/codex2api.db` |

### 生图工作台

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `CODEX_IMAGES_MAIN_MODEL` | 否 | `gpt-5.6-luna` | 生图文本驱动的部署默认值；后台「Codex → 生图设置」选择具体模型后优先使用后台配置 |
| `IMAGE_ASSET_DIR` | 否 | `/data/images` | 管理台生图工作台保存图片文件的服务器目录；Docker 部署建议持久化 `/data` |
| `IMAGE_ASSET_PUBLIC_BASE_URL` | 否 | 空 | 图片代理 URL 的公开基址，例如 `https://cdn.example.com`；仅改变返回地址，需由反向代理将 `/p/img/` 转发到 Codex2Api |
| `IMAGE_ASSET_SIGNING_SECRET` | 否 | 随机值 | 图片代理 URL 的持久化签名密钥；生产环境应配置固定随机值，避免服务重启后历史图片链接失效 |
| `IMAGE_UPSCALER_ENDPOINT` | 否 | 空 | RealESRGAN 服务地址，例如 `http://image-upscaler:8090`；配置后 `upscale=2k/4k` 必须由该服务成功处理，否则异步任务失败 |
| `IMAGE_UPSCALER_FIT` | 否 | `inside` | RealESRGAN 目标尺寸适配方式，可选 `inside` 或 `cover` |
| `BACKGROUND_ASSET_DIR` | 否 | `/data/backgrounds` | 管理台背景图/MP4 上传文件的服务器目录；未配置时优先保存到 `IMAGE_ASSET_DIR` 同级的 `backgrounds` 目录 |

### 日志目录

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `LOG_DIR` | 否 | `logs` | 上游错误日志目录；只允许写临时盘的平台可设为 `/tmp/logs` |
| `LOG_DISABLED` | 否 | `false` | 设为 `true` 时禁用文件型错误日志与安全审计日志 |
| `SECURITY_LOG_DIR` | 否 | `${LOG_DIR}/security` | 安全审计日志目录；未设置时跟随 `LOG_DIR` |

### 缓存配置

#### Redis 模式

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `CACHE_DRIVER` | 是 | redis | 固定值: redis |
| `REDIS_ADDR` | 是 | - | Redis 地址，支持 `redis:6379`、`redis://default:pass@host:6379/0`、`rediss://default:pass@host:6379/0` |
| `REDIS_USERNAME` | 否 | - | Redis ACL 用户名；URL 中已包含用户名时可不填 |
| `REDIS_PASSWORD` | 否 | - | Redis 密码；URL 中已包含密码时可不填 |
| `REDIS_DB` | 否 | 0 | Redis 数据库编号 |
| `REDIS_TLS` | 否 | false | 为 `host:port` 形式的 Redis 启用 TLS；`rediss://` 会自动启用 |
| `REDIS_INSECURE_SKIP_VERIFY` | 否 | false | 跳过 TLS 证书校验，仅建议自签证书或排障时使用 |

> Aiven、Upstash 等云 Redis 通常要求 TLS。优先使用平台提供的 `rediss://...` 连接串；如果只填写 `host:port`，请设置 `REDIS_TLS=true`，否则可能在启动时出现 `Redis 连接失败: EOF`。

#### 内存缓存模式

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `CACHE_DRIVER` | 是 | memory | 固定值: memory |

#### API Key 鉴权缓存

| 变量 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `CODEX_API_KEY_AUTH_CACHE_ENABLED` | 否 | `true` | 启用鉴权 L1/L2；设置 `false` 并重启后恢复旧版鉴权缓存策略 |

启用后，带分组、模型权限、有效期和限额配置的 Key 也可缓存。读取顺序为本地 L1 → Redis L2 → 数据库；Memory 模式只有 L1。L1 绝对 TTL 为 15 秒，最多 4,096 条、16 MiB 逻辑 JSON 快照，单条上限 64 KiB；超大条目直接回源。Redis L2 TTL 为 5 分钟，按数据库作用域、鉴权修订号和 Key 摘要隔离。缓存不保存原始 Key 或已用额度；确认不存在的 Key 只进入有界 L1，TTL 为 2 秒。字节预算不包含 Go 对象、map 或 allocator 开销，不是进程 RSS 上限。

启用、停用、删除、修改 Key 配置会在同一数据库事务内推进 `api_key_auth_cache_state` 修订号；累计用量写入不推进修订号。每个实例在活跃鉴权时复核该修订号，复核结果最多复用 250 毫秒。本实例的管理端操作同步清理 L1，并通过 Redis Pub/Sub 通知其他实例；通知丢失或旧版本实例修改数据时，数据库复核仍会发现变化。250 毫秒是修订结果的复用上限，不包含在途请求和基础设施延迟。数据库复核失败返回 503，不使用无法确认的旧快照，也不会误开启匿名访问。

设置了累计额度的 Key 每次鉴权仍查询数据库中的 `quota_used`；模型周预算仍在转发前执行数据库权威计数和请求幂等校验。窗口统计的原有 TTL、已建立长连接的校验策略不变。修订号变更会淘汰当前实例的全部鉴权条目；频繁修改 Key 配置会增加冷缓存回源。快照回填使用版本隔离和本地代际检查，延迟完成的旧查询不能恢复新版本的权限。

启动自动创建修订表和 PostgreSQL/SQLite 触发器，无需手工迁移。关闭两级缓存后仍保留这些表和触发器，便于混合版本部署；旧版策略只对无访问约束的 Key 缓存元数据，并合并同一时刻的相同 Key 查询。

`GET /api/admin/ops/overview` 的 `api_key_auth_cache` 提供开关、L1 条目/字节数、本地/远端命中、数据库配置加载次数、动态额度读取次数、修订号复核次数、失效、淘汰、超限旁路和错误计数。评估收益时应分开看配置回源与动态额度查询。

#### 窗口用量与连接池

API Key 启用多个 RPM/RPD/费用/Token 窗口时，Redis 会通过一次 `MGET` 读取这些窗口的统计缓存；缺失、损坏或读取失败仍按原有顺序回源数据库。自然日和滑动窗口的定义、60 秒统计缓存 TTL 均保持不变。Memory 驱动提供同等批量读取语义。RPM/RPD 的准入点在缓存值之外另有进程内原子计数：RPM 按秒桶计数，RPD 按滑动 24 小时计数，同一分钟内的记录合并到最后一次准入过期（最多保守多保留不到一分钟）。该计数不依赖当前请求是否写用量日志，但按进程独立且不持久化；多实例或重启后的历史额度仍需共享、持久的计量方案。最多保留 8,192 个 Key，满表且无可回收记录时新 Key 返回 `503`，不淘汰仍有效的计数。

分组/账号预算的三个共享分钟桶通过 Pipeline 一起读取，同一个 Key 的并发回源合并为一次，继续复用原有 5 秒本地快照。共享增量最多启动 16 个后台写入，槽位满时由调用方同步写入并承受背压；Redis 故障时仍以数据库用量聚合为后备。

运维概览和运行状态中的 Redis `usage_percent` 表示本进程连接池占用：`(total_conns - idle_conns) / pool_size`，不表示 Redis 服务端 CPU、内存或数据命中率。`stale_conns` 是累计移除连接数，不参与当前占用计算。`wait_count`、`wait_duration_ns`、`timeouts` 为累计连接池等待/超时指标，`pending_requests` 表示当前等待连接的请求数，可用于判断是否需要调整连接池。

---

## 系统设置（数据库）

系统设置存储在数据库的 `SystemSettings` 表中，可通过管理后台 `/admin/settings` 实时修改。

### 全局请求头覆盖

在「系统设置 → 通用设置 → 全局请求头覆盖」添加请求头名称和值并保存。例如添加 `X-Project`，值设为 `team-a`，各渠道发往模型上游的请求就会带上 `X-Project: team-a`。已有同名头时，网关忽略名称大小写，用全局值替换该头的所有原值，包括默认值、客户端透传值和账号自定义值。删除条目并保存即可恢复原有行为，账号配置本身保持不变。

配置默认留空。保存后，本实例随后组装的模型请求会使用新配置，包括对话、压缩、生图和通过相同模型接口进行的测试。WebSocket 仅在握手时发送请求头。修改配置后，独立请求按新配置选择连接，依赖原连接的续接请求仍可能使用原握手。OAuth 刷新、模型目录同步、账单查询和第三方文件下载不会套用全局头。

**请勿填写密钥、令牌或其他敏感值。** 这些值会以明文保存、显示在管理后台，并发送给多个上游。网关拒绝覆盖鉴权、工作区、会话、路由与传输保留头，例如 `Authorization`、`X-Api-Key`、`Cookie`、`Chatgpt-Account-Id`、`Session-Id`、`Host` 和 `Content-Length`。协议要求仍优先，例如 Responses WebSocket 会保留握手所需的 `OpenAI-Beta`，Claude OAuth 仍会校验版本并按白名单处理 `Anthropic-Beta`。

### Codex 套餐默认模型白名单

在「系统设置 → Codex → 模型」中，可按套餐设置允许调度的文本模型。模型 ID 按完整名称匹配，忽略大小写。套餐名对应账号的 `plan_type`，例如 `pro`、`prolite`、`promax` 可以分别配置。

账号的「支持模型」有值时优先使用该账号的名单，留空时继承当前套餐的名单。套餐尚未识别或未配置规则时，沿用原有调度行为。保存套餐规则后，已有账号和新加入的账号都能使用，账号升级或降级后也会跟随当前套餐。客户端模型列表按该 Key 可用的账号展示模型，各渠道原有的鉴权、模型限制和独立的生图能力继续生效。

### 自动同步与批量设置 Codex 账号的支持模型

在「系统设置 → Codex → 模型」选择自动同步范围，默认关闭。「仅 Free」要求账号已识别为 `free`，「全部」适用于可读取 Codex 上游清单的账号。在适用账号导入预热、刷新凭据或从上游同步时，网关使用该账号自己的凭据获取模型清单，把成功取得的非空清单保存到账号的「支持模型」。之后调度和模型列表使用这份名单。关闭开关会停止后续自动写入。

导入预热和凭据刷新在后台同步模型。取得清单前，账号沿用当时生效的名单或套餐规则。自动同步会替换上一次从上游保存的名单，包括移除上游已撤下的模型。已有的手工名单会保留，升级前保存的非空名单也按手工名单处理。上游请求失败或清单为空时保留已有设置。要立即处理一批已有账号，可以在 Codex 账号列表按套餐筛选或勾选账号后使用批量操作。

模型管理页的全渠道刷新仍按套餐抽样，只有实际拉取清单的样本账号可以自动更新。要为某一套餐的每个账号保存各自的上游名单，请在账号列表选择按筛选结果批量同步。

- **批量设置支持模型**将同一份手工名单写入目标账号。清空名单可恢复套餐继承，符合自动同步范围的账号在下一次成功同步后会重新得到上游名单。
- **批量从上游同步并保存**逐个获取账号自身的模型清单，成功时替换原名单，包括手工名单。此操作也可在自动同步关闭时使用。范围可选已勾选的账号或当前筛选条件下的全部账号，结果逐号显示。

### Codex Responses 请求的默认国家码

Codex 默认按客户端请求转发顶层 `request_country`。如果部署需要为省略该字段的请求指定国家，可在管理后台「请求体重写 → JSON」的 `default` 数组中添加规则。下面是尚未配置规则时的完整示例，已有规则时只需追加数组中的条目。

```json
{
  "default": [
    { "params": { "request_country": "JP" } }
  ]
}
```

保存后，省略字段的请求会带上 `"request_country": "JP"`。客户端显式发送的 `null` 或其他国家码优先于这条默认规则。示例适用于普通 Codex Responses 的 HTTP 和 WebSocket 出站。生图、内部探测、独立的 `/v1/responses/compact` 和 Responses 中转账号会跳过这套规则。

### Codex 生图设置

管理后台「系统设置 → Codex → 生图设置」可选择生图使用的文本驱动模型。选择后自动保存，对本实例之后构造的生图请求立即生效，重启后从数据库恢复。

管理 API `PUT /api/admin/settings` 使用 `codex_images_main_model` 字段，空字符串表示「使用部署默认值」。优先级为：后台配置 → `CODEX_IMAGES_MAIN_MODEL` → 内置 `gpt-5.6-luna`。`GET /api/admin/settings` 同时返回只读的 `codex_images_default_main_model`，用于展示部署默认值。模型名称长度不超过 128 字节，不含空白或控制字符，不能填 `gpt-image-*` 图像模型。

文本驱动设置覆盖管理与公开生图工作台、`/v1/images/generations`、`/v1/images/edits`，以及顶层 `model` 填写图像模型的 `/v1/responses` 请求。原生 Responses 请求若显式填写文本 `model`，则继续使用该模型。图像模型由工作台或 API 请求选择；Images 链路在上游明确拒绝文本驱动时仍会按现有候选顺序重试。

同一页的「使用 Codex 原生图片接口」仅作用于外部同步 GPT 图片生成和编辑。通过管理 API 发送 `{"codex_images_native_enabled":true}` 即可开启，保存后新请求生效；设为 `false` 恢复默认桥接。原生请求只选可用的官方 OAuth 账号，直接发送到 Codex 图片端点；工作台、异步任务和 Responses 接口继续使用各自的处理流程。支持的格式见 [Codex 原生图片模式](API.md#codex-原生图片模式)。

### Codex 客户端版本

管理后台「系统设置 → Codex」可同步并展示 Desktop / VSCode 各架构的应用版本与内置 CLI 配对。macOS 使用官方 appcast，Windows 优先第三方映射、失败后局部读取官方 MSIX，VSCode 使用官方原生 VSIX。每个包最多读取 12 MiB，保留 alpha CLI、缓存和历史，不下载全包分析。

CLI/应用版本留空使用自动配对；手填字段独立覆盖。`auto` 模式最低 CLI 版本只筛选已有配对，无可用配对时返回 `codex_client_version_unavailable`，不会凭空抬升版本。详见 [真实版本配对与 Windows fallback](CODEX_CLIENT_VERSIONS.md)。

### Codex 客户端遥测

**实验性功能，默认关闭。** 开启后，Codex OAuth 的普通 Responses 请求会按所选 Codex Desktop/CLI 指纹异步发送客户端遥测。分析事件发送到 `chatgpt.com/backend-api/codex/analytics-events/events`，OTLP metrics 发送到 `ab.chatgpt.com/otlp/v1/metrics`；失败不会影响代理响应，沿用账号的代理地址，Resin 启用时与 `/responses` 一样经反代发出。注意：工具调用、文件修改、hook 等事件是随机模拟生成的，并非对真实请求的观测，与上游侧可见的请求流可能不一致；是否开启由部署者自行评估。

管理后台「系统设置 → Codex → 客户端遥测」可实时开关，字段为 `codex_telemetry_enabled`（新装与升级安装均默认关闭）。`CODEX_TELEMETRY_ENABLED=false` 是部署层强制关闭开关，无视后台设置。`CODEX_STATSIG_API_KEY` 可覆盖内置的公开 SDK key；当前 Codex Desktop 与 Codex CLI 使用同一个 key。

事件按 Codex CLI 的结构模拟：首次观察到的 thread 使用 `codex_thread_initialized`，每轮生成 `codex_turn_event`，结束时生成 4 个 `codex_hook_run`。`codex_dynamic_tool_call_event` 每轮随机 40%，命中后其中 50% 同时生成 `codex_command_execution_event`；`codex_file_change_event` 每轮随机 20%，并同时生成 `codex_accepted_line_fingerprints`，其 `repo_hash` 固定为 `null`。这些随机事件不解析请求中的命令、工具调用或 diff。

原生 `codex_turn_steer_event` 只对应 App Server 的 `turn/steer` RPC；Responses 请求无法可靠识别，因此不会模拟。普通 turn 固定 `steer_count=0`，历史 assistant/tool 内容、`previous_response_id` 和恢复标记也不会被推断为 resumed。标题和 guardian 子流程使用独立的初始化事件。OTLP 首批发送 HAR 中的 62 个启动指标，随后每 60 秒增量发送本轮产生的 turn/hook/tool 指标；包含仅在后续样本出现的 4 个名称，共覆盖 66 个名称。

### 模型列表读取上限

`models_list_read_max_bytes` 限制上游 OpenAI 兼容 `/v1/models` 与 Codex OAuth 模型清单成功响应的最大读取大小。默认 `8,388,608` bytes（8 MiB），管理后台以整数 MiB 展示，允许范围为 1-256 MiB。响应超过上限时请求会明确失败，不会把截断的 JSON 当成完整模型列表解析。

### Responses 上下文缓存

Responses 连续请求会按 `previous_response_id` 重建上下文。每个 Codex2API 进程都有一层有界 L1 缓存，三个字节预算保存在数据库中；管理台用整数 MiB 展示和修改，管理 API 使用原始字节数。

| 管理 API 字段 | 默认值 | 设置页范围 | 说明 |
|------|------|------|------|
| `response_cache_local_max_bytes` | 67,108,864 bytes（64 MiB） | 整数 8-4096 MiB | 单个进程 L1 可保留的逻辑 JSON payload 总量 |
| `response_cache_local_max_entry_bytes` | 8,388,608 bytes（8 MiB） | 整数 1-256 MiB | 单条上下文进入 L1 的上限，且不能超过本地总量 |
| `response_cache_reconstruct_max_bytes` | 67,108,864 bytes（64 MiB） | 整数 8-512 MiB | 从共享后端读取并重建一条上下文时允许的逻辑 payload 上限 |
| `response_cache_config_generation` | 1 | 只读 | 配置发生实际变化时递增；客户端不能写入 |

设置页会把三个预算作为一个原子更新发送。管理 API 也支持只提交部分预算，服务端会在数据库事务中与当前值合并并校验，提交成功后才应用到本实例。固定边界不随这三个设置变化：最多 2,000 条、45 分钟绝对 TTL、每条最多 200 个 raw item。降低预算会立即收缩本地 L1，并可能淘汰已有上下文。

Redis 模式会把 response context 保存到共享后端。后端值在重建上限内但超过 L1 单条或总量准入预算时，仍可服务当前请求，但不会提升到本地 L1。Memory 缓存配合 SQLite 文件主库时默认把 response context 同时写入本地磁盘持久层（见下节），L1 淘汰、超过 L1 准入预算或进程重启后仍可从磁盘恢复；关闭持久层后只保留本进程 L1，已知超限/淘汰，或依赖的必需上下文缺失/过期时，可能导致 HTTP `409 previous_response_not_found`。Redis 值损坏或超过重建上限且无法走 relay 后备时也可能返回 409。共享后端暂时不可用时，依赖该上下文且无法走 relay 后备的请求可能返回 HTTP `503`。

#### Memory 模式的磁盘持久层

Memory 驱动 + SQLite 主库时默认启用。上下文写入主库同目录下的独立文件 `response-context.db`，不写主库，也不进入主库备份；内容相同的历史条目只存一份（按 SHA-256 去重并引用计数），按最近访问时间滑动保留。持久层只是缓存，打不开时服务照常启动并退回纯 L1。

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `RESPONSE_CONTEXT_STORE_PATH` | 主库目录下的 `response-context.db` | 显式路径；`off`/`none`/`false`/`0` 关闭。仅支持 Memory 驱动；Redis 模式使用共享后端 |
| `RESPONSE_CONTEXT_STORE_TTL_HOURS` | `48` | 最短保留时长（1~720 小时），每次读取会顺延 |
| `RESPONSE_CONTEXT_STORE_MAX_MB` | `2048` | 去重后条目正文总量上限（64~65536 MB），超过时按最近最少访问淘汰到 90% |

上下文不可用时，日志会输出一行 `[response-context] unavailable`，包含原因、查询结果、L1 占用与淘汰计数，可据此区分重启、淘汰和超限。

只有预算实际变化时才会分配并递增 generation；同值更新或空更新不会递增。当前实例在数据库提交后立即应用，其他实例每 5 秒轮询一次，只应用更新的 generation；单次读取最多等待 3 秒。同步失败时保留最后一次有效配置，并在运维页显示错误，后续轮询成功后自动恢复。

这些预算覆盖 HTTP Responses/Compact 和原生 Responses WebSocket 的回放上下文。健康的原生 WS 续链仍保留 `previous_response_id` 交给原上游连接。显式 `store:false` 的原生 WS 请求会在响应成功过滤并提交后保存完整快照：Memory 使用本进程 L1，Redis 同时保存共享快照，支持下游重连到其他实例时恢复；此快照不受按需写入策略影响。快照按数据库作用域、API Key、权限范围、稳定会话、执行通道和 `stream_id` 隔离，沿用上述预算与绝对 TTL；读取或提升到 L1 不延长原过期时间。超过 L1 预算但仍在重建上限内时可从 Redis 服务，超过条目数或重建上限则拒绝整条快照，不截尾丢失祖先。

Redis 原生 WS 快照将完整历史、账号 ID、凭证代际、兼容域和过期时间原子保存为同一记录。恢复加密 reasoning/compaction 时优先选择原账号，再核对凭证与兼容域；账号不兼容时不丢弃必要推理来强行续链。终态发送前登记共享提交屏障，其他实例等待快照提交后再读取；共享快照暂时不可用且 L1 无法恢复时返回可恢复的 `503`，完整 L1 命中不额外查询 Redis。上游实体连接与连接池仍属于原实例，Redis 分享上下文与协调状态，不迁移实体 WS。

原连接丢失或上游明确拒绝旧 ID 时，网关在尚未交付内容或工具调用的条件下，最多恢复一次：移除 `previous_response_id` 并发送完整快照。加密推理/压缩项仅在原账号、凭证代次和兼容域均匹配时回放。祖先缺失、超限或兼容性无法确认时，返回 `status:409`、`code:previous_response_not_found`，供客户端重发完整输入；健康下游 WS 保持可用。原生 WebSocket 快照在 Memory 模式下仅保存在进程内；Redis 模式可在原绝对 TTL 内跨实例或重启恢复共享快照。

共享后端写入的异步与同步路径统一限制为最多 16 个在途写、64 MiB 在途逻辑正文、64 个等待者；在复制/编码之前获取额度，最多等待 5 秒。超过 64 MiB 的既有合法单条上下文可独占写入器，因此其逻辑上限为普通预算与最大在途单条的较大值，不会静默丢弃大快照。普通写入 I/O deadline 为 2 秒，关停同步写为 500 毫秒。饱和时响应收尾及同 WS 后续轮次可能等待写入额度；写失败后 L1 仍可服务，必须依赖该快照但 L1/共享后端均缺失时返回 503。

运维 API `/api/admin/ops/overview` 的 `request_memory` 提供正文预算、当前值、高水位与拒绝数，`response_cache_writer` 提供在途/等待写数、逻辑字节、超时和拒绝数；`response_cache.backend_write_failures` 统计后端写入失败。L1 `current_bytes` 是各快照逻辑大小之和，`shared_payload_bytes` 是去重后的正文大小；两者均不包含 JSON 编码副本、Go 分配器和容器开销。

这里的“字节”是保留 `json.RawMessage` 长度之和，不包含 map、切片、LRU、Go 堆或容器开销，因此不是 RSS 或进程内存硬上限。滚动升级时，新前端对旧后端缺失的设置使用 64/8/64 MiB 展示默认值、generation `0`；旧后端缺少 response-cache 运维对象时，前端显示兼容等待状态而不会崩溃。

### 调度配置

| 字段 | 类型 | 默认值 | 范围 | 说明 |
|------|------|--------|------|------|
| `MaxConcurrency` | int | 2 | ≥1（无上限） | 单账号最大并发请求数 |
| `GlobalRPM` | int | 0 | 0-∞ | 全局每分钟请求限制，0 表示不限 |
| `MaxRetries` | int | 2 | 0-10 | 原有有限重试预算，覆盖传输错误及既有可重试的 5xx（含 500/502/503/504）；`0` 禁用该预算 |
| `MaxRateLimitRetries` | int | 1 | 0-10 | 原有有限的 429 独立重试预算；`0` 禁用该预算 |
| `RetryIntervalMS` | int | 0 | 0-30000 | 普通重试前等待的毫秒数；`0` 保持立即重试 |
| `TransportRetryPolicy` | string | `rotate` | `rotate` / `sticky` | 传输错误重试时换号，或保留同一账号重试 |
| `SchedulerEngine` | string | `legacy` | `legacy` / `shadow` / `indexed` | 调度执行引擎；设置页可热切换，跨实例通过数据库 outbox 增量同步 |
| `FastSchedulerEnabled` | bool | false | - | 旧版兼容字段；新部署应使用 `SchedulerEngine` |
| `CodexForceWebsocket` | bool | false | - | 强制 Codex 上游走 WebSocket 长连接（复用连接池），更接近官方 CLI 体验；关闭时走原有 HTTP 请求 |
| `CodexWSKeepaliveEnabled` | bool | false | - | 启用上游 WS 空闲连接保活（后台仅发 Ping，不发起新请求、不消耗账号额度） |
| `CodexWSKeepaliveIntervalSec` | int | 60 | 10-600 | WS 保活 Ping 间隔（秒），仅在 `CodexWSKeepaliveEnabled` 开启时生效 |
| `CodexWSDownstreamKeepaliveSlots` | int | 8 | 0-32 | 每账号在推理输出结束后保留的空闲聊天上游连接数，超额按 LRU 回收 |
| `CodexWSStatelessSlots` | int | 8 | 0-32 | 每账号空白上游连接预算及无状态池扫描窗口 |
| `CodexWSHideUpstreamErrors` | bool | true | - | WS 上游最终失败时向客户端隐藏原始错误，返回统一友好提示；原始错误仍记录在后台日志/用量记录 |
| `CodexWSSilentRetryEnabled` | bool | true | - | WS 首包前遇到限流、额度耗尽、5xx、读取错误或超时时，静默换账号并重建上游 WS |
| `CodexWSSilentMaxRetries` | int | 2 | 0-10 | WS 首包前静默重试上限；`0` 禁用该预算 |
| `SchedulerMode` | string | `round_robin` | - | 调度模式：`round_robin`（轮询，按调度分权重排序）、`remaining_quota`（优先使用用量少的账号）或 `fill_first`（顺序耗尽：集中使用剩余额度最少的账号，耗尽/限流后切下一个）。索引引擎在同一优先级和健康档位内按最多 8 个可用候选的窗口比较实时占用；配额模式仍优先比较用量。窗口被过滤或并发占满时继续补选，不保证全池绝对最小占用。 |
| `AffinityMode` | string | `bounded` | - | 会话亲和：`bounded`（账号不健康或绑定空闲超过 10 分钟时重新挑号，活跃会话不轮换以保住上游 prompt cache）、`off`（每次重选）、`strict`（长期粘连） |

调度优先级先决定账号层级，同一优先级内再比较健康档位、调度分和当前负载；会话亲和只负责复用已绑定账号。多个最终用户共享同一个 API Key 时，下游可传 `X-Codex2API-Affinity-Key`，值会先哈希且仅用于本地账号绑定，不会转发给上游。

调度引擎的推荐上线顺序是 `legacy → shadow → indexed`：

- `legacy` 保留原有全池扫描，作为无停机回退路径。
- `shadow` 仍由 legacy 选号，每 64 次请求抽样一次索引可用性并在运维页展示一致/差异计数；它用于短时灰度，不建议长期承载全量流量。
- `indexed` 使用分层内存索引、稀疏 API Key 路由子池和事件驱动等待。账号数增长时，稳态选号不再复制或扫描完整账号切片。

索引选号的过滤器与准入回调在调度锁外执行，返回后重新检查候选代次、账号状态和并发；`Disabled` / `DispatchPaused` 同样阻止最终占位。已有会话绑定、容量借号保护和有状态续链的账号约束保持生效。

账号满载时，等待队列同时受全局与单个 API Key 上限约束，所有使用该账号池等待路径的协议和上游共用预算。HTTP 队列溢出返回 `503` 和 `Retry-After: 1`；已提交的 SSE 输出对应协议的失败事件，Responses WebSocket 返回带 `status:503` 的错误帧并保持连接可用，文案提示 1 秒后重试。该本地过载不会进入持续重试的上游换号循环，也不会被误报为账号额度耗尽。已有等待者不因调低上限而被取消；环境变量不是跨实例配额，也不限制已经在上游执行的请求。

队列内按 API Key 轮转，同一 Key 按可尝试请求的入队顺序唤醒。普通单槽释放只唤醒一个等待者；已有续链绑定和排除账号用于跳过不匹配的通知，剩余模型、分组和 scope 过滤仍在锁外执行，失败后把机会交给后续等待者。一轮通知最多尝试当前等待集合一次，同时最多有 8 个通知驱动的选号；密集释放合并为后续容量检查。公平性针对已排队的请求，不承诺绕过快路径新请求的全局先来先服务，也不保证不同过滤条件获得相同吞吐。SSE/WS 心跳不重新入队。每个有等待者的账号池只使用一个每秒恢复检查定时器，空队列自动停止；账号冷却自身的到期恢复通知仍然生效。

Codex 瞬时账号限流按 `15s → 30s → 60s → 120s → 240s → 300s` 退避。同一冻结窗口的并发 429 只推进一次；较长的真实 `Retry-After` 可延长该窗口（上限 5 分钟），普通重复 429 不顺延截止时间。短时冻结同样阻止 Spark 调度，但普通模型的 5h/7d 配额耗尽仍不占用 Spark 独立配额。短冻结不写数据库、不主动触发 WHAM 探测，到期直接恢复本地索引。原生 Redis/Memory 缓存保留限流类型和退避级别，并原子合并截止时间；迟到的短冻结不能覆盖配额或鉴权冷却。滚动升级期间旧实例无法识别新分类，建议完成全部实例升级后再评估短冻结行为。

运维 API 的 `scheduler` 指标新增 `fast_scanned_accounts`（实际候选检查数）、`fast_filter_checks`、`fast_acquire_failures`、`fast_lock_wait_ns` 和 `model_cooldown_cache_reads`。这些是本进程累计计数，宜取时间差计算每次选号成本；快路径命中不再代表没有扫描。`selection_duration_buckets` 为 `10us/100us/1ms/10ms/100ms/1s/+Inf` 累积直方图，覆盖与 `selection_total` 相同的普通/新会话选号，已有绑定的直接复用不计入该直方图。跨实例共享冷却与 outbox 不提供账号全局并发限制，并发名额仍由每个实例独立计数。

等待队列还暴露 `max_waiters`、`max_waiters_per_key`、`waiters`、`wait_rejected`（全部队列拒绝）、`wait_rejected_per_key`（其中因单 Key 上限被拒绝的子集）、`wait_granted`、`wait_duration_ns`，以及 `10ms/100ms/1s/10s/30s/+Inf` 的 `wait_duration_buckets` 累积直方图。等待耗时统计包含成功、取消和超时，拒绝入队不计入；`wait_wakeups / wait_granted` 的增量比可辅助观察无效唤醒，不能当作上游吞吐指标。Docker 部署应将两个新环境变量传给应用容器；项目标准/SQLite compose 的 `env_file` 会读取 `.env`，2004 专用 compose 可用 `environment` 覆盖。

启动会自动创建 `scheduler_outbox` 和 `maintenance_jobs` 及相应索引/触发器，PostgreSQL 与 SQLite 均无需手工迁移。多实例对账号、API Key、分组、代理和调度设置的变化按 outbox 水位增量重放；高频用量计数不会产生调度事件。环境变量 `CODEX_SCHEDULER_ENGINE` 一旦设置，会固定本实例引擎并覆盖管理后台值。

`ContinuousRetryPolicy` 是默认关闭的独立持续重试策略，持久化为 JSON：

```json
{
  "enabled": false,
  "catch_all": false,
  "categories": ["transport", "http_429", "http_5xx", "stream_error"],
  "status_codes": [],
  "error_codes": []
}
```

启用后，类别、精确 HTTP 状态码或精确上游错误代码任一命中即可持续重试；`http_4xx`、403、404、上下文错误以及“全部 `response.failed`”等宽泛或确定性故障需要管理员显式选择，501 则已由默认的 `http_5xx` 类别覆盖。普通自选模式不会把未选中的 `invalid_request` 或结构化安全策略拒绝自动升级为无限重试。

`catch_all` 是默认关闭的超级模式。开启后不再依赖已知类别或错误码清单；除明确的上游 `cyber_policy` 和已识别的无效输入图片终态外，任何真实上游 HTTP、传输、流读取、`error`、`response.failed` 或未知失败都会进入持续重试，包括永久额度、余额、鉴权、无效请求和其他结构化安全策略错误。明确的上游 `cyber_policy` 始终终止当前请求，不换号、不重放。文本推理只接受上游 HTTP `200` 及协议正常终态；其他状态、失败终态及无终态 EOF 都会丢弃整次尝试并继续。管理界面的超级开关会在一次保存中同时设置 `enabled=true` 和 `catch_all=true`；关闭总开关会同步清除 `catch_all`，避免隐藏启用。

无效输入图片终态只匹配结构化 `invalid_request_error` / `invalid_value` / `param=input`，且消息为 `The image data you provided does not represent a valid image.`（可带 `Please check your input and try again.`）。HTTP、流内错误和 Images 均停止重试，即使显式选择400、该错误码或超级模式也不例外。其他 `invalid_value`、通用400和瞬态错误沿用既有策略；网关不会删除或修复请求里的图片。

持续重试会把每次流式上游尝试完整暂存；失败整次丢弃，正常终态才一次性回放。目标端点等待上游响应头、读取响应体或流数据时保持下游连接：Responses、Chat Completions 和 Images 在首个保活周期到达时建立 SSE 200 并发送 `: keepalive` 注释，Messages 发送 Anthropic 原生 `event: ping`；Responses、Realtime 与 Live Sideband WebSocket 使用 Ping 控制帧。原生 Grok SSE 仍保留上游帧格式并允许插入保活帧。心跳提交 SSE 后，随后的上游错误会使用协议错误事件，不再改变 HTTP 200。非流式 JSON（包括 relay/native Responses、compact、Grok 图片和 Alpha Search，但不包括 Codex/GPT Images）使用标准 HTTP `102 Processing` 信息响应，不提交最终状态或 JSON；Cloudflare 收到 102 后仍要求在 125 秒内收到最终响应，因此它只能延长等待，不是无限期保活。`max_duration_seconds` 设置无限预算的墙钟时间上限（默认 600 秒，范围 1 到 900 秒），从请求第一次进入无限重试时开始，后续尝试不会重置。期限到达会立即取消上游并返回最近一次真实上游失败；仅在尚无失败可返回时使用 `504 upstream_timeout`。普通自选模式不会无限重试未选中的结构化安全策略拒绝；`catch_all` 可覆盖其他拒绝，但不能覆盖明确的上游 `cyber_policy` 或本地重试期限。

Codex/GPT Images 在 `stream=false` 或省略 `stream` 时不发送 HTTP 102、不提前提交 200，直接等待最终 JSON，避免部分反向代理错误转发信息响应；调用方仍需为完整生成时长设置足够的等待/空闲超时。其 `stream=true` 请求继续使用 SSE 心跳。此例外不改变 Grok 图片或其他非流式端点的 102 行为，也不改变重试和截止时间。

上述 HTTP/SSE 保活覆盖 `/v1/responses`（含 relay/native、stream 与 non-stream）、`/v1/chat/completions`、`/v1/messages`、`/v1/responses/compact`、`/v1/alpha/search`、`/v1/images/generations` 和 `/v1/images/edits`（Codex/GPT 仅覆盖 `stream=true`，Grok 图片的 HTTP 102 保活保持不变）；视频、image jobs 与 `POST /v1/live` 不启用这套保活。Claude 原生 Messages 的首字前及已提交流保活继续由 `stream_keepalive_enabled` 共同控制，缺省为开启。

配置 API Key 模型请求次数预算时，额度准入完成前不会因保活提交 SSE 200；准入或重试也不会重新开启已关闭的 Claude 保活。普通 Responses、Chat Completions 和 Messages 请求在下游取消后停止发送心跳，并沿用最多 5 秒的上游 usage 补读窗口；持续重试的响应读取仍随下游取消立即结束。

单次流式尝试的暂存上限为 64 MiB，前 8 MiB 使用内存，之后写入立即 unlink 的 mode-0600 临时文件；暂存超限或存储失败会作为本地错误立即停止。当前没有跨请求的进程级暂存总预算，高并发环境需要另行限制并发并监控内存与临时磁盘。Responses HTTP 等待期间若 SSE 心跳已提交响应头，最终成功账号的 `X-Codex-Turn-State` 无法再补发，因此实现会省略该头而不会转发失败账号的状态；无法安全展开为自包含请求的账号绑定 continuation 也不会强行换号。

客户端取消、下游写失败、WebSocket 断开、入口校验、账号池/并发调度、本地提示词或输出策略拒绝、暂存资源失败和成功回放失败都立即结束，绝不作为上游错误继续轮换。普通图片请求仍以 5 次为上限，普通 Grok 图片/视频创建仍以 3 次为上限；一旦错误被持续策略选中（含 `catch_all`），就会越过普通上限，直到成功或客户端取消。图片/视频创建可能重复生成和重复扣费，因为上游未必支持可靠幂等键。超级模式还可能持续消耗 token、请求次数、余额、账号配额、暂存内存与磁盘，并长期占用 API Key 与 scope 并发槽位、阻塞较新的请求，必须显式承担风险后开启。

明确的上游 `cyber_policy` 是不可覆盖的安全终态：普通自选与超级模式都会立即停止当前请求，保留本地审计与 signed decision，并按现有策略写入 conversation lock 和已验证用户冷却。它不会作为中间失败被透明吞掉，也不会轮换其他账号重放同一请求。

持续重试等待取 `retry_interval_ms`、带抖动的指数退避（250ms 起步，30 秒封顶）以及有效 `Retry-After`（最多 5 分钟）中的较大值。即使上游持续返回很小的 `Retry-After`，本地退避仍会增长，避免无限模式形成高频请求循环。

### 测试配置

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `TestModel` | string | "gpt-5.5" | 测试连接使用的模型 |
| `TestContent` | string | "hi" | 测试连接发送给上游的用户输入内容。多行时每次随机抽取一行；支持 `{{time}}`、`{{date}}`、`{{datetime}}`、`{{timestamp}}`、`{{rand}}`、`{{rand:min-max}}` 变量 |
| `TestConcurrency` | int | 50 | 批量测试并发数，范围 1-200 |

### 代理配置

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `ProxyURL` | string | "" | 全局代理 URL |
| `ProxyPoolEnabled` | bool | false | 启用代理池。开启后未绑定账号从启用代理中粘性分配；绑定到已禁用/测挂托管代理的账号不会直连；池空且无全局代理时拒绝调度 |
| `ResinURL` | string | "" | Resin 粘性代理池地址（含 token，形如 `http://127.0.0.1:2260/<token>`）。日志与设置接口只回显打码后的 `scheme://host` |
| `ResinPlatformName` | string | "" | Resin 侧平台标识。与 `ResinURL` 同时填写才启用，清空任一即禁用 |

#### 出口链路优先级

Codex 渠道的出站有三套配置并存，生效关系是固定的、逐层覆盖而不是叠加：

1. **Resin 反代**（全局）：启用后 Codex 渠道所有携带账号身份的出站（`/responses`、compact、WebSocket、wham 用量/重置券/订阅查询、客户端遥测、令牌刷新）全部改经 Resin，出口 IP 由 Resin 按账号粘性提供。此时下面第 2 层选出的代理只保留在审计标签里、不参与拨号；代理池的 fail-closed（池空、绑定的托管代理已禁用）对 Codex 账号也不再成立，账号不会因此被跳过。
2. **代理链**：账号 `proxy_url` > 分组代理 > 代理池（按账号 ID 粘性）> 全局 `ProxyURL`。
3. **直连**：代理池关闭且以上都为空时直连上游。

Claude / Grok / Antigravity 等中继型账号不经 Resin，始终按第 2、3 层解析。管理后台在「系统设置 → Resin」卡片、代理池页顶部与 Codex 账号列表的代理徽章上标出当前由谁承担出站；设置接口的只读字段 `codex_egress` 给出同一结论（`mode` 为 `resin` 或 `proxy_chain`）。

### 账号级设置（单账号）

以下字段存储在 `accounts` 表中，可通过管理后台账号详情或 API 按账号单独设置：

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `credit_enabled` | bool | false | 标记账号为信用计费模式 |
| `credit_skip_usage_window` | bool | false | 跳过 7 天/5 小时用量窗口惩罚（适用于信用账号） |
| `score_bias_override` | int/null | null | 手工覆盖调度权重分，`null` 跟随套餐默认 |
| `base_concurrency_override` | int/null | null | 手工覆盖基础并发值（`≥1` 无上限）；`null` 时先继承所属分组的最小有效值，再回退到全局默认 |
| `scheduler_priority` | int/null | null | 严格调度优先级（`-100..100`）；`null` 恢复默认值 `0` |
| `skip_warm_tier` | bool | false | 跳过 warm 层级；仅把 warm 提升为 healthy，不覆盖 risky/banned |

账号列表的批量编辑支持分数偏置、基础并发、调度优先级、标签和分组。勾选某个数值字段但保持输入为空时，会发送 `null`，将该字段重置为继承值或默认值；未勾选的字段保持不变。

### OpenAI Responses 中转账号的请求身份

在账号页添加或编辑 OpenAI Responses 中转账号时，可通过「请求身份模式」设置账号凭据字段 `responses_identity_mode`。该设置仅影响此类 API Key 中转账号，Codex OAuth 账号保持原有行为。

| 值 | 界面选项 | 行为 |
|------|------|------|
| `codex` | Codex 兼容（默认） | 保持现有 Codex 请求身份构造，并沿用 Codex 安装标识、身份透传设置。已有账号未保存此字段时也使用该模式 |
| `api` | 普通 API | 不添加网关生成的 Codex 身份头或安装标识 metadata；保留实际调用方携带的身份和 metadata |

普通 API 模式下，「Codex 安装标识」与「Codex 身份透传」设置不参与请求构造，但已保存的值不会被清除；切回 Codex 兼容后恢复生效。实际调用方已有的身份标记优先于账号自定义头，不会因选择普通 API 或设置空自定义头而被抹除。其他自定义头继续按原有规则处理。

该模式覆盖此账号的 HTTP/SSE、上游 WebSocket、compact、模型获取和账号测试；Chat Completions 请求转入此账号时也使用该模式。可选的 Sub2API 倍率探针复用同一请求头构造逻辑。`responses_upstream_transport` 独立控制传输方式，两种身份模式均可选择 HTTP 或 WebSocket。

普通 API 模式的上游 WebSocket 按实际握手身份隔离独立请求；显式携带 `previous_response_id` 续接父响应时，若其他身份和控制字段不变，仅 `X-Client-Request-Id` 改变，可继续使用父响应的存活连接，并保留其最初的握手头。父连接已经断开、过期或被回收时，仍按现有完整历史回放规则处理。

此设置只控制网关生成的身份信息，不保证 Responses 的所有字段原样透传，也不改变上游认证、模型权限或计费规则。管理 API 字段与默认值见 [OpenAI Responses 中转账号](API.md#openai-responses-中转账号)。

### 中转账号的档位计费

添加或编辑自定义 OpenAI Responses 中转账号时，可开启「忽略中转返回的 default 档位」。仅在已确认中转按快速档收费、回显值仍为 `default` 时使用。官方 OpenAI 地址不启用该选项。修改地址后界面会清除勾选。

全局计费策略为 `actual` 时，开启此项会保留实际发出的 Fast 或 Ultrafast 费用，明确回传的 `flex` 等更低档位仍可降价。日志保留请求档位、上游实际档位和计费档位。全局策略为 `requested` 时仍按请求档位计费。

### 分组级基础并发

账号分组可设置 `base_concurrency_override`（`≥1`，无上限，`null` 表示不覆盖）。基础并发按“账号显式覆盖 > 所属分组中最小的有效值 > 全局 `max_concurrency`”解析；最终动态并发仍会受健康档位、用量保护和智能配速限制。

### WebSocket 连接池与 1009 降级

- 管理后台 **设置 → WebSocket（Codex 上游）→ 聊天续链连接保留数**（`codex_ws_downstream_keepalive_slots`）限制每账号在 Codex 输出完毕、等待用户继续输入时保留的空闲聊天上游连接数，默认 8、范围 0～32，所有 Key 共用，保存后热更新。设为 0 时聊天输出收尾即关闭上游连接，后续通过仍有效的上下文恢复。拨号及推理中的连接不占空闲保留额度；普通会话、无状态客户端、overflow、一次性连接与后台执行道的聊天输出收尾后，均按相同规则保留。
- 原 `codex_ws_stateless_slots`（空白预热连接保留数）独立限制每账号未承载用户聊天上下文的空白连接，并控制无状态连接池扫描窗口，默认 8、范围 0～32。没有聊天输入、指令、工具定义、模板或续链 ID 的明确预热请求使用空白预算。首次在空白连接上开始聊天前，连接退出空白预算，进入推理状态，输出结束后才进入聊天空闲保留池；两个保留池不互相占位。设为 0 时不扫描通用池、不保留空白连接，预热请求仍可临时建连并在收尾后关闭。两项之和是正常空闲保留量，不是全部实体连接的硬上限；推理连接另外由原账号/Key 请求并发约束。
- 连接预算独立于 `DynamicConcurrencyLimit`。API Key 和账号的请求并发继续沿用原配置、队列与计数方式。例如 4 个 Key 各限并发 3、账号限并发 3，仍最多同时处理 3 个请求；若希望保留 12 个独立聊天会话的上游连接，可将“聊天续链连接保留数”设为 12 或 16，不会自动修改现有配置。
- 空白拨号仍按原预算原子预留；聊天拨号、在途以及摘池后的收尾只登记实体 socket 生命周期，直到实际关闭后幂等解除登记。聊天推理可以在空闲保留池已满时正常开始，不会因这个设置返回 503；原来的 Key/账号请求并发和 busy 等待规则继续生效。
- 聊天输出收尾后更新最后业务使用时间，空闲聊天连接超过上限时按 LRU 关闭最久未使用的连接，包括仍有有效续链绑定的连接。回收在账号锁下复验连接身份和 pending 请求，跳过在途请求、拨号及空白连接；旧连接的晚到回调不会影响新连接。被回收会话再次输入时，可从仍有效且兼容的完整上下文快照重建上游连接。空白预算不足时仍可能返回 `503 upstream_ws_connection_capacity_exceeded`。
- 下调聊天保留数后，取连、输出收尾或每 30 秒后台巡检会按新上限淘汰最旧空闲连接；推理不受影响。普通模式下，曾用于用户聊天的上游 WS 在最后一次业务使用后闲置 30 分钟也会关闭，Ping/Pong、下游连接保持打开和后台元数据不续期。空白连接不受聊天闲置限制，弱网模式及到龄轮转沿用原规则。
- 空闲回收会实际关闭旧上游 socket，清除对应会话和续链绑定。后续请求重新握手创建新的上游 WS，并在需要时恢复完整上下文；旧连接的晚到清理不会移除同池键下的新连接。
- `CODEX_WS_STATELESS_ONESHOT=1` 禁止通用槽位复用；响应正常收尾后，有有效续链绑定的连接按聊天空闲上限保留，无绑定的一次性连接直接销毁。异常或未完整消费的响应继续销毁对应坏连接。
- 连接关闭日志区分本地回收、空闲超时、到龄轮转、上游关闭帧与网络错误，并记录关闭码、续链绑定状态和剩余连接数。Redis 继续用于完整续链快照及恢复元数据，实体连接预算在单实例内协调。本地与 Redis 上下文默认保存 45 分钟，覆盖聊天连接 30 分钟空闲回收后的恢复窗口；缓存容量淘汰、账号不兼容或已过期仍可能使恢复失败。
- 带 `previous_response_id` 的请求只取回原连接，并复验账号、模型、出口和客户端身份；忙时可取消地等待，遵守现有 busy 等待上限。等待耗尽返回 `status:503`，API Key 并发拒绝返回 `status:429`，均保留下游 WS 供下一轮使用。
- 「超大请求直发 HTTP」默认开启。Codex 上游 WebSocket 握手若返回有效的 `x-codex-websocket-max-message-bytes` 正整数，网关会在发送前比较最终 `response.create` 消息压缩前的 UTF-8 字节数。仅当消息大于上限时，支持降级的请求才跳过 WS 上传，沿用本次账号和代理改走 HTTP。下游 WebSocket 可继续使用。
- 该上限仅对当前连接生效，复用时沿用，重连时重新读取。握手头缺失、重复或无效时沿用原有 1009 处理。预判超限不会改变进程内的自学习阈值。关闭 `codex_ws_size_router_enabled` 或设置 `CODEX_WS_SIZE_ROUTER=off` 可同时关闭预判和自学习，实际发生 1009 时仍可降级。
- 上游在尚未向下游输出内容时返回 close 1009，或本地读取触发等价的 read-limit 错误，网关会保留同一账号租约和已解析代理，最多降级一次 HTTP。
- 1009 属于传输限制，不降低账号健康度，也不触发鉴权探针；一旦已向下游输出内容，就不会再发起 HTTP 降级，避免重复请求和重复计费。

### WebSocket 会话降级与恢复

后台的「WebSocket 异常自动降级」适用于通过 Codex 上游 WS 发送的 Responses（HTTP 和 WebSocket 入口）、Chat Completions 和 Messages。下游协议保持不变。管理员可通过 `/api/admin/settings` 调整以下字段，保存后对新请求生效。

| 字段 | 默认值 | 说明 |
|------|--------|------|
| `codex_ws_fallback_enabled` | `true` | 允许 WS 传输失败时切换到 HTTP/SSE |
| `codex_ws_fallback_cooldown_seconds` | `300` | 基础冷却时间，范围 1–86400 秒 |
| `codex_ws_fallback_respect_retry_after` | `true` | 采用更长的握手 `Retry-After` 等待时间，支持秒数和 HTTP 日期 |
| `codex_ws_fallback_session_on_426` | `true` | 握手返回 426 时直接切换，同一会话保持 HTTP 直到会话过期。关闭后 426 沿用原有错误处理 |

- 遇到网络中断、提前断流或握手 500、502、503、504 时，先按入口的重试配置处理。持续重试模式下，WS 传输重试仍受有限次数约束，未指定正数上限时最多重试 2 次。切换后 HTTP 沿用原有重试策略和总超时。
- 重试耗尽时，尚未输出内容的请求沿用本次账号和代理改走 HTTP。已经向客户端发出内容的请求只记录冷却，当前请求不重放。鉴权、限流、策略拒绝、首字超时、本地连接池繁忙和消息体积限制均不触发会话冷却。
- 冷却期间的 HTTP 请求不会推迟恢复时间。冷却结束后，下一次符合条件的新请求使用新的 WS 连接。若上一轮依赖原连接的 `previous_response_id`，仍须通过已有的上下文快照恢复，快照过期可能导致续链失败。
- 冷却按调用方、会话、账号凭据版本和出口隔离。缺少明确会话标识时，原生 WS 仅在同一下游连接内共享，普通 HTTP 仅本次降级。设置保存在数据库中，冷却状态只保存在本实例内存，最多 8192 条。426 会话闲置 45 分钟后过期，缓存淘汰或实例重启也会清除记录。多实例部署可通过会话粘性路由保持同一实例处理。

### 连接池配置

| 字段 | 类型 | 默认值 | 范围 | 说明 |
|------|------|--------|------|------|
| `PgMaxConns` | int | 50 | 5-500 | PostgreSQL 最大连接数 |
| `RedisPoolSize` | int | 30 | 5-500 | Redis 连接池大小 |

### 自动清理配置

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `AutoCleanUnauthorized` | bool | false | 自动清理 401 账号 |
| `AutoCleanRateLimited` | bool | false | 自动清理 429 账号 |
| `AutoCleanFullUsage` | bool | false | 自动清理满用量账号 |
| `AutoCleanError` | bool | false | 自动清理错误状态账号 |

### Codex 重置券自动使用

系统设置中可以独立选择三种触发条件。初次安装均关闭，升级保留原有长窗口和临期配置。

| 触发条件 | 设置字段 | 生效条件 |
| --- | --- | --- |
| 5h 耗尽 | `auto_reset_credits_on_5h_exhaustion_enabled` | 共享的 5 小时窗口达到 100%，默认关闭，开启后可能更快耗尽重置券 |
| 长窗口耗尽 | `auto_reset_credits_on_exhaustion_enabled` | 共享的 7 天或月度窗口达到 100% |
| 重置券临期 | `auto_reset_credits_enabled` | Plus / Pro 的可用重置券进入 `auto_reset_credits_before_expiry_min` 指定的临期范围 |

启用后立即检查，随后每 5 分钟检查一次。耗尽判断使用实时上游数据，并要求重置时间尚未到达。Spark 专属额度和未知长度的窗口不触发。多个条件同时满足时优先处理临期券，每个账号每轮最多使用一次。消费前再次读取已保存的设置。暂停调度或禁用的账号不参与自动消费。

### 5h 窗口自动激活

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `AutoActivate5hWindowEnabled` | bool | false | 5h 窗口重置后自动发送一次最小真实 `/responses`，用于启动下一轮 5h 计时（issue #581）。默认关闭，开启会消耗少量真实额度。只对上游明确返回 5h 窗口和重置时间的账号生效；每个窗口最多一次。账号不可用、被自动暂停或没有 5h 窗口时跳过。不调用 `rate-limit-reset-credits/consume`，也不同于零成本 `wham/usage` 到点探针。 |

### 惰性模式下的 OAuth 授权保活（Codex / Claude）

管理设置 `codex_oauth_keepalive_enabled`（默认 `false`）允许惰性模式单独运行 Codex Token 续期。它使用现有 `background_refresh_interval_minutes` 巡检间隔和 AT 到期前 5 分钟的阈值，不改变额度冷却、不启用生成探针，也不影响 Claude、Grok 或 Antigravity 的刷新策略。普通模式本来就运行 Codex 续期，不依赖此开关。

管理设置 `claude_oauth_keepalive_enabled`（默认 `false`）允许惰性模式单独维护 Claude OAuth 账号授权：

- 仅对带有有效 Refresh Token 的 Claude OAuth 账号执行，自动跳过 API Key、Setup Token、人工停用（禁用调度）以及已确认永久失效的账号。
- 复用现有 `background_refresh_interval_minutes` 巡检间隔，在 AT 到期前 30 分钟内触发续期，并在 5h/7d 限流冷却期间保留原有冷却状态不变，不触发用量/恢复/生成探针，也不影响 Codex、Grok、Antigravity 或 Kiro。
- 复用跨实例共享 OAuth 刷新租约与不可取消落库重试，避免后台保活与请求触发的按需刷新并发消费同一 RT。
- 区分可重试的网络/限流/5xx 错误（指数退避并尊重 429 `Retry-After`，不误标封禁）与明确的永久 OAuth 失败（如 `invalid_grant`），账号详情页展示脱敏后的最近续期时间、提示与下次自动重试时间。
- 后台静默时段（`background_quiet_hours`）优先级高于 OAuth 保活：静默期间会暂停 Codex/Claude 后台续期；若静默时长覆盖 Claude AT 有效期，AT 会在静默结束后或首次业务请求时按需续期。

Codex 刷新新增 `codex_oauth_refresh_attempts` 保护表，启动时自动创建，兼容 PostgreSQL 与 SQLite。表内只保存旧 RT 的 SHA-256 指纹、刷新操作 ID 和开始时间，不保存明文 Token。成功保存全部相关凭据后删除记录；结果不确定的记录保留，防止跨实例或重启后重复消费旧 RT。已有凭据无需重新导入；已经失效的授权需重新登录恢复。

### 安全设置

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `AdminSecret` | string | "" | 管理后台密码（数据库存储） |
| `AllowRemoteMigration` | bool | false | 允许远程迁移（需设置 AdminSecret） |

---

## API Key 来源 IP 白名单

在「API Keys」创建密钥时展开「高级限制」，或编辑已有密钥并进入「高级限额」，在「来源 IP 白名单」中填写客户端出口 IP 或 CIDR。每行一个，也可用逗号分隔，最多 128 条。下面的示例允许一个 IPv4 地址、一个 IPv4 网段和一个 IPv6 网段，部署时请换成实际出口地址。

```text
192.0.2.10
198.51.100.0/24
2001:db8:42::/48
```

- 留空时不限制来源。启用后，来源必须命中至少一条规则。IPv4 映射的 IPv6 地址按 IPv4 匹配。域名、端口、带区域标识的 IPv6 和通配符均不支持。
- 网关会逐请求检查来源，包括模型列表、生成、结果读取、公共用量和生图门户。未命中或无法识别时返回 403。Responses WebSocket 在握手和后续 `response.create`、`response.steer` 时检查，不中断已开始的生成。
- 修改单个密钥无需重启。规则保存在原有 `api_keys.limits` 中。多实例部署请先升级全部实例再开启限制，旧实例不会执行这项检查。跨实例更新遵循[鉴权缓存](#api-key-鉴权缓存)的失效机制。
- 在后台只修改白名单时，保存操作会保留最新的额度、过期时间、账号分组和其他限额。校验失败会提示第几条规则有误，原白名单保持不变。

**先确认网关识别的客户端 IP。** 用量日志中的客户端 IP 与白名单使用相同的解析方式。直连部署建议设置 `CODEX_TRUSTED_PROXIES=none`。经反向代理部署时，只信任实际代理的地址，并确保入口代理覆盖客户端传入的 `X-Forwarded-For` 和 `X-Real-IP`，避免直连客户端从受信任网段传入自己的转发头。

默认可信代理为 `127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16`。若所有客户端在日志中都显示为同一个代理 IP，请先修正转发配置。把该代理 IP 加入白名单会放行经过该代理的所有客户端。更改环境变量后需重启服务。

## API Key 模型周请求次数预算

在管理后台 **API Key → 高级限制** 中，可以为同一个 Key 给指定模型分配每周调用次数。例如 `gpt-6*` 每周合计 50 次，用完后其他未匹配模型仍可调用；不配置 `model_request_limits` 时保持原有行为。次数由管理员分配，系统不会假设某个上游套餐的每周额度。

通过创建或更新 API Key 接口配置 `limits.model_request_limits`：

```json
{
  "limits": {
    "model_request_limits": [
      {
        "model": "gpt-6*",
        "window": "week",
        "max_requests": 50,
        "timezone": "Asia/Shanghai",
        "reset_weekday": 1,
        "reset_time": "00:00"
      }
    ]
  }
}
```

| 字段 | 说明 |
| --- | --- |
| `id` | 服务端生成的稳定规则 ID；新增规则省略，修改次数上限或调整顺序时保留 |
| `model` | 最终映射后的模型名，支持精确名称和 `*` 通配；一条规则的所有匹配模型共享次数 |
| `window` | 当前仅支持 `week`，省略时默认为 `week` |
| `max_requests` | 每个固定周窗口的请求次数上限，必须为正整数 |
| `timezone` | IANA 时区，默认 `Asia/Shanghai`，与服务器 `TZ` 独立 |
| `reset_weekday` | 重置星期，`1` 为周一，`7` 为周日，省略或 `0` 时默认为周一 |
| `reset_time` | 时区内的重置时间，`HH:MM`，默认 `00:00` |

周窗口按指定时区的日历计算，包括夏令时变化。窗口是固定周期，例如上海时间本周一 00:00 到下周一 00:00；它与现有金额、Token 的滑动 `7d` 限额独立，所有限制同时生效。命中多条模型规则时，各条规则都要有余额并各计一次，因此可以同时配置 `gpt-6*` 系列总预算与 `gpt-6-astra` 单模型预算。

计数单位是一个外部 HTTP 请求，或 WebSocket 连接中的一个 `response.create`。全局和账号模型映射完成后，网关在尝试向上游发送时原子扣额；内部换号、传输回退与重试复用同一请求身份，同一规则最多计一次。已经尝试发送的请求即使失败、超时或取消也计入，入口校验、无可用账号和发送前拒绝不计入。客户端重新发起请求属于新请求。若内部重试映射到另一模型，则新命中的规则也需要额度。跨周继续重试不重复扣同一规则，已扣次数仍归属首次扣额窗口。

规则的 `id` 与模型匹配条件、时区及重置安排共同标识一个预算。已有规则只允许修改 `max_requests` 或列表顺序，保留已用次数；模型或重置安排需要变化时，删除旧规则并新增规则，新规则从零计数。提高次数上限立即提供更多余额；将上限调低到已用次数以下会停止放行该规则。更新请求不带 `limits` 时保留全部限制；传入 `limits` 时按完整限制对象替换，`model_request_limits: []` 移除模型周预算。

计数与请求幂等记录保存在 PostgreSQL / SQLite 的独立表中，启动时自动创建。PostgreSQL 多实例共享同一权威计数；SQLite 轻量模式使用相同语义。重启服务、清理 Redis/内存缓存、删除用量日志或重置金额额度不会清零模型周预算，到下一窗口自然获得新额度。扣额数据库不可用时，有模型周预算的相关请求返回服务不可用，避免并发超发。

后台 Key 编辑窗口和公开 `/key-usage` 页面展示本周已用、剩余、上限及下次重置时间。展示不受用量图表的 `today` / `7d` / `30d` / `all` 筛选影响，始终显示规则当前周窗口。该预算用于分配网关调用次数，不保证与上游套餐的计量口径相同；超额响应与查询接口见 [API 文档](API.md#api-key-模型周请求次数预算)。

---

## 模型与价格自动更新

在管理后台「模型定价 → 价格同步」开启「自动更新模型与官方价格」，勾选需要的来源并保存间隔：OpenAI 对应 Codex、xAI 对应 Grok、Anthropic 对应 Claude。默认关闭，默认间隔为每天，可设为每小时；已开启官方价格轮询的部署升级后，所选渠道自动获得模型发现功能。

每轮并行刷新所选渠道的模型目录，所有发现任务共用 30 秒预算，随后同步包含新型号的官方价格。Codex 读取官方目录并按套餐抽样获取账号清单；Grok 按套餐抽样刷新账号状态及模型目录；Claude 按套餐抽样刷新清单并写回同组账号，API Key 账号逐个刷新，成功后失效目录缓存。Grok、Claude 复用「刷新全部模型」的账号筛选和更新规则，需要有可刷新的对应渠道账号。

无需客户端先请求模型清单，也无需修改内置模型列表或重启服务。没有 ChatGPT 账号时仍可通过官方目录发现 Codex 模型；实际调用权限由账号及上游决定。

Codex 注册表中管理员禁用的模型不会重新启用，账号清单学习只增加模型，不因单个账号缺少权限而删除模型；官方目录来源的非内置旧条目沿用现有同步清理规则。Grok、Claude 成功刷新后按上游结果更新账号目录。所有渠道的手工价格优先于同步价。单渠道发现失败不阻断其他渠道刷新及后续价格同步，失败会在同步警告和服务日志中报告；未公布价格的新型号暂用现有兜底价，后续轮询获得价格后自动生效。

价格同步读取官方 HTML 网页，按列名识别价格，不解析 Markdown。OpenAI 折叠模型从页面内嵌数据补全，长上下文价读取该页面引用的官方价格组件，仅解码数据而不执行脚本；结构变化时拒绝不完整价格并进入参考来源回退。写入前校验表格结构、数值类型、非负有限价格、缓存读取价不高于对应输入价，以及已知模型的长上下文档位。官方抓取失败、格式变化、价格校验失败或模型缺价时，按模型依次尝试 **LiteLLM → models.dev → 项目默认 pricing.json**；仍无有效价格时清除该模型旧的同步覆盖，恢复内置默认定价。已获取的高优先级价格不会被后续来源覆盖，未勾选的渠道不受影响，管理员自定义价格始终优先。

「参考 JSON 来源」提供 LiteLLM、models.dev、项目默认及自定义 URL 的手动导入。LiteLLM 的每 token 单价会转换为页面统一的 USD / 1M tokens；第三方目录只使用 OpenAI、Anthropic、xAI 第一方条目，避免混入转售商价格。自动回退顺序固定，不改写手动导入 URL。成功回退和使用内置默认价通过同步结果的普通提示展示；最近警告仅记录抓取、解析及校验异常。gpt-image-2 的 2K/4K 变体缺少独立价目时继承基础模型 token 价，仍可分别设置自定义价格。

Daybreak 派生别名（如 `gpt-6-sol-daybreak-blue`、`gpt-6.1-sol-daybreak-blue`）按基础型号同步完整标准、Fast 和长上下文价格，不要求参考 JSON 单独收录别名。别名有精确价目时优先采用；别名自定义价优先，基础模型自定义价也不会被别名同步价压过。未查到基础型号价格时继续按既定来源顺序回退。官方 `gpt-daybreak-blue-latest`、`gpt-daybreak-red-latest` 的默认快照目前分别是 `gpt-5.6-sol`、`gpt-5.6-cyber`；Cyber 使用独立公开定价，不再按 Sol 兜底。来源：[Daybreak 指南](https://developers.openai.com/api/docs/guides/daybreak)、[官方价格页](https://developers.openai.com/api/docs/pricing)。

Antigravity 模型仍使用「刷新全部模型」。「立即同步官方价」保持仅同步价格，模型发现由定时轮询执行。新协议、特殊权限或特殊计费规则仍可能需要更新程序。

---

### 持久推理与后台任务

在管理后台的「系统设置 → Codex → 持久推理与后台任务」中调整。也可通过 `PUT /api/admin/settings` 单独更新下列字段。

| 字段 | 默认值 | 含义 |
| --- | --- | --- |
| `persistent_first_token_timeout_seconds` | `600` | 0–86400 秒。持续推理的首字等待取该值和全局首字超时的较大值。设 0 跟随全局，全局关闭时仍关闭 |
| `persistent_silence_exempt` | `true` | 持续推理期间跳过 Codex WebSocket 的业务帧静默超时。Ping/Pong、连接断开、取消和普通轮次的超时仍然有效 |
| `background_responses_enabled` | `false` | 允许 [HTTP Responses 后台任务](API.md#responses-后台任务)。关闭后已有任务仍可查询、取消并结算 |
| `response_binding_ttl_hours` | `25` | 25–168 小时。用于新建后台任务和可存储的持久推理 HTTP 中转响应，保留原 Key、上游账号和凭据版本等路由信息 |

启动时会自动为 SQLite 和 PostgreSQL 增加 `system_settings.persistent_settings` 和 `response_bindings`。绑定表只记录路由、状态和结算所需元数据，不保存提示词、推理内容、完整回答或密钥原文。请求记录和响应缓存仍遵循各自的配置。增大绑定保留时间不会延长上游数据保留期、普通会话粘性、无状态历史缓存或单条 WebSocket 的寿命。

后台创建沿用请求鉴权、模型权限和限额，未完成的后台任务另按 Key 的最大并发数限制。提交不自动切换账号重试。即使没有客户端轮询，服务也会定期向上游查询，首次约在受理 15 秒后，未完成时通常每分钟一次。重复查询、流式终态与自动轮询共用一次数据库结算。上游不可用、凭据变更或长期停机都可能妨碍结算，应在更换账号凭据前确认后台任务已结束。过期绑定按小时清理。

### GPT-6.3 Astra 计费

`gpt-6.3-astra`、日期快照和固定推理强度后缀共用独立的[模型价目](https://developers.openai.com/api/docs/models/gpt-6.3-astra)。下表按每百万 Token 的美元价格计算。Fast 费率为同档标准价的两倍。

| API 请求 | 输入 | 缓存读取 | 输出 | 缓存写入 30 分钟 / 12 小时 |
| --- | ---: | ---: | ---: | ---: |
| 输入不超过 272,000 Token | 8 | 0.40 | 40 | 10 / 20 |
| 输入超过 272,000 Token | 16 | 0.80 | 60 | 20 / 40 |

网关对官方 Codex 订阅的 6.3 Astra 请求默认免收长上下文附加费。管理员显式填写的长档价格优先。API Key 中转按 API 档位核算。历史记录不回填订阅标识。接口沿用 `cache_write_5m` 和 `cache_write_1h` 两个短、长缓存写入字段，6.3 Astra 对应 30 分钟和 12 小时。

## 生图按张计费

在管理后台 **模型定价**（`/admin/model-pricing`）找到图片模型，把「用户生图计费」切换为「按成功图片张数」，填写大于 0 的每张美元单价后保存。默认仍为 Token 计费；恢复默认价格会同时恢复 Token 计费。例如单价 `$0.05`，成功返回 2 张图片扣 `$0.10`，Key 的 `$10` 额度剩余 `$9.90`。

- 按实际成功图片张数收费，不按 HTTP 请求数收费；失败、取消和内部重试不收图片费用。多图任务部分成功时只结算成功部分。
- 图片 API（`/v1/images/generations`、`/v1/images/edits`，含流式）在成功响应后记账；工作台任务在图片保存完成后结算，无法保存或解码的结果不收费。
- Token 价格继续核算上游成本（`account_billed`）；用户费用（`user_billed`）按张计算，用于 Key 累计额度、总消费及分组/账号预算，不额外叠加 Token 费用。文本模型通过 Responses 内嵌图片工具的请求仍沿用 Token 计费。
- 每条用量记录保存计费方式、单价和收费张数，调价不重算历史记录。配置按实际生效的模型定价键匹配：GPT Image 2.5 的日期和 2K/4K 别名共用对应 Flare/Sunburst 价格；GPT Image 2 的基础、2K、4K 模型可分别设置。
- 公开工作台在生成按钮上方显示所选模型的每张单价，Key 旁显示剩余额度。额度沿用异步结算机制；这不是预扣余额或并发余额预留，并发/批量请求仍可能超过剩余额度。

---

## 降智检测与目标分组

管理后台「降智检测」支持 Codex 和 Claude 账号。「新增账号默认检测」只影响之后创建的账号，不会修改已有账号的检测开关。

- 自动处置为「不自动处置」或「暂停业务调度」时，两个通道的新账号均按默认开关决定是否参与检测。
- 自动处置为「切换分组」时，仅与目标分组通道一致的新账号默认参与检测；其他通道的账号仍可正常创建。目标分组不存在或通道不兼容时，新账号不自动参与检测。
- 当前配置只有一个目标分组。已有账号同时启用了两个通道的检测时，保存切组策略会返回冲突账号的 ID、名称和通道。页面可查看账号检测记录，或关闭所列账号的自动检测后重新保存；超过 200 个冲突时分批处理。关闭检测不会关闭账号的业务调度，也不会删除检测历史或已有处置的恢复状态。
- 升级会替换 SQLite 和 PostgreSQL 的新账号触发器，但保留已有账号的检测开关。旧版本产生的冲突需要通过上述入口处理；仅关闭「新增账号默认检测」不会清除已有冲突。

### 自适应降智检测

降智检测支持可配置上限的指数退避、恢复加速与复发记忆。默认关闭，配置与状态迁移规则见 [自适应降智检测](INTELLIGENCE_BACKOFF.md)。

---

## Codex 出站 attestation

Codex HTTP、WebSocket 和 Live 共用出站证明服务，按最终 User-Agent 选择平台：
Windows 自动发送平台不可用状态，Linux 不自动补头，macOS 尝试原生 DeviceCheck，
生成失败时发送桌面端对应的内层错误状态。证明统一由本项目生成，忽略客户端及账号
自定义请求头中的 `X-Oai-Attestation`；Live sideband 复用服务端冻结的建连结果。
无需新增环境变量或数据库设置；详见 [平台矩阵、Mac 依赖与 Live 快照](CODEX_ATTESTATION.md)。

---

## 配置文件示例

### 标准生产环境 (.env)

```bash
# ============================================================
# Codex2API 生产环境配置
# ============================================================

# 服务配置
CODEX_PORT=8080
ADMIN_SECRET=your-secure-admin-password-here
TZ=Asia/Shanghai

# 数据库配置 (PostgreSQL)
DATABASE_DRIVER=postgres
DATABASE_HOST=postgres
DATABASE_PORT=5432
DATABASE_USER=codex2api
DATABASE_PASSWORD=your-strong-db-password
DATABASE_NAME=codex2api
DATABASE_SSLMODE=disable
IMAGE_ASSET_DIR=/data/images
LOG_DIR=logs
LOG_DISABLED=false

# 缓存配置 (Redis)
CACHE_DRIVER=redis
REDIS_ADDR=redis:6379
REDIS_USERNAME=
REDIS_PASSWORD=your-redis-password
REDIS_DB=0
REDIS_TLS=false
REDIS_INSECURE_SKIP_VERIFY=false
```

### SQLite 轻量环境 (.env)

```bash
# ============================================================
# Codex2API SQLite 轻量版配置
# ============================================================

# 服务配置
CODEX_PORT=8080
ADMIN_SECRET=your-admin-password
TZ=Asia/Shanghai

# 数据库配置 (SQLite)
DATABASE_DRIVER=sqlite
DATABASE_PATH=/data/codex2api.db
IMAGE_ASSET_DIR=/data/images
LOG_DIR=logs
LOG_DISABLED=false

# 缓存配置 (内存)
CACHE_DRIVER=memory
```

### 开发环境 (.env)

```bash
# ============================================================
# Codex2API 开发环境配置
# ============================================================

CODEX_PORT=8080
# ADMIN_SECRET=dev  # 开发环境可不设置

# 本地 PostgreSQL
DATABASE_DRIVER=postgres
DATABASE_HOST=localhost
DATABASE_PORT=5432
DATABASE_USER=codex2api
DATABASE_PASSWORD=codex2api
DATABASE_NAME=codex2api

# 本地 Redis
CACHE_DRIVER=redis
REDIS_ADDR=localhost:6379
REDIS_USERNAME=
REDIS_PASSWORD=
REDIS_DB=0
REDIS_TLS=false

TZ=Asia/Shanghai
```

---

## 配置优先级

当同一配置项存在多个来源时，按以下优先级生效：

```
1. 环境变量（最高优先级）
   ↓
2. .env 文件中的变量
   ↓
3. 数据库 SystemSettings（业务配置）
   ↓
4. 程序默认值（最低优先级）
```

### 特殊规则

**Admin Secret 优先级:**

```text
1. 环境变量 ADMIN_SECRET
   ↓
2. 数据库 SystemSettings.AdminSecret
   ↓
3. 两者均为空时进入首次初始化页面，需输入服务启动日志打印的一次性引导令牌（bootstrap token）
```

**数据库连接池:**

- `PgMaxConns` 修改后立即生效，无需重启
- `RedisPoolSize` 修改后需重启生效

**调度参数:**

- `MaxConcurrency`、`GlobalRPM` 等修改后立即生效
- 通过管理后台修改时会自动持久化到数据库

---

## 配置验证

### 启动时验证

程序启动时会自动验证配置：

```
✓ 数据库连接成功: PostgreSQL
✓ 缓存连接成功: Redis
✓ 账号池初始化完成: 10/10 可用
✓ 系统设置加载完成
✓ HTTP 服务启动: http://0.0.0.0:8080
```

### 配置检查 API

```bash
# 健康检查
curl http://localhost:8080/health

# 系统概览（需 Admin Secret）
curl -H "X-Admin-Key: your-secret" http://localhost:8080/api/admin/ops/overview
```

---

## 常见问题

### Q: 修改环境变量后需要重启吗？

**A:** 是的，环境变量在程序启动时加载，修改后需要重启容器才能生效。

### Q: 如何在不重启的情况下修改配置？

**A:** 通过管理后台 `/admin/settings` 修改的业务配置（如 MaxConcurrency、GlobalRPM）会立即生效。

### Q: SQLite 和 PostgreSQL 可以切换吗？

**A:** 可以，但需要：
1. 停止服务
2. 修改 DATABASE_DRIVER 和相关配置
3. 启动服务（新数据库会重新初始化）
4. 重新导入账号数据

### Q: 如何查看当前生效的配置？

**A:** 通过管理后台 `/admin/settings` 页面可查看系统设置及配置来源（env/database）。Responses 上下文缓存的本实例 effective/applied generation、最近同步时间和同步错误可在 `/admin/ops` 查看。

### Q: 配置错误导致无法启动怎么办？

**A:** 检查日志输出，常见错误：
- `DATABASE_HOST is empty` - 未配置数据库主机
- `REDIS_ADDR is empty` - Redis 模式下未配置 Redis 地址
- `DATABASE_PATH is empty` - SQLite 模式下未配置数据路径

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/banner.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/banner-light.svg">
    <img src="assets/banner.svg" alt="Codex2API" width="100%">
  </picture>
</p>

<p align="center">
  <a href="README.md">English</a> · <b>简体中文</b>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.26">
  <img src="https://img.shields.io/badge/Gin-1.12-00ACD7?style=for-the-badge" alt="Gin 1.12">
  <img src="https://img.shields.io/badge/React-19-61DAFB?style=for-the-badge&logo=react&logoColor=111827" alt="React 19">
  <img src="https://img.shields.io/badge/Vite-8-646CFF?style=for-the-badge&logo=vite&logoColor=white" alt="Vite 8">
  <img src="https://img.shields.io/badge/DB-PostgreSQL%20%7C%20SQLite-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="数据库">
  <img src="https://img.shields.io/badge/Cache-Redis%20%7C%20Memory-DC382D?style=for-the-badge&logo=redis&logoColor=white" alt="缓存">
  <img src="https://img.shields.io/badge/API-OpenAI%20%7C%20Anthropic-10A37F?style=for-the-badge" alt="OpenAI 与 Anthropic 兼容">
  <img src="https://img.shields.io/badge/Docker-Ready-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker 就绪">
  <img src="https://img.shields.io/badge/License-MIT-22C55E?style=for-the-badge" alt="MIT 开源协议">
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#在线-demo">在线 Demo</a> ·
  <a href="#支持渠道">支持渠道</a> ·
  <a href="#对外接口">对外接口</a> ·
  <a href="#管理后台">管理后台</a> ·
  <a href="#完整文档">完整文档</a>
</p>

---

**将多渠道 AI 账号池打造为可观测、可调度、面向生产环境的 OpenAI / Anthropic 兼容网关。**

Codex2API 是基于 Go 与嵌入式 React 管理台构建的长期运行型 AI 接入中枢。它并非薄转发代理，而是将 **Codex、Claude、Grok、Antigravity、Kiro 与 OpenCode** 上游渠道统一收敛在单一网关之后——对外提供 `/v1/chat/completions`、`/v1/responses`（HTTP 与 WebSocket）、`/v1/messages`、Images、Videos 与 Models 接口，对内完整负责 OAuth/Token 生命周期、健康度调度、动态并发、代理池、计费限额、Prompt 过滤与运维观测。

支持面向生产集群的 **PostgreSQL + Redis** 标准部署，也支持单容器开箱即用的 **SQLite + 内存缓存** 轻量形态。只需将 Codex CLI、Claude Code、OpenAI SDK 或任意兼容客户端指向同一个 Base URL，即可统一接入与运维。

## 核心亮点

| 能力维度 | 说明 |
| --- | --- |
| **统一兼容协议网关** | 一套服务同时覆盖 OpenAI Chat Completions、Responses（HTTP 与 WebSocket）、Images、Videos 及 Anthropic Messages，并兼容无 `/v1` 前缀路径与 Codex 原生 Responses 转发。 |
| **多渠道账号池管理** | 统一纳管 Codex、Claude、Grok、Antigravity、Kiro 与 OpenCode 凭据，支持 OAuth PKCE / 设备码登录、批量导入导出与后台自动续期保活。 |
| **健康感知智能调度** | 综合严格优先级、健康层级（`healthy` / `warm` / `risky` / `banned`）、实时评分、动态并发与冷却恢复自动择优；支持 `round_robin`、`remaining_quota`、`fill_first` 三种模式与 `legacy` / `shadow` / `indexed` 调度引擎。 |
| **嵌入式管理台与独立门户** | 内置 React 19 + Vite 8 控制台，涵盖账号、API 密钥、代理池、生图工作台、Prompt 检查、Payload 规则、模型定价、用量分析、渠道监控与运维看板，并提供 `/image-studio`、`/key-usage`、`/account-portal` 非管理独立门户。 |
| **计费、预算与质量检测** | 单账号 5h/7d 窗口化真实 USD 费用追踪、信用计费标记、API Key 金额限额与模型周次数预算、自动化降智检测与自动处置，以及可对比的 HTML/SVG 动画质量测试。 |
| **灵活的部署形态** | 提供多架构官方镜像（`PostgreSQL + Redis` 标准版 / `SQLite + Memory` 轻量版）、一键交互部署脚本 `deploy.sh`、本地源码构建及 Render 云端镜像部署方案。 |

---

## 在线 Demo

- **Demo 地址**：[https://codex2api-latest-vu8j.onrender.com](https://codex2api-latest-vu8j.onrender.com)
- **Demo 密码**：`codex2api`

> [!WARNING]
> Demo 环境仅用于体验管理后台界面与交互流程，**请勿**上传真实 Refresh Token、Access Token、API Key 或其他敏感凭据。

---

## 界面预览

> 以下截图使用演示数据，实际展示内容将随你的账号池、请求日志与运行环境动态变化。

![Codex2API 仪表盘](docs/screenshots/dashboard.png)

<details>
<summary>展开查看更多管理后台截图</summary>

| 账号管理 | 仪表盘趋势 |
| --- | --- |
| ![账号管理](docs/screenshots/accounts.png) | ![仪表盘趋势](docs/screenshots/dashboard-trends.png) |

| 生图工作台 | Prompt 检查 |
| --- | --- |
| ![生图工作台](docs/screenshots/image-studio.png) | ![Prompt 检查](docs/screenshots/prompt-filter.png) |

| 系统运维 | 使用统计 |
| --- | --- |
| ![系统运维](docs/screenshots/operations.png) | ![使用统计](docs/screenshots/usage.png) |

| 使用文档 | API 参考 |
| --- | --- |
| ![使用文档](docs/screenshots/guide.png) | ![API 参考](docs/screenshots/api-reference.png) |

</details>

---

## 支持渠道

Codex2API 将不同上游抽象为独立渠道，统一共享路由、API Key 权限、计费与监控体系：

| 渠道 | 凭据形态 | 主要协议与能力 | 专题文档 |
| --- | --- | --- | --- |
| **Codex (OpenAI)** | Refresh Token (OAuth PKCE)、Access Token (AT-only)、Responses 中转 | `/v1/responses`（HTTP 与 WS）、`/v1/chat/completions`、`/v1/messages` 桥接、`/v1/images/*`、`/v1/responses/compact`、`/v1/alpha/search` | [API.md](docs/API.md) · [USAGE.md](docs/USAGE.md) |
| **Claude (Anthropic)** | OAuth、Setup Token、API Key + Base URL | 原生 `/v1/messages` 透传、协议转换回退、订阅用量采样 | [API.md](docs/API.md#claude-凭据与原生-messages) |
| **Grok (xAI)** | Grok 账号凭据 | Chat/Responses 对话、Grok Imagine 生图（`/v1/images/*`）与生视频（`/v1/videos/*`） | [API.md](docs/API.md#4-videos-grok-生视频) |
| **Antigravity (Google)** | 浏览器/导入 OAuth（`v1internal`）、可选 Google API Key（实验性，默认关闭） | Gemini / Cloud Code 适配、含密钥 JSON/ZIP 导出、脱敏状态与能力探测；API Key 路径（`v1beta/interactions`）需显式开启 `ANTIGRAVITY_ENABLE_EXPERIMENTAL_INTERACTIONS=true`，当前尚未完成生产认证 | [ANTIGRAVITY.md](docs/ANTIGRAVITY.md) |
| **Kiro** | 社交登录（Google/GitHub）、AWS Builder ID、IAM Identity Center、外部 IdP、API Key | 移植自 [kiro.rs](https://github.com/ZyphrZero/kiro.rs)；原生 `/v1/messages`，专用 `/v1/responses` 与 `/v1/chat/completions` 桥接（含自定义工具与联网搜索） | [KIRO.md](docs/KIRO.md) |
| **OpenCode** | OpenCode 渠道账号 | OpenCode 上游转发、模型同步与用量查询 | [API.md](docs/API.md#opencode-渠道) |

---

## 快速开始

> 生产加固、Nginx 反向代理模板、Render 镜像部署与备份恢复方案请参考 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。

### 方式一：一键交互部署脚本（推荐）

`deploy.sh` 提供 6 步交互式向导（依次确认端口、监听范围、数据库形态、密钥、构建方式与最终确认），自动生成 `.env` 并启动容器。重跑脚本时会自动读取现有 `.env` 作为默认值，方便复用。

```bash
# 未克隆仓库时，一行命令拉取并启动
bash <(curl -sSL https://raw.githubusercontent.com/james-6-23/codex2api/main/deploy.sh)
```

或先克隆仓库再执行：

```bash
git clone https://github.com/james-6-23/codex2api.git
cd codex2api
bash deploy.sh
```

<details>
<summary>一键部署监听选项与自举环境变量</summary>

| 监听选项 | 绑定地址 (`BIND_HOST`) | 适用场景 |
| --- | --- | --- |
| 1) 仅本机访问 | `127.0.0.1` | 置于 Nginx / Caddy 反向代理之后，避免端口直接暴露公网 |
| 2) 全部网络（默认） | `0.0.0.0` | 直接通过服务器 IP 对外提供服务 |

| 自举变量 | 默认值 | 说明 |
| --- | --- | --- |
| `CODEX2API_REPO_URL` | `https://github.com/james-6-23/codex2api.git` | 克隆使用的仓库地址 |
| `CODEX2API_REPO_BRANCH` | `main` | 克隆分支 |
| `CODEX2API_DIR_NAME` | `codex2api` | 本地目录名 |
| `CODEX2API_SKIP_GIT_PULL` | 空 | 设为 `1` 或 `true` 跳过部署前自动 `git pull` |

</details>

### 方式二：Docker Compose 手动部署

| 部署模式 | Compose 文件 | 架构组成 | 默认绑定 | 适用场景 |
| --- | --- | --- | --- | --- |
| **标准镜像版（推荐）** | `docker-compose.yml` | PostgreSQL 18 + Redis 7 | `0.0.0.0` | 生产环境与多用户服务器 |
| **标准本地构建版** | `docker-compose.local.yml` | PostgreSQL 18 + Redis 7 | `0.0.0.0` | 本地源码修改后做完整容器验证 |
| **SQLite 镜像版** | `docker-compose.sqlite.yml` | 单容器（SQLite + 内存缓存） | `127.0.0.1` | 单机轻量部署，零外部依赖 |
| **SQLite 本地构建版** | `docker-compose.sqlite.local.yml` | 单容器（SQLite + 内存缓存） | `127.0.0.1` | 本地验证 SQLite 轻量模式 |

**标准 PostgreSQL + Redis 部署：**

```bash
git clone https://github.com/james-6-23/codex2api.git
cd codex2api
cp .env.example .env
# 编辑 .env，设置数据库密码与 ADMIN_SECRET
docker compose pull && docker compose up -d
docker compose logs -f codex2api
```

**轻量 SQLite + 内存缓存部署：**

```bash
cp .env.sqlite.example .env
docker compose -f docker-compose.sqlite.yml pull
docker compose -f docker-compose.sqlite.yml up -d
docker compose -f docker-compose.sqlite.yml logs -f codex2api
```

### 启动后访问

- **管理后台**：`http://localhost:8080/admin/`
- **健康检查**：`http://localhost:8080/health`

> [!IMPORTANT]
> - **SQLite 默认安全绑定**：SQLite compose 默认仅监听 `127.0.0.1`。如需对外暴露，请在 `.env` 中设置 `BIND_HOST=0.0.0.0`。
> - **切换部署模式**：不同模式均读取 `.env`，切换前请先用对应模板（`.env.example` / `.env.sqlite.example`）覆盖 `.env`。各模式的数据卷彼此隔离；`docker compose down` 默认保留命名卷，只有带 `-v` 或手动清理卷才会删除数据。
> - **数据持久化**：Docker 配置持久化 `/data`（包含 SQLite 数据库、生图图库 `/data/images` 与上传背景 `/data/backgrounds`）。

---

## 架构与调度核心

```mermaid
flowchart LR
    Clients["客户端<br/>Codex CLI / Claude Code / OpenAI SDK / 浏览器"] --> Ingress["HTTP & WS 入口层 (Gin)<br/>RPM 限流 · 正文内存预算 · 鉴权"]
    Ingress --> Public["代理转发层 (/v1/*)"]
    Ingress --> Admin["管理 API (/api/admin/*)<br/>嵌入式 React SPA (/admin/)"]
    Public --> Scheduler["账号池与调度器 (auth.Store)<br/>优先级 · 健康层级 · 动态并发 · 冷却恢复"]
    Scheduler --> Upstream["多渠道上游<br/>Codex · Claude · Grok · Antigravity · Kiro · OpenCode"]
    Public --> Data["存储与缓存层<br/>PostgreSQL / SQLite · Redis / Memory"]
    Admin --> Data
```

### 调度系统（`auth.Store`）

每次请求均经由健康感知调度器选号，综合评估严格 `SchedulerPriority`、健康层级、实时评分（100 基线 + 衰减错误惩罚）、动态并发与会话亲和：

| 健康层级 | 有效并发上限 | 调度行为 |
| --- | --- | --- |
| `healthy` | 系统 / 分组 / 账号 `MaxConcurrency` | 优先参与调度 |
| `warm` | `max(1, 基础并发 ÷ 2)` | 轻度异常时自动收缩并发 |
| `risky` | 固定 `1` | 仅放行低并发探测流量直至恢复 |
| `banned` | `0`（不参与调度） | 后台低频周期性恢复探测 |

- **调度模式**（`scheduler_mode`）：
  - `round_robin` *（默认）*：在最高可用优先级与健康层级内按调度分加权轮询。
  - `remaining_quota`：优先选择已用额度比例更低的账号，同比例时轮询。
  - `fill_first`：集中消耗剩余额度最少的账号，耗尽或限流后顺次切换到下一个（`A → B → C`）。
- **调度引擎**（`scheduler_engine` / `CODEX_SCHEDULER_ENGINE`）：
  - 推荐按 `legacy → shadow → indexed` 灰度上线：`indexed` 引擎使用分层内存索引、稀疏 API Key 路由子池与事件驱动等待，大幅降低大号池场景下的 CPU 扫描开销。
- **多终端会话亲和**：多最终用户共享同一个下游 API Key 时，可透传 `X-Codex2API-Affinity-Key` 作为稳定用户或会话标识，网关仅在本地做哈希绑定，绝不转发给上游。
- **信用计费与窗口费用**：支持按账号配置 `credit_enabled` / `credit_skip_usage_window` 跳过 5h/7d 用量窗口惩罚；账号列表展示对齐上游重置边界的 5h 与 7d 真实 USD 计费金额。

更多调度公式、冷却恢复与存储架构细节见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。

---

## 对外接口

内置 [GPT-6.3 Astra](docs/API.md#gpt-63-astra)，支持日期快照、固定推理强度、持久推理与音频输入。详见[计费规则](docs/CONFIGURATION.md#gpt-63-astra-计费)。原生 Responses 中转可按需开启[后台任务](docs/API.md#responses-后台任务)，支持查询、断流续读和取消。

所有公共端点均同时挂载在 `/v1/*` 与无前缀路径下（兼容不带 `/v1` 的客户端），并额外提供 `/backend-api/codex/*` 原生转发路径。

| 端点 | 协议与用途 |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI Chat Completions（支持 SSE 流式与 JSON） |
| `POST /v1/responses` | OpenAI Responses API（SSE、JSON、`previous_response_id` 续链） |
| `GET /v1/responses` | 原生 Responses WebSocket（`response.create`、`response.interrupt`） |
| `POST /v1/responses/compact` | 上下文压缩端点 |
| `POST /v1/messages` | Anthropic Messages API（原生 Claude 透传或 Codex / Kiro 桥接） |
| `POST /v1/images/generations` · `/v1/images/edits` | 同步生图与图片编辑（`gpt-image-*`、`grok-imagine`） |
| `POST /v1/images/jobs` · `GET /v1/images/jobs/:id` | 异步生图任务与产物代理下载 |
| `POST /v1/videos/generations` · `/edits` · `/extensions` | Grok Imagine 异步生视频（`GET /v1/videos/:id`、`/content` 支持 Range） |
| `POST /v1/messages/count_tokens` · `/v1/responses/input_tokens` | 本地 Token 估算兼容端点 |
| `GET /v1/models` | 可用模型列表（携带 `client_version` 时返回 Codex 清单格式） |
| `GET /health` | 服务健康检查 |

> 完整请求/响应示例、模型定价、错误码与限流规则见 [docs/API.md](docs/API.md) 与 [docs/USAGE.md](docs/USAGE.md)。

<details>
<summary>管理 API 速查：导入账号与 OAuth PKCE 授权</summary>

所有 `/api/admin/*` 接口均需携带请求头 `X-Admin-Key: <ADMIN_SECRET>`。

```bash
# 添加 Refresh Token 账号（支持换行批量提交，单次最多 100 个）
curl -X POST http://localhost:8080/api/admin/accounts \
  -H "X-Admin-Key: your-admin-secret" \
  -H "Content-Type: application/json" \
  -d '{"name": "my-account", "refresh_token": "rt_xxxxxxxxxxxx"}'

# 添加 Access Token (AT-only) 账号
curl -X POST http://localhost:8080/api/admin/accounts/at \
  -H "X-Admin-Key: your-admin-secret" \
  -H "Content-Type: application/json" \
  -d '{"name": "my-at", "access_token": "eyJhbGciOiJSUzI1NiIs..."}'

# 文件批量导入（format 可选 txt | json | at_txt，自动去重）
curl -X POST http://localhost:8080/api/admin/accounts/import \
  -H "X-Admin-Key: your-admin-secret" \
  -F "file=@tokens.txt" \
  -F "format=txt"

# OAuth PKCE 授权：步骤 1 生成授权 URL；步骤 2 用回调授权码兑换并入库
curl -X POST http://localhost:8080/api/admin/oauth/generate-auth-url \
  -H "X-Admin-Key: your-admin-secret" -H "Content-Type: application/json" -d '{}'
curl -X POST http://localhost:8080/api/admin/oauth/exchange-code \
  -H "X-Admin-Key: your-admin-secret" -H "Content-Type: application/json" \
  -d '{"session_id": "...", "code": "...", "state": "..."}'
```

</details>

---

## 管理后台

浏览器访问 `/admin/` 进入内置控制台；同时提供面向普通使用者的独立 API Key 门户页面：

| 模块 | 路径 | 核心功能 |
| --- | --- | --- |
| **仪表盘** | `/admin/` | 核心指标、请求与延迟趋势、Token 构成、模型排行 |
| **多渠道账号管理** | `/admin/accounts` *（含 `/claude`、`/grok`、`/antigravity`、`/kiro`、`/opencode`）* | 账号导入、OAuth 登录、批量测试、信用标记与调度状态 |
| **API 密钥** | `/admin/api-keys` | Key 生命周期管理、渠道/模型/分组授权、金额额度与模型周次数预算 |
| **代理池管理** | `/admin/proxies` | 托管代理池、账号粘性绑定、Resin 出口状态与连通性检测 |
| **生图工作台** | `/admin/images/studio` | 文生图、图生图、提示词模板、任务历史与服务器图库 |
| **降智与质量检测** | `/admin/intelligence-check` · `/admin/quality-test` | 自动化降智巡检与处置；交互式 HTML/SVG 鹈鹕动画质量对比测试 |
| **安全过滤与重写** | `/admin/prompt-filter/overview` · `/admin/payload-rules/editor` | Prompt 审核规则、触发审计日志、请求体 JSON 规则重写 |
| **用量与模型定价** | `/admin/usage` · `/admin/model-pricing` | 请求日志、费用统计、官方模型/价格自动同步、生图按张计费 |
| **运维与渠道监控** | `/admin/ops/overview` · `/ops/scheduler` · `/ops/runtime` · `/ops/errors` · `/admin/channel-monitor` | 调度看板、上下文缓存指标、Go Heap/GC、错误分析与渠道健康监控 |
| **设置与内置文档** | `/admin/settings` · `/admin/docs` | 运行时业务参数、[全局请求头覆盖](docs/CONFIGURATION.md#全局请求头覆盖)、上下文缓存预算、可复制的客户端接入指南与 API 参考 |
| **独立用户门户** | `/image-studio` · `/key-usage` · `/account-portal` | 凭自身 API Key 登录的独立生图工作台、自助额度查询页与账号提交门户 |

---

## 环境配置与安全模型

Codex2API 将**物理基础设施配置**（`.env` / 环境变量）与**运行时业务配置**（持久化于 `SystemSettings` 表，可在 `/admin/settings` 热更新）解耦管理。

### 核心环境变量

> 完整环境变量、Responses 上下文缓存预算、WebSocket 连接池、持续重试策略及模型价格自动同步配置见 [docs/CONFIGURATION.md](docs/CONFIGURATION.md)。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `CODEX_PORT` | `8080` | HTTP 监听端口 |
| `BIND_HOST` | `0.0.0.0` (PG) / `127.0.0.1` (SQLite) | Docker 宿主机端口绑定地址 |
| `ADMIN_SECRET` | — | 管理后台密钥（优先级高于数据库中的 `AdminSecret`） |
| `CODEX_ALLOW_ANONYMOUS` | `false` | 仅内网测试使用；设为 `true` 且未创建任何 Key 时允许 `/v1/*` 匿名调用 |
| `CODEX_MAX_REQUEST_BODY_SIZE_MB` | `48` | 单次 HTTP 请求体上限（MiB） |
| `DATABASE_DRIVER` | `postgres` | 数据库驱动：`postgres` 或 `sqlite` |
| `DATABASE_HOST` / `PORT` / `USER` / `PASSWORD` / `NAME` | — | PostgreSQL 连接参数（`DATABASE_SSLMODE` 默认 `disable`） |
| `DATABASE_PATH` | — | SQLite 数据文件路径（如 `/data/codex2api.db`） |
| `CACHE_DRIVER` | `redis` | 缓存驱动：`redis` 或 `memory` |
| `REDIS_ADDR` / `USERNAME` / `PASSWORD` / `DB` / `TLS` | — | Redis 连接配置（Aiven / Upstash 等云 Redis 推荐直接使用 `rediss://...`） |
| `TZ` | `UTC` | 运行时区（如 `Asia/Shanghai`） |
| `CODEX_LANG` | `zh` | 服务端日志与 API 错误/提示信息的语言：`zh`、`zh-TW`、`en`、`ja`。管理后台按界面语言通过 `X-Codex-Lang` 请求头逐请求选择；下游 API 客户端需显式发送 `X-Codex-Lang`（API 响应不跟随 `Accept-Language`）。未收录的文案回退为中文（`ja` 先回退英文） |

### 鉴权优先级与默认安全策略

- **对外 API（`/v1/*`）**：使用管理后台创建的 API Key 鉴权（`Authorization: Bearer <key>`，`/v1/messages` 同时兼容 `x-api-key`）。**默认闭环鉴权**——未创建任何 API Key 时会拒绝请求，仅在显式配置 `CODEX_ALLOW_ANONYMOUS=true` 时才对普通公共接口放行（异步生图任务始终强制要求 API Key）。
- **管理后台（`/admin` 与 `/api/admin/*`）**：
  1. 环境变量 `ADMIN_SECRET` 优先级最高；
  2. 未设置时回退到数据库 `SystemSettings.AdminSecret`；
  3. 两者均为空时，首次访问 `/admin` 将进入**初始化设置页**，需输入服务启动日志中打印的一次性进程级引导令牌（`docker compose logs codex2api | grep "bootstrap token"`）。

---

## 完整文档

访问 [docs/README.md](docs/README.md) 浏览按角色与主题组织的完整文档中心：

| 文档 | 内容定位 |
| --- | --- |
| [使用指南 (`docs/USAGE.md`)](docs/USAGE.md) | 客户端快速接入（Codex CLI、Claude Code、SDK）、流式处理、媒体任务与错误速查 |
| [部署文档 (`docs/DEPLOYMENT.md`)](docs/DEPLOYMENT.md) | `deploy.sh`、Docker Compose 各模式、Nginx 反代、Render 部署、升级与备份恢复 |
| [配置文档 (`docs/CONFIGURATION.md`)](docs/CONFIGURATION.md) | 全量环境变量、数据库业务设置、上下文缓存预算、调度与持续重试、模型周预算 |
| [API 文档 (`docs/API.md`)](docs/API.md) | 全部公共接口与管理接口定义、请求响应示例、错误码与限流说明 |
| [架构文档 (`docs/ARCHITECTURE.md`)](docs/ARCHITECTURE.md) | 系统架构图、多渠道请求链路、调度算法、存储与安全设计 |
| [故障排查 (`docs/TROUBLESHOOTING.md`)](docs/TROUBLESHOOTING.md) | 启动/数据库/账号池/WS 1009/性能排障手册、Token 续期异常与综合诊断脚本 |
| [Antigravity 接入 (`docs/ANTIGRAVITY.md`)](docs/ANTIGRAVITY.md) | Google OAuth 与实验性 API Key 渠道、模型支持、安全风险与生产认证清单 |
| [Kiro 接入 (`docs/KIRO.md`)](docs/KIRO.md) | Kiro 凭据格式、登录流程、协议桥接、额度与模型目录同步 |
| [Codex Multi-Agent v2 (`docs/CODEX_MULTI_AGENT_V2_COMPAT.md`)](docs/CODEX_MULTI_AGENT_V2_COMPAT.md) | 第三方子 Agent 明文字段兼容开关、风险与灰度回滚 |
| [贡献指南 (`docs/CONTRIBUTING.md`)](docs/CONTRIBUTING.md) | 本地开发环境、Go/前端代码规范、测试要求、PR 与发版流程 |

---

## 升级与本地开发

### Docker 标准升级

升级前建议先备份数据库，再直接拉取镜像并滚动重启（正常升级无需执行 `docker compose down`，避免影响容器与卷复用）：

```bash
# 1. 备份 PostgreSQL
docker exec codex2api-postgres pg_dump -U codex2api codex2api > backup_$(date +%Y%m%d_%H%M%S).sql

# 2. 拉取镜像并滚动更新
git pull && docker compose pull && docker compose up -d && docker compose logs -f codex2api
```

### 本地开发

环境要求：**Go 1.26.12+**、**Node.js 22.12+**。

```bash
# 首次运行前需先构建前端（Go 通过 go:embed 嵌入 frontend/dist）
cp .env.example .env
cd frontend && npm ci && npm run build && cd ..

# 启动后端
go run .
```

前端热更新开发服务器（Vite 自动代理 `/api`、`/v1` 和 `/health` 到 `:8080`，访问 `http://localhost:5173/admin/`）：

```bash
cd frontend && npm run dev
```

<details>
<summary>目录结构与手动版本化构建说明</summary>

```text
codex2api/
├── main.go                          # 程序入口与嵌入式前端挂载
├── deploy.sh                        # 6 步一键交互部署脚本
├── Dockerfile                       # Go + Vite 多阶段容器构建
├── docker-compose.yml               # 标准 PostgreSQL + Redis 镜像部署
├── docker-compose.local.yml         # 标准栈本地源码构建
├── docker-compose.sqlite.yml        # 单容器 SQLite 轻量镜像部署
├── docker-compose.sqlite.local.yml  # SQLite 轻量本地源码构建
├── .env.example / .env.sqlite.example
├── admin/                           # 管理后台 REST API、账号、用量、运维、设置
├── api/                             # 公共中间件、错误模型与校验
├── auth/                            # 多渠道账号池、调度器与代理池
├── cache/                           # Redis 与内存缓存驱动
├── config/                          # 环境变量加载与校验
├── database/                        # PostgreSQL 与 SQLite 存储及迁移
├── internal/                        # 内部公共工具与版本元数据
├── proxy/                           # 公共代理转发、协议桥接与流式处理
├── security/                        # Prompt 过滤、安全审计与脱敏
├── frontend/                        # React 19 + Vite 8 + Tailwind 4 管理后台
│   ├── src/pages/                   # 仪表盘、多渠道账号、密钥、生图、运维、设置、文档等
│   ├── src/components/              # 公共 UI 组件
│   ├── src/locales/                 # 中英文国际化资源 (zh/en)
│   └── vite.config.js               # Vite 构建与开发代理配置
└── docs/                            # 用户、运维与架构说明文档
```

手动编译发布二进制时，请先通过 `VITE_APP_VERSION` 构建前端，再使用相同版本号通过 `-ldflags '-X github.com/codex2api/internal/version.Version=...'` 编译 Go，以确保嵌入的前端资源与后端版本一致。

</details>

---

## 社区交流

- **QQ 交流群**：[点击链接加入群聊【codex2api】](https://qun.qq.com/universal-share/share?ac=1&authKey=6vwawW4MeqdACT7PajnHlf2lLkjfuNXEMSos67l9FBiAJ8t%2BKeaXJXB0dgsnhFa1&busi_data=eyJncm91cENvZGUiOiI4MTY3Mzk4NDIiLCJ0b2tlbiI6ImU1YW1KR3dNaXZoUXZDUWpYTWVncmdmMXhQV1RwQ21tbEhkdjB5VW45aWVPSjhFM2grMkRHNGdhWnhEU29oS08iLCJ1aW4iOiIxMTYzNDc2OTQ5In0%3D&data=adSomD6r40Al25rBr8PocFCKumQR5oxi1kq5jXjXxeJ49Z5cj4QLzbNf6vfIQKWMORrJntrZtcoyQuHg2ksUeA&svctype=4&tempid=h5_group_info)（群号：`816739842`）
- **Telegram 群组**：[加入 Telegram 群组](https://t.me/+9hJAA3ZWQxxmMzE5)

欢迎加群交流部署实践、多渠道接入与二次开发问题。

---

## 免责声明与开源协议

- 本项目仅供学习、研究与技术交流使用。
- 本项目基于 `MIT License` 开源。
- 项目按“现状”提供，不对任何直接或间接使用后果提供担保；生产环境使用风险由部署者自行承担。

---

## Star History

<a href="https://star-history.dera.page/#james-6-23/codex2api&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://star-history.dera.page/svg?repos=james-6-23/codex2api&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://star-history.dera.page/svg?repos=james-6-23/codex2api&type=Date" />
    <img alt="Star History Chart" src="https://star-history.dera.page/svg?repos=james-6-23/codex2api&type=Date" />
  </picture>
</a>

---

## 友情链接

- [LINUX DO](https://linux.do/)

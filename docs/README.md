# Codex2API 文档中心

欢迎查阅 Codex2API 技术文档。本目录收录了面向部署者、API 使用者、运维工程师与源码贡献者的完整指南与专题规格说明。

## 按角色快速导航

| 角色 | 推荐阅读顺序 |
| --- | --- |
| **首次部署用户** | [项目概览](../README.zh-CN.md) → [部署文档](DEPLOYMENT.md) → [使用指南](USAGE.md) |
| **API / 客户端开发者** | [使用指南](USAGE.md) → [API 文档](API.md) → [Responses 协议兼容](RESPONSES_COMPATIBILITY.md) |
| **运维与排障工程师** | [配置文档](CONFIGURATION.md) → [故障排查](TROUBLESHOOTING.md) → [代理池运维](proxy_pool.md) |
| **源码贡献者** | [架构文档](ARCHITECTURE.md) → [贡献指南](CONTRIBUTING.md) |

---

## 一、核心指南

| 文档 | 说明 |
| --- | --- |
| [使用指南](USAGE.md) | 首次接入步骤、Codex CLI / Claude Code / SDK 配置、流式与媒体接口及常见错误速查 |
| [部署文档](DEPLOYMENT.md) | 一键脚本 `deploy.sh`、PostgreSQL + Redis / SQLite 模式、Render 镜像部署、Nginx 反代、升级与备份恢复 |
| [配置文档](CONFIGURATION.md) | 配置层级、全量环境变量、数据库业务设置、上下文缓存预算、模型周预算与配置优先级 |
| [API 文档](API.md) | 全部公共 API（Chat / Responses / Messages / Images / Videos / Models）与管理后台 REST API 完整参考 |
| [架构文档](ARCHITECTURE.md) | 系统分层架构图、多渠道转发链路、账号池调度算法、存储与缓存设计及安全机制 |
| [故障排查](TROUBLESHOOTING.md) | 服务启动、数据库、账号池、Token 续期、409/503、WS 1009、性能排障与诊断脚本 |
| [贡献指南](CONTRIBUTING.md) | 本地开发环境、Go 与前端代码规范、自动化测试命令、Commit / PR 规范与发版规则 |

---

## 二、上游渠道专题

Codex、Claude、Grok 与 OpenCode 的接口及配置已整合在 [API 文档](API.md) 与 [配置文档](CONFIGURATION.md) 中；以下独立上游渠道另附完整专题文档：

| 文档 | 说明 |
| --- | --- |
| [Antigravity 接入指南](ANTIGRAVITY.md) | Google OAuth 与实验性 API Key 渠道、模型支持、凭据存储风险与生产认证清单 |
| [Kiro 接入指南](KIRO.md) | Kiro 多形态凭据导入导出、Social / 设备码登录、协议桥接与额度/模型目录同步 |

---

## 三、协议兼容与高级特性

| 文档 | 说明 |
| --- | --- |
| [Responses 协议兼容说明](RESPONSES_COMPATIBILITY.md) | OpenAI Responses 续链、工具调用、结构化输出与边界行为说明 |
| [Codex Multi-Agent v2 兼容](CODEX_MULTI_AGENT_V2_COMPAT.md) | 第三方子 Agent 明文字段兼容开关、安全风险、灰度与回滚方案 |
| [Codex 官方请求格式兼容](CODEX_OFFICIAL_REQUESTS.md) | 固定账号安装 ID、请求字段保留与源码构建约束 |
| [Codex 客户端版本配对](CODEX_CLIENT_VERSIONS.md) | Desktop / VSCode 真实版本配对与低流量 Windows fallback 策略 |
| [Codex 出站证明 (Attestation)](CODEX_ATTESTATION.md) | 跨平台 attestation 矩阵、macOS DeviceCheck 与 Live 会话快照 |
| [Codex 会话身份策略](CODEX_SESSION_IDENTITY.md) | 会话身份收敛与隔离机制说明 |
| [持久化生图任务队列](IMAGE_JOB_QUEUE.md) | `IMAGE_JOB_WORKERS` 固定并发队列、重启恢复与兼容说明 |
| [图片结果存储设计](IMAGE_RESULT_STORAGE.md) | 生图工作台与异步任务产物的落盘、签名代理与清理机制 |
| [图片存储维护指南](IMAGE_STORAGE_MAINTENANCE.md) | 图库目录容量规划、备份与日常维护操作 |
| [降智检测 (Intelligence Check)](INTELLIGENCE_CHECK.md) | Codex / Claude 自动化质量巡检、判定模式与自动处置策略 |
| [自适应降智检测退避](INTELLIGENCE_BACKOFF.md) | 可配置上限的指数退避、恢复加速与复发记忆状态迁移规则 |

---

## 四、运维专题与安全治理

| 文档 | 说明 |
| --- | --- |
| [代理池与出口链路](proxy_pool.md) | 托管代理池、账号粘性分配、导入导出迁移代理绑定与故障隔离 |
| [代理风险评分](proxy-risk-scoring.md) | 代理健康度与风险评分模型说明 |
| [Prompt 过滤加固](prompt-filter-hardening.md) | 提示词安全审核规则、处理模式与审计日志机制 |
| [NewAPI 审计与身份集成](newapi-audit-integration.md) | NewAPI 身份握手与执行适配器说明 |
| [后台静默时段](background-quiet-hours.md) | `background_quiet_hours` 定时静默策略与刷新优先级 |
| [账号版本跟随](account-version-follow.md) | 账号客户端版本自动跟随机制 |
| [5h 窗口定时激活](SCHEDULED_5H_ACTIVATION.md) | 5 小时额度窗口重置后的自动激活策略 |
| [5h 重置优先级](RESET_5H_PRIORITY.md) | 临近 5 小时重置窗口账号的调度优先级策略 |

---

> 文档与代码实现若存在差异，均以仓库代码及自动化测试为准，欢迎通过 [Pull Request](CONTRIBUTING.md) 同步修正。

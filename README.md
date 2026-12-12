<p align="center"><img src="assets/logo.svg" width="96" height="96" alt="Context Checkpoint"/></p>

# Context Checkpoint

CLIProxyAPI 全局请求拦截插件：在 Codex 自动压缩上下文、客户端没有把历史任务放进实际请求时，按线程回注最近一次用户任务，让模型继续原任务而不是把它当成新会话。

## 能力

- 纯请求拦截器，不提供模型、不持有凭据。
- 覆盖所有经过 CPA 的模型：插件模型与原始 OpenAI 兼容 API 渠道。
- 支持 OpenAI Responses（input）与 Chat Completions（messages）。
- 在 CPA 协议转换前标准化 Codex MultiAgentV2 `agent_message`，确保 `spawn_agent` / `followup_task` 的任务正文能到达 AWS 等插件模型。
- 按 Thread-Id / canonical_session_id 隔离线程。
- 只在请求不含任何 assistant 历史时回注；正常轮次原样放行。
- 每条用户任务保留开头 4000 字符，最多 3 条 / 16KB / 24 小时 / 256 线程。
- 异常时 fail-open，绝不阻断请求。

## 安装

将对应平台的 context-checkpoint.dll / .so / .dylib 放入 CPA 插件目录，然后在 config.yaml 中启用：

`yaml
plugins:
  configs:
    context-checkpoint:
      enabled: true
      priority: 100
      log_restores: true
`

priority 由 CPA 处理；数值越高越早运行，建议放在其他会改写请求体的拦截器之前。

## 配置

| 键 | 默认值 | 说明 |
| --- | --- | --- |
| nabled | 	rue | 是否启用任务检查点回注；关闭后插件只透传 |
| include_models | [] | 多选下拉自动列出网关已有模型；空表示全部 |
| xclude_models | [] | 多选下拉自动列出网关已有模型；一般留空 |
| max_checkpoint_bytes | 16384 | 单线程检查点字符上限；建议 8192–32768 |
| max_user_messages | 3 | 保留最近几条用户消息；建议 1–5 |
| max_user_message_runes | 4000 | 每条消息保留开头字符数；建议 2000–8000 |
| checkpoint_ttl_hours | 24 | 检查点有效小时数；建议 12–48 |
| max_sessions | 256 | 最大缓存线程数；建议 64–512 |
| log_restores | 	rue | 回注时写一行诊断；排查开启，稳定后可关闭 |

## 诊断

启用 log_restores 时，每次真实回注会向系统临时目录的 context-checkpoint-diag.log 追加一行。正常请求不写盘。

## 隐私

检查点只保存在 CPA 进程内存中，重启即丢失，不持久化用户提示词。如确需跨重启保留，应自行评估敏感信息落盘风险。

## 已知边界

- 当前验证覆盖 Codex 的 HTTP / SSE 请求；WebSocket 链路未验证。
- 恢复的是用户任务原文，不是助手此前的工作摘要。
- step-plan 插件自 v0.1.21 起已移除自带检查点逻辑，由本插件统一负责，无需再配置 xclude_models。

## 已验证

- 原始 OpenAI 兼容渠道 xing4.1-preview：双请求回注成功。
- 其他插件模型 ws-quickwork-smart：双请求正确复述任务标记。
- step-plan/step-5-research：真实 Codex 自动压缩后正确复述压缩前设置的任务标记。

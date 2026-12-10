# 更新日志

## v0.1.0（2026-12-11）

- 新增独立全局请求拦截器，在 Codex 压缩上下文后按 Thread-Id 回注用户任务检查点。
- 覆盖插件模型与原始 OpenAI 兼容 API 渠道，不修改 CPA 核心。
- 支持 Responses 与 Chat Completions；正常历史请求零改写，异常 fail-open。

- 端到端验证：原始 API、aws-quickwork、step-plan 三类渠道均能恢复压缩前任务；step-plan v0.1.21 已移除重复实现。

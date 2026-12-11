# 更新日志

## v0.1.1（2026-12-11）
- **可视化配置**：ECPA 插件配置弹窗现在使用 boolean / integer / array 原生控件，每个参数都标明作用、默认值、建议范围与调法；新增插件图标。
- **全局压缩任务恢复**：独立请求拦截器按 Thread-Id 缓存用户任务，在 Codex 自动压缩清空历史后回注，模型继续原任务而不是像新会话一样反问。
- **覆盖全部渠道**：不绑定模型提供方，插件模型与原始 OpenAI 兼容 API 渠道统一生效。
- **双协议支持**：支持 OpenAI Responses 与 Chat Completions；正常历史请求零改写，异常 fail-open。
- **有界内存缓存**：每条任务保留开头 4000 字符，最多 3 条 / 16KB / 24 小时 / 256 线程；重启即丢失，不落盘用户提示词。
- **可配置**：支持模型 include/exclude、缓存上限、TTL 与回注诊断开关。
- **验证**：step-plan/step-5-research 与 xing4.1-preview 真实自动压缩回归通过；aws-quickwork-smart 受控回注验证通过。
- **升级建议**：使用 Codex 且受压缩后任务丢失影响的用户建议安装；本版本暂不上架插件商店，仅供自用与手动安装。

- 新增独立全局请求拦截器，在 Codex 压缩上下文后按 Thread-Id 回注用户任务检查点。
- 覆盖插件模型与原始 OpenAI 兼容 API 渠道，不修改 CPA 核心。
- 支持 Responses 与 Chat Completions；正常历史请求零改写，异常 fail-open。


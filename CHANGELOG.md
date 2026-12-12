# 更新日志

## v0.1.4（2026-12-12）
- 修复 `agent_message` 标准化后没有返回 `changed=true` 的问题；此前 CPA 会继续发送原始请求，导致 AWS 子代理只看到 AGENTS.md 和路径、收不到任务正文。

## v0.1.3（2026-12-12）
- **Codex 子代理任务修复**：在请求进入 CPA 协议转换前，把 MultiAgentV2 `agent_message` 标准化为普通 `message/user`，并将 `encrypted_content` 任务正文转成 `input_text`；避免 AWS 等插件模型只收到 AGENTS.md 和工作路径、收不到 `spawn_agent` 任务正文。
- **元数据清理**：移除 `author`、`recipient` 和内部透传字段，防止第三方 Responses 兼容链路拒绝或忽略非标准字段。

## v0.1.2（2026-12-11）
- **模型下拉多选**：include_models / exclude_models 自动读取网关切注册模型，ECPA 配置弹窗渲染为可搜索的多选下拉，不再手写 JSON 数组。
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


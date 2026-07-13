# 011-Agent 上下文管理-设计

## 变更记录表

| 日期 | 版本 | 变更人 | 变更内容 |
| --- | --- | --- | --- |
| 2026-07-13 | v1.0 | 李榆阳 | 初稿：ProxyChatModel 层历史压缩 + token 预算 |

## 1. 背景与问题

ReAct 循环由 Eino ADK 驱动，消息历史随迭代无限增长，而 `maxIterations` 高达 200，且**全局没有任何历史压缩 / 摘要 / token 预算**。长仓库分析必然把上下文堆到超出模型窗口（报错）或成本失控。这是对照成熟 agent（Claude Code 有 context compaction）最核心的差距。

## 2. 目标与边界

- 目标：给模型输入历史加 token 预算与压缩，长任务下不撑爆上下文，且不破坏工具调用协议。
- 边界：仅在 `ProxyChatModel` 层拦截（所有模型调用的必经之路），不改 ADK 循环本身；纯确定性压缩，不额外调用模型做摘要（v1）。

## 3. 设计方案

### 3.1 拦截点
`ProxyChatModel.Generate/Stream` 每次都会收到完整历史 `input []*schema.Message`。在入口处调用 `compactMessages(input)` 得到压缩视图再送模型。压缩对 ADK 透明（不改 ADK 自己维护的历史）。

### 3.2 token 估算
`estimateTokens`：累加所有消息 `Content` 及 `ToolCalls` 名称/参数的字符数，取 `/3` 的保守经验值，仅用于是否触发压缩。

### 3.3 压缩策略（确定性、保配对）
超过 `maxContextTokens`（默认 120000）时：
- **verbatim 保留**：所有 `system` 消息、第一条 `user` 消息（任务锚点）、最近 `keepRecentMessages`（8）条；
- **中间消息**：仅截断 `Content` 到 `compactMiddleCap`（2000 字符）+ 省略标记；**保留消息本身及 `ToolCalls`/`ToolCallID`**，从而不破坏 tool_call/tool_result 配对（否则 Anthropic/OpenAI 会报错）；
- **副本语义**：被截断的消息用浅拷贝改写 Content，**绝不原地修改原消息**，避免污染 ADK 会话历史中共享的消息指针。

### 3.4 关键安全考量
- 不删除整条消息 → 不会产生孤立的 tool_use/tool_result；
- 不改 ToolCalls/ToolCallID → 配对完整；
- 不改原对象 → ADK 历史不受影响。

## 4. 影响模块

| 文件 | 变更 |
| --- | --- |
| `context_compactor.go` | 新增：`estimateTokens`、`compactMessages` 及参数常量 |
| `proxy_model.go` | `Generate`/`Stream` 入口调用 `compactMessages` |

## 5. 测试设计

- `context_compactor_test.go`：未超预算原样返回；超预算时锚点/最近保留、中间截断、原消息不被就地修改、ToolCalls 保留、消息数量不变。

## 6. 已知限制 / 待改进

- v1 为单遍内容截断，不做基于模型的摘要；极端情况下若中间条目极多，截断后仍可能偏大，可后续加“多遍降级 / 摘要压缩”。
- token 估算为字符经验值，非精确分词；后续可接入模型返回的真实 usage 做闭环。
- 参数（预算/保留条数）目前为常量，后续可做成按 agent / 模型窗口可配置。

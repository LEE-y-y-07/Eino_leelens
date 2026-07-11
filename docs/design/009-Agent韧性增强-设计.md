# 009-Agent 韧性增强-设计

## 变更记录表

| 日期 | 版本 | 变更人 | 变更内容 |
| --- | --- | --- | --- |
| 2026-07-11 | v1.0 | 李榆阳 | 初稿：重试退避+抖动、限流 reset 时间、取消不重试、模型池排序 |

## 1. 背景与问题

对照优秀 Agent 的失败恢复能力，本仓库模型调用层存在以下短板：

1. **重试无退避无抖动**：`ProxyChatModel.executeWithRetry` 失败后立刻切换模型重打，等于连环轰炸上游。
2. **限流冷却忽略服务器 reset 时间**：命中 Rate Limit 时硬编码"不可用 2 分钟"，而 `rate_limiter.go` 里解析 reset 时间的 `ParseResetTime`/`HandleRateLimit` 从未被调用（死代码）。
3. **取消/超时仍重试**：重试循环未识别 `context.Canceled`/`DeadlineExceeded`，调用方已放弃后仍空转切换模型；且 5xx 服务端错误未被判定为可重试。
4. **模型池未按优先级排序**：`GetModelPool` 注释称"按优先级排序"但未排序，`ProxyChatModel` 总取 `[0]`，选择不可控。

## 2. 目标与边界

- 目标：让模型调用具备指数退避+抖动、尊重服务器 reset、正确的可重试判定与确定性的优先级选择。
- 边界：仅改动 `internal/pkg/adkagents/proxy_model.go`、`model_provider.go`；不改 ADK 循环、工具、编排；context key 清理等留待后续，避免跨包扩散。

## 3. 设计方案

### 3.1 退避 + 抖动（proxy_model.go）
- 新增 `backoffWithJitter(attempt)`：`500ms << attempt`，上限 8s，追加 `[0, d/2)` 随机抖动。
- 每次切换模型前 `select` 等待退避时长，同时监听 `ctx.Done()` 以便及时取消。

### 3.2 取消检查 + 可重试判定
- 重试循环每轮开始先检查 `ctx.Done()`，已取消/超时立即返回 `ctx.Err()`。
- `isRetryableError` 显式将 `context.Canceled`/`DeadlineExceeded` 判为不可重试；新增 5xx（502/503/504/bad gateway/service unavailable/gateway timeout/internal server error）为可重试。

### 3.3 限流使用服务器 reset 时间
- 命中 Rate Limit 时改调 `rateLimiter.HandleRateLimit(ctx, model, err, 2*time.Minute)`：内部用 `ParseResetTime` 解析服务器返回的 reset，解析不到才回退 2 分钟——接入原死代码。

### 3.4 模型池优先级排序（model_provider.go）
- `GetModelPool` 拉取 API Key 后，用 `sort.SliceStable` 按 `Priority` 升序、`ID` 升序显式排序（与 `GetHighestPriority` 的 `priority ASC, id ASC` 一致），保证 `ProxyChatModel` 取 `[0]` 即最高优先级，不依赖仓储返回顺序。

## 4. 影响模块

| 文件 | 变更 |
| --- | --- |
| `proxy_model.go` | 退避+抖动、ctx 检查、可重试判定（含 5xx/ctx）、限流接 HandleRateLimit |
| `model_provider.go` | 模型池显式优先级排序 |

## 5. 测试设计

- `proxy_model_test.go`：退避区间与上限、可重试分类（ctx/网络/429/5xx/4xx）、已取消 ctx 立即返回不调用 executor。

## 6. 已知限制

- 重试次数（内层 3 次）与 ADK 外层重试的合并治理未纳入本批；Stream 中途失败仍无法 failover（属后续）。
- 错误分类仍基于字符串匹配，未使用类型化 HTTP 状态。

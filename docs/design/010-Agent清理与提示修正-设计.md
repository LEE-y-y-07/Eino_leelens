# 010-Agent 清理与提示修正-设计

## 变更记录表

| 日期 | 版本 | 变更人 | 变更内容 |
| --- | --- | --- | --- |
| 2026-07-12 | v1.0 | 李榆阳 | 初稿：修工具加载日志变量 bug、移除 system prompt 泄漏的迭代计数器 |

## 1. 背景与问题

`manager.go` 存在两处影响诊断与提示质量的问题：

1. **日志打印错变量**（`manager.go:285`）：工具加载失败分支打印的是外层 `err`（此处通常为 nil），而非真正的工具错误 `tErr`，导致 “tool not found” 诊断信息丢失。
2. **系统提示泄漏内部计数器**（`manager.go:335`）：`config.Instruction + "\n 最大交互次数 %d"` 把内部迭代上限拼进 system prompt。迭代上限已由 `config.MaxIterations` 交运行时强制执行，无需也不应告知模型。

## 2. 目标与边界

- 目标：修正诊断日志、净化 system prompt。
- 边界：仅改 `internal/pkg/adkagents/manager.go`；不改行为契约（MaxIterations 仍由运行时强制）。

## 3. 设计方案

1. `manager.go:285` 将日志变量由 `err` 改为 `tErr`，并加注释说明。
2. 移除 `if def.MaxIterations > 0 { config.Instruction += "\n 最大交互次数 %d" }` 代码块，改为注释说明迭代上限由 `config.MaxIterations` 承担。

## 4. 影响模块

| 文件 | 变更 |
| --- | --- |
| `internal/pkg/adkagents/manager.go` | 日志变量修正；移除 prompt 计数器拼接 |

## 5. 测试与验证

- `go build ./...`、`go vet`、`go test ./internal/pkg/adkagents/...` 通过（行为不变，无需新增用例）。

## 6. 已知限制

- 其余较大清理项（klog→zap 全量迁移、taskID 裸字符串 context key、死代码删除、缓存冻结 agent 复用风险）跨包/高风险，未纳入本批，留待专项。

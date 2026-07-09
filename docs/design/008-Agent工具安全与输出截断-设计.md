# 008-Agent 工具安全与输出截断-设计

## 变更记录表

| 日期 | 版本 | 变更人 | 变更内容 |
| --- | --- | --- | --- |
| 2026-07-08 | v1.0 | 李榆阳 | 初稿：命令安全 deny-list、命令/文档/目录输出上限 |

## 1. 背景与问题

对照优秀 Agent 的工具安全与上下文治理，本仓库存在两类高危问题：

1. **`run_terminal_command` 近乎无限制 shell**：`AllowedCommands` 从未配置，唯一防线 `ContainsPathTraversal` 只是 `../` 子串匹配，`rm -rf`、`curl|sh`、`sudo` 等破坏性/提权/下载即执行命令全部放行。
2. **多处工具输出无上限**：命令 stdout/stderr、`read_doc` 全文、`list_dir recursive` 均无字节/条目上限，单次调用即可灌爆模型上下文。

## 2. 目标与边界

- 目标：在不破坏既有只读分析、git、构建、python 用途的前提下，拦截明显危险命令并给所有大输出加上限。
- 边界：仅改动 `tools/cmd.go`、`tools/read_doc.go`、`tools/filesystem.go`；不改运行时与模型；保持工具错误以 `Error:` 字符串返回，避免中断 ReAct 节点。

## 3. 设计方案

### 3.1 命令安全（cmd.go）
- 新增 `deniedCommandPatterns` 危险模式集合（`rm -rf`、`mkfs`、`dd if=`、fork 炸弹、`shutdown/reboot`、`sudo`、`> /dev/`、`chmod -R 777` 等）与 `isDeniedCommand`，并识别 `curl|wget ... | sh/bash` 下载即执行。命中即返回 `Error:` 字符串（模型可感知改道，不中断节点）。
- 采用 **deny-list 而非 allow-list**：避免破坏现有 agent 大量合法命令；只拦明确危险项。
- 校验类错误（command required / not allowed / security violation）统一改为返回 `Error:` 字符串，与其他工具一致。

### 3.2 输出上限
- **命令输出**：`maxCmdStreamRunes=15000`，stdout/stderr 各自按 rune 边界截断并追加省略标记（不切断多字节字符）。
- **read_doc**：`maxDocContentRunes=100000` 安全上限，超长追加截断标记。
- **list_dir recursive**：`maxListDirEntries=2000`，达到即 `SkipAll` 停止遍历并追加提示，引导用 `dir`/`search_*` 缩小范围。

## 4. 影响模块

| 文件 | 变更 |
| --- | --- |
| `tools/cmd.go` | deny-list、下载即执行拦截、输出截断、校验错误改字符串、描述补充限制 |
| `tools/read_doc.go` | 文档内容字符上限 |
| `tools/filesystem.go` | 递归列目录条目上限 |

## 5. 测试设计

- `cmd_test.go`：危险命令被拒、安全命令放行、空命令提示、`truncateRunes` 边界（未超限原样、超限截断且不切断中文）。

## 6. 已知限制

- deny-list 为子串匹配，无法覆盖全部混淆写法（如 base64 解码后执行）；彻底隔离需沙箱/容器，属后续增强。
- `ContainsPathTraversal` 的 `..` 误报为既有问题，本批不动以免削弱安全语义。

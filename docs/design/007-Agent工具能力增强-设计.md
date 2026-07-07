# 007-Agent 工具能力增强-设计

## 变更记录表

| 日期 | 版本 | 变更人 | 变更内容 |
| --- | --- | --- | --- |
| 2026-07-04 | v1.0 | LYY | 初稿：新增内容检索工具、read_file 分页、search_files 修复 |

---

## 1. 背景与问题

对照业界优秀代码分析 Agent（如 Claude Code）梳理本仓库 Agent 工具集，发现三处能力/正确性差距：

1. **缺少内容检索能力**：现有 `search_files` 只能按文件名 glob 匹配，Agent 无法按正则/关键字搜索**代码内容**，这是代码分析场景的核心能力缺失。
2. **`read_file` 无法分页**：底层 `ReadFile` 支持 `offset`，但工具包装层 `ReadFileTool` 未透传该参数，导致超过 `limit`（上限 500 行）的文件尾部永远无法读取；同时使用默认 `bufio.Scanner`，其 64KB 单行上限会让压缩文件 / 单行大文件直接报错。
3. **`search_files` 两处缺陷**：截断提示恒显示 `(0 more results truncated)`（先截断后计算溢出数）；且遍历时不应用 `.gitignore` / 默认忽略目录，会爬进 `.git`、`node_modules`。

## 2. 目标与边界

- 目标：补齐内容检索、修复分页与截断缺陷，使工具集更贴近优秀 Agent。
- 边界：仅改动 `internal/pkg/adkagents/tools/` 工具层与工具注册；不改动运行时循环、模型、编排；所有工具保持**只读**语义。

## 3. 设计方案

### 3.1 新增 `search_content` 工具（正则内容检索）

- 新增 `tools/search_content_impl.go`（纯逻辑）与 `tools/search_content.go`（Eino 工具包装），并在 `tools_providers.go` 注册。
- 入参：
  - `pattern`（必填）：Go 正则表达式（RE2 语法）。
  - `path`（可选）：限定搜索子目录，默认仓库根。
  - `file_glob`（可选）：按文件名 glob 过滤，如 `*.go`。
  - `ignore_case`（可选）：忽略大小写。
- 行为：
  - 复用 `isPathSafe` 做路径越界防护。
  - 复用 `loadIgnorePatterns` + 默认忽略目录 + `shouldIgnorePath`，跳过 `.git`/`node_modules`/gitignore 命中项。
  - 跳过疑似二进制文件（含 NUL 字节）与超过 `maxFileSizeBytes`（2MB）的文件。
  - 逐行匹配，使用可容纳长行的 `bufio.Reader`；单行输出截断到 `maxLineChars`（300）避免灌爆上下文。
  - 输出格式 `相对路径:行号: 匹配行`，总条数上限 `maxMatches`（200），溢出时给出**准确**的溢出计数与收窄建议。
- 返回：字符串结果；错误以 `Error: ...` 字符串形式返回给模型（与其他工具一致），不中断节点。

### 3.2 `read_file` 分页与长行修复

- `read_file.go`：入参新增 `offset`，Info 描述补充分页与上限说明，并透传到 `ReadFileArgs.Offset`。
- `read_file_impl.go`：
  - 将 `bufio.Scanner` 缓冲区上限提升至 `maxFileSize`（1MB），使 <=1MB 文件内的任意长行都能扫描，消除“token too long”。
  - 修正截断footer：由无意义的 `int(info.Size())/100` 改为**可操作**提示，明确“已在第 N 行截断，使用 offset=N 继续”。

### 3.3 `search_files` 修复

- 修正截断计数：先计算溢出数再切片，消除恒为 0 的缺陷。
- `globSearch` 增加 `basePath` 入参，遍历时对目录用 `SkipDir` 跳过忽略目录、对文件应用忽略规则，行为与 `list_dir` 一致。

## 4. 影响模块

| 文件 | 变更 |
| --- | --- |
| `tools/search_content_impl.go` | 新增：内容检索核心逻辑 |
| `tools/search_content.go` | 新增：Eino 工具包装 |
| `tools_providers.go` | 注册 `search_content` |
| `tools/read_file.go` | 透传 `offset`、完善描述 |
| `tools/read_file_impl.go` | 长行缓冲、修正截断提示 |
| `tools/search_files.go` | 完善描述 |
| `tools/search_files_impl.go` | 修截断计数、遍历应用忽略规则 |

## 5. 测试设计

- `search_content`：命中/未命中、正则、`file_glob` 过滤、忽略目录跳过、二进制跳过、长行截断、结果上限截断。
- `read_file`：`offset` 分页读取尾部、长单行不再报错、截断提示可操作。
- `search_files`：截断计数正确、忽略目录不出现在结果中。

## 6. 已知限制

- `search_content` 为顺序遍历，超大仓库无并发；后续可加并发与结果流式返回。
- 正则为 Go RE2，不支持反向引用等 PCRE 特性。

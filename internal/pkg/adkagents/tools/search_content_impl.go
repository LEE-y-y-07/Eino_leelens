package tools

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SearchContentArgs 内容检索入参
type SearchContentArgs struct {
	// Pattern 正则表达式（Go RE2 语法），必填
	Pattern string `json:"pattern"`
	// Path 限定搜索的子目录，默认仓库根
	Path string `json:"path,omitempty"`
	// FileGlob 按文件名 glob 过滤，如 *.go
	FileGlob string `json:"file_glob,omitempty"`
	// IgnoreCase 是否忽略大小写
	IgnoreCase bool `json:"ignore_case,omitempty"`
}

const (
	// scMaxMatches 返回给模型的最大匹配行数，防止灌爆上下文
	scMaxMatches = 200
	// scMaxFileSizeBytes 单文件大小上限，超过则跳过（避免读超大文件）
	scMaxFileSizeBytes = 2 * 1024 * 1024
	// scMaxLineChars 单行输出最大字符数，超过则截断
	scMaxLineChars = 300
)

// defaultIgnoredNames 返回内容/文件检索时默认跳过的目录与文件名集合。
// 与 list_dir 的忽略集合保持一致，避免 Agent 搜索到 .git、node_modules 等无关内容。
func defaultIgnoredNames() map[string]bool {
	return map[string]bool{
		".git":         true,
		".idea":        true,
		".vscode":      true,
		".DS_Store":    true,
		"node_modules": true,
		"dist":         true,
		"build":        true,
		"vendor":       true,
	}
}

// SearchContent 在代码仓库中按正则搜索文件内容。
// 复用 isPathSafe 做越界防护，复用 .gitignore / 默认忽略目录规则跳过无关文件，
// 跳过疑似二进制与超大文件，逐行匹配并对输出做条数与单行长度的双重上限。
func SearchContent(args json.RawMessage, basePath string) (string, error) {
	var params SearchContentArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}

	if strings.TrimSpace(params.Pattern) == "" {
		return "", fmt.Errorf("pattern is required")
	}

	// 编译正则；忽略大小写时加 (?i) 前缀标志
	expr := params.Pattern
	if params.IgnoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", fmt.Errorf("invalid regex pattern: %w", err)
	}

	// 计算搜索根路径并做越界检查（与其他工具一致）
	root := filepath.Join(basePath, params.Path)
	if strings.HasPrefix(params.Path, "/") {
		root = params.Path
	}
	if !isPathSafe(basePath, root) {
		return "", fmt.Errorf("path escapes base directory: %s", params.Path)
	}

	// 忽略规则：默认忽略目录 + .gitignore/.dockerignore
	ignoredNames := defaultIgnoredNames()
	ignorePatterns := loadIgnorePatterns(basePath)

	var (
		matches   []string
		truncated bool
	)

	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 单个条目出错不终止整体遍历
		}

		// 相对仓库根的路径，用于匹配忽略规则
		relToRoot, relErr := filepath.Rel(basePath, p)
		if relErr != nil {
			relToRoot = d.Name()
		}

		if d.IsDir() {
			// 命中忽略规则的目录整棵跳过
			if p != root && shouldIgnorePath(relToRoot, d.Name(), true, false, ignoredNames, ignorePatterns) {
				return filepath.SkipDir
			}
			return nil
		}

		// 达到匹配上限后停止后续文件扫描
		if len(matches) >= scMaxMatches {
			truncated = true
			return filepath.SkipAll
		}

		// 应用忽略规则与文件名 glob 过滤
		if shouldIgnorePath(relToRoot, d.Name(), false, false, ignoredNames, ignorePatterns) {
			return nil
		}
		if params.FileGlob != "" {
			ok, _ := filepath.Match(params.FileGlob, d.Name())
			if !ok {
				return nil
			}
		}

		// 跳过超大文件
		if info, statErr := d.Info(); statErr == nil && info.Size() > scMaxFileSizeBytes {
			return nil
		}

		fileMatches, hitLimit := scanFileForMatches(p, re, scMaxMatches-len(matches))
		if hitLimit {
			truncated = true
		}
		// 输出使用相对搜索根的路径，便于阅读
		relToSearch, _ := filepath.Rel(root, p)
		relToSearch = filepath.ToSlash(relToSearch)
		for _, m := range fileMatches {
			matches = append(matches, fmt.Sprintf("%s:%s", relToSearch, m))
		}
		if len(matches) >= scMaxMatches {
			truncated = true
			return filepath.SkipAll
		}
		return nil
	})
	if walkErr != nil {
		return "", fmt.Errorf("search failed: %w", walkErr)
	}

	if len(matches) == 0 {
		return fmt.Sprintf("No content matching /%s/ found in %s.", params.Pattern, orDot(params.Path)), nil
	}

	result := strings.Join(matches, "\n")
	if truncated {
		result += fmt.Sprintf("\n... (results truncated at %d matches; narrow the search with path or file_glob)", scMaxMatches)
	}
	return result, nil
}

// scanFileForMatches 逐行扫描单个文件并返回命中行（格式 "行号: 内容"）。
// limit 为本文件最多返回的匹配数；命中上限时 hitLimit 为 true。
// 遇到疑似二进制文件（含 NUL 字节的行）立即放弃该文件。
func scanFileForMatches(path string, re *regexp.Regexp, limit int) (lines []string, hitLimit bool) {
	if limit <= 0 {
		return nil, true
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	lineNo := 0
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lineNo++
			// 二进制探测：含 NUL 字节则视为二进制文件，跳过整个文件
			if strings.IndexByte(line, 0) >= 0 {
				return nil, false
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if re.MatchString(trimmed) {
				if len(trimmed) > scMaxLineChars {
					trimmed = trimmed[:scMaxLineChars] + "…"
				}
				lines = append(lines, fmt.Sprintf("%d: %s", lineNo, trimmed))
				if len(lines) >= limit {
					return lines, true
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			// 读取出错（如超长无换行超过内部限制）：返回已收集结果
			break
		}
	}
	return lines, false
}

// orDot 空路径时返回 "." 便于提示可读
func orDot(p string) string {
	if strings.TrimSpace(p) == "" {
		return "."
	}
	return p
}

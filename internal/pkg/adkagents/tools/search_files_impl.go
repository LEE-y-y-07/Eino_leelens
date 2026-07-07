package tools

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"k8s.io/klog/v2"
)

type SearchFilesArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
}

func SearchFiles(args json.RawMessage, basePath string) (string, error) {
	var params SearchFilesArgs
	if err := json.Unmarshal(args, &params); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}

	if params.Pattern == "" {
		return "", fmt.Errorf("pattern is required")
	}

	klog.V(6).Infof("搜索basePath=%s, path=%s, pattern=%s", basePath, params.Path, params.Pattern)

	fullPath := filepath.Join(basePath, params.Path)
	if strings.HasPrefix(params.Path, "/") {
		fullPath = params.Path
	}

	if !isPathSafe(basePath, fullPath) {
		return "", fmt.Errorf("path escapes base directory: %s", params.Path)
	}

	klog.V(6).Infof("最终执行搜索路径为:[%s]", fullPath)
	files, err := globSearch(basePath, fullPath, params.Pattern)
	if err != nil {
		return "", fmt.Errorf("search failed: %w", err)
	}

	const maxResults = 100
	if len(files) > maxResults {
		// 先计算溢出数再截断，避免恒显示 "0 more results" 的缺陷
		overflow := len(files) - maxResults
		files = files[:maxResults]
		files = append(files, fmt.Sprintf("... (%d more results truncated)", overflow))
	}

	if len(files) == 0 {
		return fmt.Sprintf("No files found matching the pattern in %s.", params.Path), nil
	}

	var lines []string
	for index, file := range files {
		lines = append(lines, fmt.Sprintf("%d: %s", index+1, file))
	}

	return strings.Join(lines, "\n"), nil
}

// globSearch 在 root 下按 glob 模式搜索文件。
// basePath 为仓库根，用于结合 .gitignore / 默认忽略目录规则过滤结果，
// 与 list_dir 保持一致，避免结果混入 .git、node_modules 等无关内容。
func globSearch(basePath, root, pattern string) ([]string, error) {
	var results []string

	ignoredNames := defaultIgnoredNames()
	ignorePatterns := loadIgnorePatterns(basePath)

	// ignored 判断某绝对路径是否命中忽略规则
	ignored := func(absPath string, isDir bool) bool {
		relToRoot, err := filepath.Rel(basePath, absPath)
		if err != nil {
			relToRoot = filepath.Base(absPath)
		}
		return shouldIgnorePath(relToRoot, filepath.Base(absPath), isDir, false, ignoredNames, ignorePatterns)
	}

	if !strings.Contains(pattern, "**") {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			info, statErr := os.Stat(m)
			isDir := statErr == nil && info.IsDir()
			if ignored(m, isDir) {
				continue
			}
			rel, _ := filepath.Rel(root, m)
			results = append(results, filepath.ToSlash(rel))
		}
		return results, nil
	}

	parts := strings.Split(pattern, "**")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid pattern with multiple **: %s", pattern)
	}

	prefix := strings.TrimPrefix(parts[0], "/")
	suffix := strings.TrimPrefix(parts[1], "/")

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		if d.IsDir() {
			// 命中忽略规则的目录整棵跳过（含 .git、node_modules 等）
			if path != root && ignored(path, true) {
				return filepath.SkipDir
			}
			return nil
		}

		if ignored(path, false) {
			return nil
		}

		relPath, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}

		if prefix != "" && !strings.HasPrefix(relPath, prefix) {
			return nil
		}

		if suffix != "" {
			matched, err := filepath.Match(suffix, filepath.Base(relPath))
			if err != nil || !matched {
				return nil
			}
		}

		results = append(results, filepath.ToSlash(relPath))
		return nil
	})

	return results, err
}

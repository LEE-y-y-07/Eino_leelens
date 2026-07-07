package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile 测试辅助：写入文件
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestSearchContent_Basic(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "package main\nfunc Hello() {}\n")
	writeFile(t, filepath.Join(dir, "b.txt"), "nothing here\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "func Hello"})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if !strings.Contains(out, "a.go:2: func Hello() {}") {
		t.Errorf("expected match with path:line, got:\n%s", out)
	}
	if strings.Contains(out, "b.txt") {
		t.Errorf("unexpected match in b.txt:\n%s", out)
	}
}

func TestSearchContent_FileGlob(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "TODO: fix\n")
	writeFile(t, filepath.Join(dir, "a.md"), "TODO: fix\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "TODO", FileGlob: "*.go"})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if !strings.Contains(out, "a.go") || strings.Contains(out, "a.md") {
		t.Errorf("file_glob filter not applied, got:\n%s", out)
	}
}

func TestSearchContent_IgnoreCase(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "HeLLo World\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "hello", IgnoreCase: true})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if !strings.Contains(out, "a.go:1") {
		t.Errorf("ignore_case not applied, got:\n%s", out)
	}
}

func TestSearchContent_SkipsIgnoredDirs(t *testing.T) {
	dir := t.TempDir()
	nm := filepath.Join(dir, "node_modules")
	if err := os.Mkdir(nm, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(nm, "dep.js"), "needle\n")
	writeFile(t, filepath.Join(dir, "src.js"), "needle\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "needle"})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if strings.Contains(out, "node_modules") {
		t.Errorf("should skip node_modules, got:\n%s", out)
	}
	if !strings.Contains(out, "src.js") {
		t.Errorf("expected match in src.js, got:\n%s", out)
	}
}

func TestSearchContent_SkipsBinary(t *testing.T) {
	dir := t.TempDir()
	// 含 NUL 字节的文件应被视为二进制并跳过
	writeFile(t, filepath.Join(dir, "bin.dat"), "needle\x00more needle\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "needle"})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if strings.Contains(out, "bin.dat") {
		t.Errorf("binary file should be skipped, got:\n%s", out)
	}
}

func TestSearchContent_NoMatch(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "package main\n")

	args, _ := json.Marshal(SearchContentArgs{Pattern: "zzz-not-present"})
	out, err := SearchContent(args, dir)
	if err != nil {
		t.Fatalf("SearchContent failed: %v", err)
	}
	if !strings.Contains(out, "No content matching") {
		t.Errorf("expected no-match message, got:\n%s", out)
	}
}

func TestSearchContent_InvalidRegex(t *testing.T) {
	dir := t.TempDir()
	args, _ := json.Marshal(SearchContentArgs{Pattern: "("})
	_, err := SearchContent(args, dir)
	if err == nil {
		t.Errorf("expected error for invalid regex")
	}
}

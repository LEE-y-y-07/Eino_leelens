package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFileLineCount(t *testing.T) {
	tempDir := t.TempDir()

	var lines []string
	for i := 1; i <= 200; i++ {
		lines = append(lines, "Line "+string(rune('0'+i%10)))
	}
	content := strings.Join(lines, "\n")
	testFile := filepath.Join(tempDir, "lines.txt")
	os.WriteFile(testFile, []byte(content), 0644)

	tests := []struct {
		name     string
		offset   int
		limit    int
		expected int
	}{
		{
			name:     "default limit (100)",
			offset:   1,
			limit:    0,
			expected: 101,
		},
		{
			name:     "custom limit 50",
			offset:   1,
			limit:    50,
			expected: 51,
		},
		{
			name:     "max limit 500",
			offset:   1,
			limit:    1000,
			expected: 200,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := ReadFileArgs{
				Path:   "lines.txt",
				Offset: tt.offset,
				Limit:  tt.limit,
			}
			argsJSON, _ := json.Marshal(args)
			result, err := ReadFile(argsJSON, tempDir)
			if err != nil {
				t.Fatalf("ReadFile() unexpected error: %v", err)
			}

			resultLines := strings.Split(strings.TrimSpace(result), "\n")
			if len(resultLines) != tt.expected {
				t.Errorf("ReadFile() expected %d lines, got %d", tt.expected, len(resultLines))
			}
			if len(resultLines) > 0 && !strings.HasPrefix(resultLines[0], fmt.Sprintf("%d: ", tt.offset)) {
				t.Errorf("ReadFile() first line should start with line number %d, got %s", tt.offset, resultLines[0])
			}
		})
	}
}

// TestReadFile_OffsetPaging 验证 offset 分页可读取文件尾部（此前 wrapper 未透传 offset 时不可达）。
func TestReadFile_OffsetPaging(t *testing.T) {
	tempDir := t.TempDir()
	var lines []string
	for i := 1; i <= 200; i++ {
		lines = append(lines, fmt.Sprintf("content-%d", i))
	}
	testFile := filepath.Join(tempDir, "lines.txt")
	os.WriteFile(testFile, []byte(strings.Join(lines, "\n")), 0644)

	args, _ := json.Marshal(ReadFileArgs{Path: "lines.txt", Offset: 150, Limit: 100})
	result, err := ReadFile(args, tempDir)
	if err != nil {
		t.Fatalf("ReadFile() unexpected error: %v", err)
	}
	if !strings.HasPrefix(result, "150: content-150") {
		t.Errorf("expected first line at offset 150, got: %q", strings.SplitN(result, "\n", 2)[0])
	}
	if !strings.Contains(result, "200: content-200") {
		t.Errorf("expected tail (line 200) to be reachable via offset, got:\n%s", result)
	}
}

// TestReadFile_LongLine 验证超长单行（>64KB 默认扫描上限）不再报错。
func TestReadFile_LongLine(t *testing.T) {
	tempDir := t.TempDir()
	long := strings.Repeat("a", 100*1024) // 100KB 单行，超过 bufio.Scanner 默认 64KB
	testFile := filepath.Join(tempDir, "long.txt")
	os.WriteFile(testFile, []byte(long+"\n"), 0644)

	args, _ := json.Marshal(ReadFileArgs{Path: "long.txt", Limit: 10})
	result, err := ReadFile(args, tempDir)
	if err != nil {
		t.Fatalf("ReadFile() should handle long lines, got error: %v", err)
	}
	if !strings.HasPrefix(result, "1: aaaa") {
		t.Errorf("expected long line content, got prefix: %q", result[:min(20, len(result))])
	}
}

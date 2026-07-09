package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// maxCmdStreamRunes 单个输出流(stdout/stderr)返回给模型的最大字符数，
// 防止一次 cat 大文件 / 啰嗦构建把模型上下文窗口灌爆。
const maxCmdStreamRunes = 15000

// deniedCommandPatterns 明确危险/破坏性命令模式（小写子串匹配）。
// 本工具主要服务于只读代码分析，禁止明显的破坏性、提权与“下载即执行”操作。
var deniedCommandPatterns = []string{
	"rm -rf", "rm -fr", "rm -r /", "rm --recursive",
	"mkfs", "dd if=", ":(){", // 格式化 / 裸写设备 / fork 炸弹
	"shutdown", "reboot", "poweroff", "halt ",
	"chmod -r 777", "chown -r ",
	"sudo ",
	"> /dev/", "of=/dev/",
}

// isDeniedCommand 判断命令是否命中危险模式；命中返回具体原因。
func isDeniedCommand(command string) (bool, string) {
	lc := strings.ToLower(command)
	for _, p := range deniedCommandPatterns {
		if strings.Contains(lc, p) {
			return true, p
		}
	}
	// 下载即执行：curl/wget 结果管道到 shell 执行
	if strings.Contains(lc, "curl") || strings.Contains(lc, "wget") {
		if strings.Contains(lc, "|sh") || strings.Contains(lc, "| sh") ||
			strings.Contains(lc, "|bash") || strings.Contains(lc, "| bash") {
			return true, "download-and-execute pipeline"
		}
	}
	return false, ""
}

// truncateRunes 按字符数上限截断字符串，超出时追加省略标记。
// 按 rune 边界截断，避免切断多字节（如中文）字符。
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + fmt.Sprintf("\n... [输出已截断，省略 %d 个字符]", len(r)-max)
}

// RunTerminalCommandTool allows agents to execute terminal commands.
type RunTerminalCommandTool struct {
	// WorkingDir is the default working directory for commands
	WorkingDir string
	// basePath is the root directory for security validation
	basePath string
	// Timeout is the maximum duration for command execution
	Timeout time.Duration
	// AllowedCommands is a list of allowed command prefixes (empty = allow all)
	AllowedCommands []string
}

// RunTerminalCommandArgs defines the arguments for run_terminal_command tool.
type RunTerminalCommandArgs struct {
	// Command is the shell command to execute
	Command string `json:"command"`
	// WorkingDir optionally specifies the working directory
	WorkingDir string `json:"working_dir,omitempty"`
}

// NewRunTerminalCommandTool creates a new run_terminal_command tool.
func NewRunTerminalCommandTool(workingDir string) *RunTerminalCommandTool {
	return &RunTerminalCommandTool{
		WorkingDir: workingDir,
		basePath:   workingDir,
		Timeout:    30 * time.Second,
	}
}

// Info returns the tool's schema information.
func (t *RunTerminalCommandTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "run_terminal_command",
		Desc: `Execute a terminal/shell command and return the output.
Use this tool to:
- Run git commands (git status, git diff, git commit,tree --charset utf-8 etc.)
- Execute build commands
- Run scripts (python3 <script>,uv run <script>)
- Check file contents with cat, ls, etc.

Returns stdout and stderr from the command execution.
Note: destructive/privileged commands (rm -rf, mkfs, dd, shutdown, sudo, curl|sh, ...) are blocked, and very large output is truncated.`,
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"command": {
				Type:     schema.String,
				Desc:     "The shell command to execute (e.g., 'git status', 'ls -la','tree --charset utf-8')",
				Required: true,
			},
			"working_dir": {
				Type:     schema.String,
				Desc:     "Optional working directory for the command. Must be within the repository directory. Defaults to repository root directory.",
				Required: false,
			},
		}),
	}, nil
}

// InvokableRun executes the tool and returns the command output.
func (t *RunTerminalCommandTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	var args RunTerminalCommandArgs
	if err := json.Unmarshal([]byte(argumentsInJSON), &args); err != nil {
		return "", fmt.Errorf("failed to parse arguments: %w", err)
	}

	if args.Command == "" {
		return "Error: command is required", nil
	}

	// 安全校验：拒绝明显危险/破坏性命令（返回字符串让模型可感知并改用其他方式，而非中断节点）
	if denied, reason := isDeniedCommand(args.Command); denied {
		return fmt.Sprintf("Error: 命令被安全策略拒绝（命中危险模式 %q）: %s", reason, args.Command), nil
	}

	// Check allowed commands if configured
	if len(t.AllowedCommands) > 0 {
		allowed := false
		for _, prefix := range t.AllowedCommands {
			if strings.HasPrefix(args.Command, prefix) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Sprintf("Error: command not allowed: %s", args.Command), nil
		}
	}

	// Determine working directory
	workingDir := t.WorkingDir
	if args.WorkingDir != "" {
		workingDir = args.WorkingDir
	}

	// Security validation: ensure working directory is within base path
	if err := ValidateWorkingDir(t.basePath, workingDir); err != nil {
		return fmt.Sprintf("Error: security violation: %v", err), nil
	}

	// Security validation: check for path traversal in command
	if ContainsPathTraversal(args.Command) {
		return "Error: security violation: command contains path traversal sequences", nil
	}

	// Create command with timeout context
	timeoutCtx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()

	cmd := exec.CommandContext(timeoutCtx, "sh", "-c", args.Command)
	if workingDir != "" {
		cmd.Dir = workingDir
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	// Build result（对每个输出流做字符数上限截断，防止灌爆模型上下文）
	var result strings.Builder
	if stdout.Len() > 0 {
		result.WriteString("STDOUT:\n")
		result.WriteString(truncateRunes(stdout.String(), maxCmdStreamRunes))
	}
	if stderr.Len() > 0 {
		if result.Len() > 0 {
			result.WriteString("\n")
		}
		result.WriteString("STDERR:\n")
		result.WriteString(truncateRunes(stderr.String(), maxCmdStreamRunes))
	}

	if err != nil {
		if result.Len() > 0 {
			result.WriteString("\n")
		}
		result.WriteString(fmt.Sprintf("EXIT ERROR: %v", err))
	}

	if result.Len() == 0 {
		return "(command completed with no output)", nil
	}

	return result.String(), nil
}

// Ensure RunTerminalCommandTool implements tool.InvokableTool
var _ tool.InvokableTool = (*RunTerminalCommandTool)(nil)

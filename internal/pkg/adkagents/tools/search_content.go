package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"k8s.io/klog/v2"
)

// SearchContentTool 内容检索工具
// 实现 Eino 的 tool.BaseTool 接口，按正则在仓库文件内容中搜索匹配行
type SearchContentTool struct {
	basePath string // 基础路径
}

// NewSearchContentTool 创建内容检索工具
// basePath: 操作的基础路径
func NewSearchContentTool(basePath string) *SearchContentTool {
	klog.V(6).Infof("[SearchContentTool] 创建工具实例: basePath=%s", basePath)
	return &SearchContentTool{basePath: basePath}
}

// Info 返回工具信息
// 实现 tool.BaseTool 接口
func (t *SearchContentTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	klog.V(6).Infof("[SearchContentTool] 获取工具信息")
	return &schema.ToolInfo{
		Name: "search_content",
		Desc: "Search file CONTENTS by a regular expression (Go RE2 syntax) across the repository, like grep. " +
			"Returns matching lines as 'relative/path:lineNo: line'. " +
			"Automatically skips .git/node_modules and .gitignore'd paths and binary files. " +
			"Results are capped at 200 matches — use path or file_glob to narrow the search.",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"pattern": {
				Type: schema.String,
				Desc: "Regular expression (Go RE2 syntax) to match against each line",
			},
			"path": {
				Type: schema.String,
				Desc: "Optional sub-directory to limit the search (relative to repo root, defaults to whole repo)",
			},
			"file_glob": {
				Type: schema.String,
				Desc: "Optional filename glob filter, e.g. *.go or *.ts",
			},
			"ignore_case": {
				Type: schema.Boolean,
				Desc: "Case-insensitive match (optional, default false)",
			},
		}),
	}, nil
}

// InvokableRun 执行工具调用
// 按正则搜索文件内容
// 注意: 工具调用的输入输出日志由 EinoCallbacks 处理，此处仅记录业务相关日志
func (t *SearchContentTool) InvokableRun(ctx context.Context, arguments string, opts ...tool.Option) (string, error) {
	var args struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		FileGlob   string `json:"file_glob"`
		IgnoreCase bool   `json:"ignore_case"`
	}

	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		klog.Errorf("[SearchContentTool] 参数解析失败: %v", err)
		return "", fmt.Errorf("invalid arguments: %w", err)
	}

	klog.V(6).Infof("[SearchContentTool] 搜索内容: pattern=%s, path=%s, file_glob=%s, ignore_case=%v",
		args.Pattern, args.Path, args.FileGlob, args.IgnoreCase)

	searchArgs, _ := json.Marshal(SearchContentArgs{
		Pattern:    args.Pattern,
		Path:       args.Path,
		FileGlob:   args.FileGlob,
		IgnoreCase: args.IgnoreCase,
	})

	result, err := SearchContent(searchArgs, t.basePath)
	if err != nil {
		klog.Errorf("[SearchContentTool] 搜索内容失败: %v", err)
		// 将错误信息作为字符串返回给大模型，而不是返回 error 中断节点执行
		return fmt.Sprintf("Error: %v", err), nil
	}

	return result, nil
}

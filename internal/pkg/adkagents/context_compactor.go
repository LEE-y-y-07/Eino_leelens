package adkagents

import (
	"fmt"

	"github.com/cloudwego/eino/schema"
)

// 上下文压缩参数
const (
	// maxContextTokens 输入历史的 token 预算（估算值）。超过则触发压缩，
	// 防止 ReAct 多轮迭代把消息历史堆到超出模型上下文窗口 / 成本失控。
	maxContextTokens = 120000
	// compactMiddleCap 压缩时“中间”消息内容保留的最大字符数。
	compactMiddleCap = 2000
	// keepRecentMessages 末尾保留 verbatim（不压缩）的消息条数，保证最近上下文完整。
	keepRecentMessages = 8
)

// estimateTokens 粗略估算消息列表的 token 数。
// 采用 (字符数)/3 的保守经验值（中英文 / 代码混合），仅用于判断是否触发压缩，不要求精确。
func estimateTokens(msgs []*schema.Message) int {
	chars := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		chars += len([]rune(m.Content))
		// 工具调用的名称与参数也计入
		for _, tc := range m.ToolCalls {
			chars += len([]rune(tc.Function.Name)) + len([]rune(tc.Function.Arguments))
		}
	}
	return chars / 3
}

// compactMessages 在历史超出 token 预算时对消息列表压缩后返回新切片。
//
// 策略（确定性、不额外调用模型、保持 tool_call/tool_result 配对）：
//   - 始终 verbatim 保留：所有 system 消息、第一条 user 消息（任务锚点）、最近 keepRecentMessages 条；
//   - 对“中间”消息仅截断其 Content（保留消息本身与 ToolCalls/ToolCallID，避免破坏配对导致 API 报错）；
//   - 被截断的消息使用副本，绝不原地修改原消息（避免污染 ADK 会话历史中共享的消息指针）。
//
// 未超预算时原样返回（零拷贝）。
func compactMessages(msgs []*schema.Message) []*schema.Message {
	if len(msgs) == 0 || estimateTokens(msgs) <= maxContextTokens {
		return msgs
	}

	n := len(msgs)
	keep := make([]bool, n)

	// 1. 保留所有 system 消息与第一条 user 消息（任务锚点）
	firstUserFound := false
	for i, m := range msgs {
		if m == nil {
			continue
		}
		if m.Role == schema.System {
			keep[i] = true
		}
		if !firstUserFound && m.Role == schema.User {
			keep[i] = true
			firstUserFound = true
		}
	}
	// 2. 保留最近 keepRecentMessages 条
	for i := n - keepRecentMessages; i < n; i++ {
		if i >= 0 {
			keep[i] = true
		}
	}

	// 3. 对中间消息截断内容（副本），保留消息数量与工具调用结构
	out := make([]*schema.Message, n)
	for i, m := range msgs {
		if m == nil || keep[i] {
			out[i] = m
			continue
		}
		r := []rune(m.Content)
		if len(r) > compactMiddleCap {
			cp := *m // 浅拷贝，仅改写 Content，不动 ToolCalls/ToolCallID
			cp.Content = string(r[:compactMiddleCap]) +
				fmt.Sprintf("\n...[历史上下文已压缩，省略 %d 字符]", len(r)-compactMiddleCap)
			out[i] = &cp
		} else {
			out[i] = m
		}
	}
	return out
}

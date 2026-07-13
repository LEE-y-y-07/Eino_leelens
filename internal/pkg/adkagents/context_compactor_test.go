package adkagents

import (
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestCompactMessages_UnderBudget(t *testing.T) {
	msgs := []*schema.Message{
		{Role: schema.System, Content: "sys"},
		{Role: schema.User, Content: "task"},
		{Role: schema.Assistant, Content: "ok"},
	}
	out := compactMessages(msgs)
	// 未超预算：原样返回，内容不变
	if len(out) != len(msgs) {
		t.Fatalf("length changed: %d != %d", len(out), len(msgs))
	}
	for i := range msgs {
		if out[i].Content != msgs[i].Content {
			t.Errorf("msg %d content changed under budget", i)
		}
	}
}

func TestCompactMessages_OverBudget(t *testing.T) {
	big := strings.Repeat("x", 30000) // 每条 3 万字符
	msgs := []*schema.Message{
		{Role: schema.System, Content: "SYSTEM-ANCHOR"},
		{Role: schema.User, Content: "FIRST-TASK"},
	}
	// 中间 20 条大消息（含一条带 ToolCalls 的 assistant）
	for i := 0; i < 20; i++ {
		m := &schema.Message{Role: schema.Assistant, Content: big}
		if i == 0 {
			m.ToolCalls = []schema.ToolCall{{ID: "call_1", Function: schema.FunctionCall{Name: "read_file", Arguments: "{}"}}}
		}
		msgs = append(msgs, m)
		msgs = append(msgs, &schema.Message{Role: schema.Tool, ToolCallID: "call_1", Content: big})
	}
	n := len(msgs)

	// 总量应超预算
	if estimateTokens(msgs) <= maxContextTokens {
		t.Fatalf("test setup: expected over budget, got %d tokens", estimateTokens(msgs))
	}

	out := compactMessages(msgs)

	// 1. 消息数量不变（保证 tool_call/tool_result 配对不被破坏）
	if len(out) != n {
		t.Fatalf("message count changed: %d != %d", len(out), n)
	}
	// 2. system 与第一条 user 原样保留
	if out[0].Content != "SYSTEM-ANCHOR" || out[1].Content != "FIRST-TASK" {
		t.Errorf("anchor messages not preserved verbatim")
	}
	// 3. 中间某条被截断，且带截断标记
	mid := out[3]
	if !strings.Contains(mid.Content, "历史上下文已压缩") {
		t.Errorf("middle message not compacted: len=%d", len([]rune(mid.Content)))
	}
	if len([]rune(mid.Content)) > compactMiddleCap+64 {
		t.Errorf("compacted content too long: %d", len([]rune(mid.Content)))
	}
	// 4. 原始消息未被就地修改（副本语义，避免污染 ADK 历史）
	if len(msgs[3].Content) != 30000 {
		t.Errorf("original message was mutated in place")
	}
	// 5. 带 ToolCalls 的中间 assistant 消息在压缩后仍保留 ToolCalls
	if len(out[2].ToolCalls) != 1 || out[2].ToolCalls[0].Function.Name != "read_file" {
		t.Errorf("ToolCalls lost during compaction")
	}
	// 6. 最近 keepRecentMessages 条 verbatim 保留（未截断）
	last := out[n-1]
	if len([]rune(last.Content)) != 30000 {
		t.Errorf("recent tail message should be kept verbatim, got len=%d", len([]rune(last.Content)))
	}
}

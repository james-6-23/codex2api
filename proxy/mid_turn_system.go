package proxy

import "strings"

// midTurnSystemTracker 决定 Responses input[] 里的 system/developer 消息放在哪里。
//
// 首个模型输出之前的 system/developer 属于会话前言，归入顶层 system；之后才出现的
// 必须留在原位：并进顶层 system 会让它每轮变化，而上游按 system → messages 的顺序
// 做前缀缓存，整段历史因此全部失效。
//
// 夹在工具调用与其结果之间的提醒要推迟到结果之后，否则 tool_use 与 tool_result
// 不再相邻，会被 Anthropic / Gemini 协议拒绝。
type midTurnSystemTracker struct {
	seenModelOutput bool
	pendingCalls    map[string]struct{}
	deferred        []string
	// emit 把一条已包装好的提醒写成目标协议的 user 内容。
	emit func(text string)
}

// before 在转换一个 input 项之前调用；itemType 为空时按 message 处理。
func (t *midTurnSystemTracker) before(itemType, role, callID string) {
	switch itemType {
	case "", "message":
		switch role {
		case "system", "developer":
			return
		case "assistant":
			t.seenModelOutput = true
		}
		// 新的对话消息说明未配对的调用不会再有结果，提醒不能越过它继续后移。
		t.flush()
	case "reasoning":
		t.seenModelOutput = true
	case "function_call", "custom_tool_call":
		t.seenModelOutput = true
		if t.pendingCalls == nil {
			t.pendingCalls = make(map[string]struct{})
		}
		t.pendingCalls[callID] = struct{}{}
	}
}

// after 在转换完一个 input 项之后调用，工具结果收齐后放出被推迟的提醒。
func (t *midTurnSystemTracker) after(itemType, callID string) {
	switch itemType {
	case "function_call_output", "custom_tool_call_output":
		delete(t.pendingCalls, callID)
		if len(t.pendingCalls) == 0 {
			t.flush()
		}
	}
}

// place 收下对话中途的 system 文本；返回 false 表示仍处于前言，由调用方并入顶层 system。
func (t *midTurnSystemTracker) place(text string) bool {
	if !t.seenModelOutput {
		return false
	}
	if strings.TrimSpace(text) == "" {
		return true
	}
	t.deferred = append(t.deferred, "<system-reminder>\n"+text+"\n</system-reminder>")
	if len(t.pendingCalls) == 0 {
		t.flush()
	}
	return true
}

// flush 按到达顺序写出被推迟的提醒；遍历结束后必须再调用一次。
func (t *midTurnSystemTracker) flush() {
	for _, text := range t.deferred {
		t.emit(text)
	}
	t.deferred = nil
}

package proxy

import "github.com/tidwall/gjson"

// Gemini usage is a cumulative snapshot, not a per-frame delta. Keep
// only counters, and preserve fields omitted by a later usage-only tail.
type geminiNativeUsage struct {
	inputTokens      int
	outputTokens     int
	reasoningTokens  int
	cachedTokens     int
	totalTokens      int
	reported         bool
	cachedReported   bool
	thoughtsReported bool
}

func (u *geminiNativeUsage) observe(body []byte) {
	// The native response adapter has already unwrapped response and restored
	// cpaUsageMetadata to usageMetadata before these bytes reach the handler.
	metadata := gjson.GetBytes(body, "usageMetadata")
	if !metadata.IsObject() {
		return
	}
	metadata.ForEach(func(key, count gjson.Result) bool {
		if count.Type == gjson.Number {
			u.observeCounter(key.String(), int(count.Int()))
		}
		return true
	})
}

func (u *geminiNativeUsage) observeCounter(name string, count int) {
	count = max(0, count)
	switch name {
	case "promptTokenCount":
		u.inputTokens = count
	case "candidatesTokenCount":
		u.outputTokens = count
	case "thoughtsTokenCount":
		u.reasoningTokens, u.thoughtsReported = count, true
	case "cachedContentTokenCount":
		u.cachedTokens, u.cachedReported = count, true
	case "totalTokenCount":
		u.totalTokens = count
	default:
		return
	}
	u.reported = true
}

func (u *geminiNativeUsage) usageInfo() UsageInfo {
	// Match the Responses adapter: input includes cached tokens and output
	// includes thinking. ReasoningTokens is a subset, not an extra billable sum.
	usage := newUsageInfo(u.inputTokens, u.outputTokens+u.reasoningTokens, u.reasoningTokens, min(u.cachedTokens, u.inputTokens))
	usage.TotalTokens = max(usage.TotalTokens, u.totalTokens)
	return *usage
}

func geminiNativeUsageFromBody(body []byte) UsageInfo {
	var usage geminiNativeUsage
	usage.observe(body)
	return usage.usageInfo()
}

func geminiNativeHasContent(body []byte) bool {
	for _, candidate := range gjson.GetBytes(body, "candidates").Array() {
		for _, part := range candidate.Get("content.parts").Array() {
			if part.Get("text").String() != "" ||
				part.Get("functionCall.name").String() != "" ||
				part.Get("inlineData.data").String() != "" ||
				part.Get("executableCode.code").String() != "" ||
				part.Get("codeExecutionResult.output").String() != "" {
				return true
			}
		}
	}
	return false
}

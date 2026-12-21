package proxy

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/codex2api/proxy/internal/jsonbody"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ==================== 输入结构体（OpenAI Chat Completions 格式） ====================

// openAIRequest 表示 OpenAI Chat Completions 请求（仅解析翻译所需字段）
type openAIRequest struct {
	Model               string            `json:"model"`
	Messages            []openAIMessage   `json:"messages"`
	Tools               []json.RawMessage `json:"tools"`
	ResponseFormat      json.RawMessage   `json:"response_format,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort"`
	ServiceTier         string            `json:"service_tier"`
	ServiceTierAlt      string            `json:"serviceTier"` // 兼容驼峰命名
	Temperature         json.RawMessage   `json:"temperature,omitempty"`
	TopP                json.RawMessage   `json:"top_p,omitempty"`
	MaxTokens           json.RawMessage   `json:"max_tokens,omitempty"`
	MaxCompletionTokens json.RawMessage   `json:"max_completion_tokens,omitempty"`
	Stop                json.RawMessage   `json:"stop,omitempty"`
	Seed                json.RawMessage   `json:"seed,omitempty"`
	PresencePenalty     json.RawMessage   `json:"presence_penalty,omitempty"`
	FrequencyPenalty    json.RawMessage   `json:"frequency_penalty,omitempty"`
	ParallelToolCalls   json.RawMessage   `json:"parallel_tool_calls,omitempty"`
	ToolChoice          json.RawMessage   `json:"tool_choice,omitempty"`
}

// openAIMessage 表示一条 OpenAI 消息
type openAIMessage struct {
	Role       string           `json:"role"`
	Content    json.RawMessage  `json:"content"` // string 或 []contentPart
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// openAIToolCall 表示 assistant 消息中的工具调用
type openAIToolCall struct {
	Type      string              `json:"type"`
	ID        string              `json:"id"`
	Custom    *customToolCallData `json:"custom,omitempty"`
	Namespace string              `json:"namespace,omitempty"`
	Function  struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// openAIToolParsed 表示解析后的工具定义
type openAIToolParsed struct {
	Type     string          `json:"type"`
	Function *openAIToolFunc `json:"function,omitempty"`
}

// openAIToolFunc 表示工具的函数描述
type openAIToolFunc struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

// openAIContentPart 表示多部分内容中的一项
type openAIContentPart struct {
	InputAudio *struct {
		Format string `json:"format"`
		Data   string `json:"data"`
	} `json:"input_audio,omitempty"`
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
	File *struct {
		Filename string `json:"filename,omitempty"`
		FileData string `json:"file_data,omitempty"`
		FileID   string `json:"file_id,omitempty"`
	} `json:"file,omitempty"`
}

// ==================== 输出结构体（OpenAI 流式/非流式响应格式） ====================

// openAIStreamChunk 流式响应块
type openAIStreamChunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []streamChoice `json:"choices"`
	Usage   *UsageInfo     `json:"usage,omitempty"`
	// ServiceTier 回传上游实际处理档位（response.service_tier），只在终结块携带。
	ServiceTier string `json:"service_tier,omitempty"`
}

// streamChoice 流式块中的选项
type streamChoice struct {
	Index        int          `json:"index"`
	Delta        *streamDelta `json:"delta,omitempty"`
	FinishReason *string      `json:"finish_reason"`
}

// streamDelta 流式块中的增量内容。
//
// reasoning 字段同时输出两种命名,兼容不同客户端:
//   - reasoning:  OpenAI 官方 o1/GPT-5 风格(Cherry Studio 等默认走这个)
//   - reasoning_content: DeepSeek / OpenRouter / new-api 等克隆站点风格
type streamDelta struct {
	Role             string          `json:"role,omitempty"`
	Content          *string         `json:"content,omitempty"`
	Reasoning        *string         `json:"reasoning,omitempty"`
	ReasoningContent *string         `json:"reasoning_content,omitempty"`
	ToolCalls        []toolCallDelta `json:"tool_calls,omitempty"`
}

// toolCallDelta 工具调用增量
type toolCallDelta struct {
	Index     int                 `json:"index"`
	ID        string              `json:"id,omitempty"`
	Type      string              `json:"type,omitempty"`
	Function  *toolCallFuncDelta  `json:"function,omitempty"`
	Custom    *customToolCallData `json:"custom,omitempty"`
	Namespace string              `json:"namespace,omitempty"`
}

// toolCallFuncDelta 工具函数增量
type toolCallFuncDelta struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments"`
}

// openAICompactResponse 非流式完整响应
type openAICompactResponse struct {
	ID      string          `json:"id"`
	Object  string          `json:"object"`
	Created int64           `json:"created,omitempty"`
	Model   string          `json:"model"`
	Choices []compactChoice `json:"choices"`
	Usage   *UsageInfo      `json:"usage,omitempty"`
	// ServiceTier 回传上游实际处理档位（response.service_tier）。
	ServiceTier string `json:"service_tier,omitempty"`
}

// compactChoice 非流式响应中的选项
type compactChoice struct {
	Index        int            `json:"index"`
	Message      compactMessage `json:"message"`
	FinishReason string         `json:"finish_reason"`
}

// compactMessage 非流式响应中的消息。reasoning / reasoning_content 同时输出兼容多端。
type compactMessage struct {
	Role             string               `json:"role"`
	Content          *string              `json:"content"`
	Reasoning        *string              `json:"reasoning,omitempty"`
	ReasoningContent *string              `json:"reasoning_content,omitempty"`
	ToolCalls        []compactToolCallOut `json:"tool_calls,omitempty"`
}

// compactToolCallOut 非流式响应中的工具调用
type compactToolCallOut struct {
	ID        string              `json:"id"`
	Type      string              `json:"type"`
	Function  *toolCallFuncDelta  `json:"function,omitempty"`
	Custom    *customToolCallData `json:"custom,omitempty"`
	Namespace string              `json:"namespace,omitempty"`
}

// openAIErrorResponse 错误响应
type openAIErrorResponse struct {
	Error struct {
		Message string          `json:"message"`
		Type    string          `json:"type"`
		Details json.RawMessage `json:"details,omitempty"`
	} `json:"error"`
}

// ==================== LRU 请求解析缓存 ====================

const (
	requestCacheSize          = 256
	requestCacheMaxBytes      = 64 << 20
	requestCacheMaxEntryBytes = 1 << 20
	requestCacheTTL           = 10 * time.Minute
)

// maxTools 上游 Codex API 允许的最大工具数量
const maxTools = 128

const (
	codexImageGenerationBridgeMarker = "<codex2api-codex-image-generation>"
	codexImageGenerationBridgeText   = codexImageGenerationBridgeMarker + "\nWhen the user asks for raster image generation or editing, use the OpenAI Responses native `image_generation` tool attached to this request. The local Codex client may not expose an `image_gen` namespace, but that does not mean image generation is unavailable. Do not ask the user to switch to CLI fallback solely because `image_gen` is absent.\n</codex2api-codex-image-generation>"
	jsonObjectFormatInputHint        = "Return a valid JSON object."
)

var responsesImageGenerationOptionFields = []string{
	"size",
	"quality",
	"background",
	"output_format",
	"output_compression",
	"moderation",
	"partial_images",
}

var responsesImageGenerationUnsupportedOptionFields = []string{
	"style",
}

type requestCacheEntry struct {
	key       [32]byte
	req       openAIRequest
	size      int
	expiresAt time.Time
}

type requestCache struct {
	mu            sync.Mutex
	order         *list.List
	items         map[[32]byte]*list.Element
	bytes         int
	maxBytes      int
	maxEntryBytes int
	ttl           time.Duration
}

var globalRequestCache = &requestCache{
	order:         list.New(),
	items:         make(map[[32]byte]*list.Element, requestCacheSize),
	maxBytes:      requestCacheMaxBytes,
	maxEntryBytes: requestCacheMaxEntryBytes,
	ttl:           requestCacheTTL,
}

func firstNonEmptyAnyString(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case []byte:
		return strings.TrimSpace(string(v))
	default:
		return ""
	}
}

func appendResponseTextPart(parts *[]string, raw any) {
	text := firstNonEmptyAnyString(raw)
	if text != "" {
		*parts = append(*parts, text)
	}
}

func extractResponsesPromptText(body map[string]any) string {
	if len(body) == 0 {
		return ""
	}
	if prompt := firstNonEmptyAnyString(body["prompt"]); prompt != "" {
		return prompt
	}
	var parts []string
	extractResponsesInputText(body["input"], &parts)
	return strings.Join(parts, " ")
}

func extractResponsesInputText(raw any, parts *[]string) {
	switch v := raw.(type) {
	case string:
		appendResponseTextPart(parts, v)
	case []map[string]string:
		for _, item := range v {
			appendResponseTextPart(parts, item["content"])
		}
	case []map[string]any:
		for _, item := range v {
			extractResponsesMessageText(item, parts)
		}
	case []any:
		for _, item := range v {
			switch typed := item.(type) {
			case map[string]any:
				extractResponsesMessageText(typed, parts)
			case map[string]string:
				appendResponseTextPart(parts, typed["content"])
			case string:
				appendResponseTextPart(parts, typed)
			}
		}
	}
}

func extractResponsesMessageText(item map[string]any, parts *[]string) {
	if item == nil {
		return
	}
	appendResponseTextPart(parts, item["text"])
	content, ok := item["content"]
	if !ok {
		return
	}
	switch v := content.(type) {
	case string:
		appendResponseTextPart(parts, v)
	case []any:
		for _, rawPart := range v {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			appendResponseTextPart(parts, part["text"])
		}
	case []map[string]any:
		for _, part := range v {
			appendResponseTextPart(parts, part["text"])
		}
	}
}

func hasResponsesImageGenerationTool(body map[string]any) bool {
	rawTools, ok := body["tools"]
	if !ok || rawTools == nil {
		return false
	}
	tools, ok := rawTools.([]any)
	if !ok {
		return false
	}
	for _, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) == "image_generation" {
			return true
		}
	}
	return false
}

// 客户端可能使用 namespace，也可能把同一个工具展平成完整函数名。
func isClientImageTool(tool map[string]any) bool {
	kind, _ := tool["type"].(string)
	name, _ := tool["name"].(string)
	switch strings.TrimSpace(kind) {
	case "namespace":
		return strings.TrimSpace(name) == "image_gen"
	case "function":
		return strings.TrimSpace(name) == "image_gen.imagegen"
	}
	return false
}

// normalizeResponsesImageTools 只遍历工具声明，不改写历史调用和消息内容。
// 返回已有生图工具时，调用方无需再注入 hosted 工具。
func normalizeResponsesImageTools(body map[string]any) bool {
	var client, hosted bool
	isHosted := func(tool map[string]any) bool {
		return firstNonEmptyAnyString(tool["type"]) == "image_generation"
	}
	scan := func(carrier map[string]any) {
		tools, _ := carrier["tools"].([]any)
		for _, raw := range tools {
			tool, _ := raw.(map[string]any)
			client = client || isClientImageTool(tool)
			hosted = hosted || isHosted(tool)
		}
	}
	scan(body)
	input, _ := body["input"].([]any)
	for _, raw := range input {
		item, _ := raw.(map[string]any)
		if firstNonEmptyAnyString(item["type"]) == "additional_tools" {
			scan(item)
		}
	}
	if !client || !hosted {
		return client || hosted
	}

	// 默认保留桌面端的生图链路。显式选择 hosted 时保留它及其参数。
	preferHosted := hasResponsesImageGenerationToolChoice(body)
	strip := func(raw any) bool {
		tool, _ := raw.(map[string]any)
		if preferHosted {
			return isClientImageTool(tool)
		}
		return isHosted(tool)
	}
	filter := func(carrier map[string]any) bool {
		tools, _ := carrier["tools"].([]any)
		kept := slices.DeleteFunc(tools, strip)
		if len(kept) == len(tools) {
			return false
		}
		carrier["tools"] = kept
		return len(kept) == 0
	}
	if filter(body) {
		delete(body, "tools")
	}
	if len(input) > 0 {
		body["input"] = slices.DeleteFunc(input, func(raw any) bool {
			item, _ := raw.(map[string]any)
			return firstNonEmptyAnyString(item["type"]) == "additional_tools" && filter(item)
		})
	}
	if !preferHosted {
		if text, ok := body["instructions"].(string); ok && strings.Contains(text, codexImageGenerationBridgeMarker) {
			body["instructions"] = removeCodexImageGenerationBridgeText(text)
		}
	}
	return true
}

func responsesImageGenerationToolChoice(body map[string]any) string {
	if len(body) == 0 {
		return ""
	}
	switch choice := body["tool_choice"].(type) {
	case string:
		return strings.TrimSpace(choice)
	case map[string]any:
		return strings.TrimSpace(firstNonEmptyAnyString(choice["type"]))
	default:
		return ""
	}
}

func hasResponsesImageGenerationToolChoice(body map[string]any) bool {
	return strings.EqualFold(responsesImageGenerationToolChoice(body), "image_generation")
}

func ensureResponsesImageGenerationTool(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	defaultTool := map[string]any{
		"type":  "image_generation",
		"model": defaultImagesToolModel,
	}
	rawTools, ok := body["tools"]
	if !ok || rawTools == nil {
		body["tools"] = []any{defaultTool}
		return true
	}
	tools, ok := rawTools.([]any)
	if !ok {
		body["tools"] = []any{defaultTool}
		return true
	}
	for _, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) == "image_generation" {
			return false
		}
	}
	if len(tools) >= maxTools {
		truncated := append([]any(nil), tools[:maxTools]...)
		truncated[maxTools-1] = defaultTool
		body["tools"] = truncated
		return true
	}
	body["tools"] = append(tools, defaultTool)
	return true
}

func firstResponsesImageGenerationTool(body map[string]any) map[string]any {
	rawTools, ok := body["tools"]
	if !ok || rawTools == nil {
		return nil
	}
	tools, ok := rawTools.([]any)
	if !ok {
		return nil
	}
	for _, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) == "image_generation" {
			return toolMap
		}
	}
	return nil
}

// takeResponsesReasoningSummaryDelivery 提取并剥离客户端显式传入的
// stream_options.reasoning_summary_delivery（已知选项 sequential_cutoff，
// openai/codex#31306），其余 stream_options 子字段随顶层剥离 (issue #905)。
func takeResponsesReasoningSummaryDelivery(body map[string]any) string {
	options, ok := body["stream_options"].(map[string]any)
	if !ok {
		return ""
	}
	delete(body, "stream_options")
	delivery, _ := options["reasoning_summary_delivery"].(string)
	return delivery
}

func moveTopLevelResponsesImageOptions(body map[string]any) bool {
	toolMap := firstResponsesImageGenerationTool(body)
	if len(body) == 0 || toolMap == nil {
		return false
	}
	modified := false
	for _, key := range responsesImageGenerationOptionFields {
		value, exists := body[key]
		if !exists || !isResponsesImageGenerationOption(key, value) {
			continue
		}
		_, toolHas := toolMap[key]
		if key == "output_format" && strings.TrimSpace(firstNonEmptyAnyString(toolMap["format"])) != "" {
			toolHas = true
		}
		if key == "output_compression" {
			if _, hasAlias := toolMap["compression"]; hasAlias {
				toolHas = true
			}
		}
		if !toolHas {
			toolMap[key] = value
		}
		delete(body, key)
		modified = true
	}
	for _, key := range responsesImageGenerationUnsupportedOptionFields {
		if _, exists := body[key]; exists {
			delete(body, key)
			modified = true
		}
	}
	return modified
}

// codexWebSearchAllowedFields 是 Codex 上游接受的 web_search 配置字段白名单。
// 来源：直连 chatgpt.com/backend-api/codex/responses 的探测（前三个字段），
// 以及官方 Codex 客户端 ToolSpec::WebSearch 实际发送的全部字段：
//   - external_web_access：false=cached（只用缓存/索引结果），true=live；
//     只读沙箱默认发 false，丢掉它会让上游按默认值处理，可能变成实时联网；
//   - indexed_web_access：indexed 模式与 external_web_access:true 一起发送；
//   - search_content_types：模型支持图文搜索时发送。
//
// 任何不在该集合的字段会触发 400 unknown_parameter。值（包括显式 false）原样保留。
var codexWebSearchAllowedFields = map[string]struct{}{
	"search_context_size":  {},
	"user_location":        {},
	"filters":              {},
	"external_web_access":  {},
	"indexed_web_access":   {},
	"search_content_types": {},
}

// normalizeResponsesWebSearchTools 把所有 OpenAI Responses 协议下的 web_search
// 变体（web_search_preview / web_search_preview_2025_03_11 /
// web_search_2025_08_26 等）归一为 Codex 上游唯一接受的 {"type":"web_search"}。
//
// Codex 后端只识别裸 "web_search"，对其他变体一律返回
// 400 {"detail":"Unsupported tool type: ..."}。OpenAI 原生 Responses
// 端点支持这些变体——所以本函数只能在 Codex 上游路径调用。
//
// 归一时保留 Codex 已知接受的配置字段（见 codexWebSearchAllowedFields），
// 其它未知字段一律丢弃，避免触发上游的 unknown_parameter 校验。
func normalizeResponsesWebSearchTools(body map[string]any) bool {
	rawTools, ok := body["tools"]
	if !ok || rawTools == nil {
		return false
	}
	tools, ok := rawTools.([]any)
	if !ok {
		return false
	}
	modified := false
	for i, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		toolType := strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"]))
		if toolType == "" || !strings.HasPrefix(toolType, "web_search") {
			continue
		}
		normalized := normalizeCodexWebSearchTool(toolMap)
		if mapsEqual(toolMap, normalized) {
			continue
		}
		tools[i] = normalized
		modified = true
	}
	if modified {
		body["tools"] = tools
	}
	return modified
}

// normalizeCodexWebSearchTool 返回一个仅包含 {type, <白名单字段>} 的新 map。
// 调用前请确保 toolMap.type 以 "web_search" 开头。
func normalizeCodexWebSearchTool(toolMap map[string]any) map[string]any {
	out := map[string]any{"type": "web_search"}
	for k, v := range toolMap {
		if _, ok := codexWebSearchAllowedFields[k]; ok {
			out[k] = v
		}
	}
	return out
}

func mapsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if !reflect.DeepEqual(va, vb) {
			return false
		}
	}
	return true
}

func normalizeResponsesImageGenerationTools(body map[string]any, promptText string) bool {
	rawTools, ok := body["tools"]
	if !ok || rawTools == nil {
		return false
	}
	tools, ok := rawTools.([]any)
	if !ok {
		return false
	}
	modified := false
	for _, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok || strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) != "image_generation" {
			continue
		}
		rawModel := strings.TrimSpace(firstNonEmptyAnyString(toolMap["model"]))
		toolModel, defaultSize := normalizeImageToolModelForPrompt(rawModel, promptText)
		if rawModel != toolModel {
			toolMap["model"] = toolModel
			modified = true
		}
		sizeValue, hasSize := toolMap["size"]
		sizeString, sizeIsString := sizeValue.(string)
		if defaultSize != "" && (!hasSize || (sizeIsString && strings.TrimSpace(sizeString) == "")) {
			toolMap["size"] = defaultSize
			modified = true
		}
		if _, ok := toolMap["output_format"]; !ok {
			if value := strings.TrimSpace(firstNonEmptyAnyString(toolMap["format"])); value != "" {
				toolMap["output_format"] = value
			} else {
				toolMap["output_format"] = "png"
			}
			modified = true
		}
		if _, ok := toolMap["output_compression"]; !ok {
			if value, exists := toolMap["compression"]; exists && value != nil {
				toolMap["output_compression"] = value
				modified = true
			}
		}
		if _, ok := toolMap["format"]; ok {
			delete(toolMap, "format")
			modified = true
		}
		if _, ok := toolMap["compression"]; ok {
			delete(toolMap, "compression")
			modified = true
		}
		for _, key := range responsesImageGenerationUnsupportedOptionFields {
			if _, ok := toolMap[key]; ok {
				delete(toolMap, key)
				modified = true
			}
		}
	}
	return modified
}

func normalizeResponsesPromptCompat(body map[string]any) bool {
	rawPrompt, hasPrompt := body["prompt"]
	if len(body) == 0 || !hasPrompt {
		return false
	}
	if _, hasInput := body["input"]; !hasInput {
		if prompt := strings.TrimSpace(firstNonEmptyAnyString(rawPrompt)); prompt != "" {
			body["input"] = prompt
		}
	}
	delete(body, "prompt")
	return true
}

func applyResponsesImageGenerationBridgeInstructions(body map[string]any) bool {
	if len(body) == 0 || !hasResponsesImageGenerationTool(body) {
		return false
	}
	existing, _ := body["instructions"].(string)
	if strings.Contains(existing, codexImageGenerationBridgeMarker) {
		return false
	}
	existing = strings.TrimRight(existing, " \t\r\n")
	if strings.TrimSpace(existing) == "" {
		body["instructions"] = codexImageGenerationBridgeText
		return true
	}
	body["instructions"] = existing + "\n\n" + codexImageGenerationBridgeText
	return true
}

// removeCodexImageGenerationBridgeText 移除 instructions 中的生图桥接标记块，
// 是 applyResponsesImageGenerationBridgeInstructions 的逆操作。剥除随注入工具
// 一同追加的桥接文案时使用；标记块不在场则原样返回。
func removeCodexImageGenerationBridgeText(instructions string) string {
	const bridgeEndTag = "</codex2api-codex-image-generation>"
	for {
		start := strings.Index(instructions, codexImageGenerationBridgeMarker)
		if start < 0 {
			return instructions
		}
		rest := instructions[start:]
		end := strings.Index(rest, bridgeEndTag)
		head := strings.TrimRight(instructions[:start], " \t\r\n")
		if end < 0 {
			return head
		}
		tail := strings.TrimLeft(rest[end+len(bridgeEndTag):], " \t\r\n")
		switch {
		case head == "":
			instructions = tail
		case tail == "":
			instructions = head
		default:
			instructions = head + "\n\n" + tail
		}
	}
}

func hasTopLevelResponsesImageOptions(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	for _, key := range responsesImageGenerationOptionFields {
		if value, exists := body[key]; exists && isResponsesImageGenerationOption(key, value) {
			return true
		}
	}
	return false
}

func isResponsesImageGenerationOption(key string, value any) bool {
	if value == nil {
		return false
	}
	if key == "background" {
		// Responses uses a boolean for asynchronous execution; image generation
		// uses a string (auto/opaque/transparent). Never move that boolean into
		// an image tool or use it to infer an image-generation request.
		_, imageBackground := value.(string)
		return imageBackground
	}
	return true
}

func isStructuredResponsesFormatType(formatType string) bool {
	switch strings.ToLower(strings.TrimSpace(formatType)) {
	case "json_schema", "json_object":
		return true
	default:
		return false
	}
}

func hasStructuredResponsesFormat(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	if text, ok := body["text"].(map[string]any); ok {
		if format, ok := text["format"].(map[string]any); ok {
			if isStructuredResponsesFormatType(firstNonEmptyAnyString(format["type"])) {
				return true
			}
		}
	}
	if responseFormat, ok := body["response_format"].(map[string]any); ok {
		return isStructuredResponsesFormatType(firstNonEmptyAnyString(responseFormat["type"]))
	}
	return false
}

// responsesModelRejectsHostedImageTool 判断模型是否不支持 hosted image_generation
// 工具。gpt-5.3-codex-spark 是 ChatGPT 账号下的纯文本 Codex 模型，上游会直接拒绝
// 带 hosted 图片工具的请求（issue #230）。
func responsesModelRejectsHostedImageTool(body map[string]any) bool {
	model := strings.TrimSpace(firstNonEmptyAnyString(body["model"]))
	return strings.EqualFold(model, proOnlySparkModel)
}

func shouldAutoInjectResponsesImageGenerationTool(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	// A client video request uses the declared tool set exclusively. Never
	// inject a hosted image tool or image-generation instructions into it.
	if tools, ok := body["tools"].([]any); ok && len(tools) == 1 {
		if t, ok := tools[0].(map[string]any); ok && t["type"] == "video_read" {
			return false
		}
	}
	// 不为拒绝 hosted 图片工具的模型自动注入默认图片工具及桥接 instructions；
	// 调用方已经检查过现有的图片工具声明。
	if responsesModelRejectsHostedImageTool(body) {
		return false
	}
	if hasResponsesImageGenerationToolChoice(body) {
		return true
	}
	if hasTopLevelResponsesImageOptions(body) {
		return true
	}
	// An implicit image tool must not evict an explicitly supplied tool at capacity.
	if tools, ok := body["tools"].([]any); ok && len(tools) >= maxTools {
		return false
	}
	return !hasStructuredResponsesFormat(body)
}

func shouldInjectOpenAIResponsesImageGenerationTool(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	if hasResponsesImageGenerationToolChoice(body) {
		return true
	}
	if hasTopLevelResponsesImageOptions(body) {
		return true
	}
	return isImageOnlyModel(strings.TrimSpace(firstNonEmptyAnyString(body["model"])))
}

func normalizeResponsesImageOnlyModel(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	imageModel := strings.TrimSpace(firstNonEmptyAnyString(body["model"]))
	if !isImageOnlyModel(imageModel) {
		return false
	}

	modified := false
	tools, _ := body["tools"].([]any)
	imageToolIndex := -1
	for i, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) == "image_generation" {
			imageToolIndex = i
			break
		}
	}
	if imageToolIndex < 0 {
		tools = append(tools, map[string]any{
			"type":  "image_generation",
			"model": imageModel,
		})
		imageToolIndex = len(tools) - 1
		body["tools"] = tools
		modified = true
	}

	if toolMap, ok := tools[imageToolIndex].(map[string]any); ok {
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["model"])) == "" {
			toolMap["model"] = imageModel
			modified = true
		}
	}

	if _, ok := body["tool_choice"]; !ok {
		body["tool_choice"] = map[string]any{"type": "image_generation"}
		modified = true
	}
	mainModel := imagesMainModel()
	if imageModel != mainModel {
		modified = true
	}
	body["model"] = mainModel
	return modified
}

// normalizeResponsesCompactionItems converts {"type":"compaction","summary":"..."}
// items in body["input"] into developer-role messages so the upstream Codex
// /responses endpoint accepts them. Items with empty or missing summary text
// are dropped. Codex CLI compresses prior turns into compaction items expecting
// them to be forwarded as conversation context; the upstream rejects the type
// with "Invalid input type 'compaction' at index N", so we translate in place.
//
// Opaque Compact v2 items are left untouched so they remain source-affine.
// Known reversible emulated envelopes are decoded into the same developer
// summary representation as plaintext compaction items.
func normalizeResponsesCompactionItems(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	out := make([]any, 0, len(inputItems))
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		itemType := firstNonEmptyAnyString(itemMap["type"])
		if !isResponsesCompactionItemType(itemType) {
			out = append(out, raw)
			continue
		}

		if encryptedContent := firstNonEmptyAnyString(itemMap["encrypted_content"]); encryptedContent != "" {
			rawEncryptedContent, _ := itemMap["encrypted_content"].(string)
			if summaryText, portable := decodePortableCompactionSummary(rawEncryptedContent); portable {
				out = append(out, responsesCompactionDeveloperMessage(summaryText))
				modified = true
				continue
			}
			// Unknown encrypted state must be forwarded verbatim.
			out = append(out, raw)
			continue
		}
		if itemType != "compaction" {
			out = append(out, raw)
			continue
		}

		summaryText := compactionSummaryText(itemMap["summary"])
		if summaryText == "" {
			summaryText = compactionSummaryText(itemMap["text"])
		}
		if summaryText == "" {
			modified = true
			continue
		}

		out = append(out, responsesCompactionDeveloperMessage(summaryText))
		modified = true
	}

	if modified {
		body["input"] = out
	}
	return modified
}

// normalizeResponsesSystemRoleMessages 把 input[] 中 role=system 的消息项改写为
// developer 角色。上游 Codex /responses 不接受 system 角色（报 "System messages
// are not allowed"），而 chat 与 Anthropic 两条翻译链路均已把 system 落到
// developer（buildInput / buildCodexInput）；原生 Responses 直通路径在此补齐
// 同样的语义（issue #409）。内容保持原样，content part 类型交由后续
// normalizeResponsesContentPartTypes 按角色归一。
func normalizeResponsesSystemRoleMessages(body map[string]any) bool {
	if len(body) == 0 {
		return false
	}
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if !isResponsesMessageInputItem(itemMap) {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(itemMap["role"])) != "system" {
			continue
		}
		itemMap["role"] = "developer"
		modified = true
	}
	return modified
}

// normalizeResponsesToolCallArgumentTypes 修正 input[] 中工具调用项 arguments 的
// JSON 类型。上游对不同 item 类型的要求不对称：function_call.arguments 必须是
// string（JSON 编码），tool_search_call.arguments 必须是 object。客户端与缓存
// 回放通常把上一轮输出项原样回灌，类型不符会被上游 400 拒绝：
// "Invalid type for 'input[N].arguments': expected an object, but got a string
// instead."（issue #330）。
func normalizeResponsesToolCallArgumentTypes(body map[string]any) bool {
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		args, hasArgs := item["arguments"]
		if !hasArgs {
			continue
		}
		switch firstNonEmptyAnyString(item["type"]) {
		case "function_call":
			if _, isString := args.(string); isString {
				continue
			}
			if encoded, err := json.Marshal(args); err == nil {
				item["arguments"] = string(encoded)
				modified = true
			}
		case "tool_search_call":
			s, isString := args.(string)
			if !isString {
				continue
			}
			var obj map[string]any
			if strings.TrimSpace(s) == "" {
				obj = map[string]any{}
			} else if err := json.Unmarshal([]byte(s), &obj); err != nil || obj == nil {
				continue
			}
			item["arguments"] = obj
			modified = true
		}
	}
	return modified
}

// normalizeOrdinaryFunctionCallArguments validates the JSON string required by
// an ordinary Responses function_call. Empty arguments are a widely emitted
// shorthand for an empty object; all other malformed values are rejected so a
// truncated call cannot be persisted and replayed into later turns.
func normalizeOrdinaryFunctionCallArguments(arguments string) (string, bool) {
	if strings.TrimSpace(arguments) == "" {
		return "{}", true
	}
	if !json.Valid([]byte(arguments)) {
		return "", false
	}
	return arguments, true
}

// sanitizeMalformedResponsesFunctionCalls removes malformed ordinary
// function_call history and its matching function_call_output. Provider-native
// and custom tool items deliberately remain untouched: their arguments/input
// may be free-form text or another provider-specific shape rather than JSON.
func sanitizeMalformedResponsesFunctionCalls(body map[string]any) bool {
	inputItems, ok := body["input"].([]any)
	if !ok || len(inputItems) == 0 {
		return false
	}

	invalidCallIDs := make(map[string]struct{})
	validCallIDs := make(map[string]struct{})
	invalidEmptyCalls := 0
	modified := false
	withoutInvalidCalls := make([]any, 0, len(inputItems))

	for _, raw := range inputItems {
		item, ok := raw.(map[string]any)
		if !ok || strings.TrimSpace(firstNonEmptyAnyString(item["type"])) != "function_call" {
			withoutInvalidCalls = append(withoutInvalidCalls, raw)
			continue
		}

		arguments, isString := item["arguments"].(string)
		if !isString {
			// normalizeResponsesToolCallArgumentTypes runs immediately before this
			// sanitizer. If marshaling failed there, fail closed here.
			callID := strings.TrimSpace(firstNonEmptyAnyString(item["call_id"]))
			if callID == "" {
				invalidEmptyCalls++
			} else {
				invalidCallIDs[callID] = struct{}{}
			}
			modified = true
			continue
		}
		normalized, valid := normalizeOrdinaryFunctionCallArguments(arguments)
		callID := strings.TrimSpace(firstNonEmptyAnyString(item["call_id"]))
		if !valid {
			if callID == "" {
				invalidEmptyCalls++
			} else {
				invalidCallIDs[callID] = struct{}{}
			}
			modified = true
			continue
		}
		if normalized != arguments {
			item["arguments"] = normalized
			modified = true
		}
		if callID != "" {
			validCallIDs[callID] = struct{}{}
		}
		withoutInvalidCalls = append(withoutInvalidCalls, raw)
	}

	for callID := range validCallIDs {
		delete(invalidCallIDs, callID)
	}
	if len(invalidCallIDs) == 0 && invalidEmptyCalls == 0 {
		if modified {
			body["input"] = withoutInvalidCalls
		}
		return modified
	}

	filtered := make([]any, 0, len(withoutInvalidCalls))
	for _, raw := range withoutInvalidCalls {
		item, ok := raw.(map[string]any)
		if !ok || strings.TrimSpace(firstNonEmptyAnyString(item["type"])) != "function_call_output" {
			filtered = append(filtered, raw)
			continue
		}
		callID := strings.TrimSpace(firstNonEmptyAnyString(item["call_id"]))
		if callID == "" && invalidEmptyCalls > 0 {
			invalidEmptyCalls--
			modified = true
			continue
		}
		if _, invalid := invalidCallIDs[callID]; invalid {
			modified = true
			continue
		}
		filtered = append(filtered, raw)
	}
	body["input"] = filtered
	return modified
}

// repairResponsesToolCallPairing 修复 input[] 中工具调用项与输出项的 call_id 配对。
// 部分客户端（如 VSCode Copilot 的 Responses 直连）在长会话做上下文裁剪/摘要时，
// 会丢掉配对中的一半：只剩 *_call_output 时上游 400 "No tool call found for
// function call output with call_id ..."（issue #414），只剩 *_call 时上游 400
// "No tool output found for function call ..."。修复策略：
//   - 孤儿 *_call_output（含缺 call_id 的）：改写为 user message 保留输出文本，
//     避免直接丢弃造成上下文缺失；
//   - 孤儿 function_call / custom_tool_call：紧随其后补一条占位 output；
//     其余 *_call 类型形态不明，原样保留不做合成。
func repairResponsesToolCallPairing(body map[string]any) bool {
	inputItems, ok := body["input"].([]any)
	if !ok || len(inputItems) == 0 {
		return false
	}

	callIDs := make(map[string]bool)
	outputIDs := make(map[string]bool)
	for _, raw := range inputItems {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		callID := strings.TrimSpace(firstNonEmptyAnyString(item["call_id"]))
		if callID == "" {
			continue
		}
		typ := strings.TrimSpace(firstNonEmptyAnyString(item["type"]))
		switch {
		case isCodexToolCallContextType(typ):
			callIDs[callID] = true
		case isCodexToolCallOutputType(typ):
			outputIDs[callID] = true
		}
	}

	orphanOutputs, orphanCalls := 0, 0
	out := make([]any, 0, len(inputItems))
	for _, raw := range inputItems {
		item, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		typ := strings.TrimSpace(firstNonEmptyAnyString(item["type"]))
		callID := strings.TrimSpace(firstNonEmptyAnyString(item["call_id"]))
		switch {
		case isCodexToolCallOutputType(typ):
			if callID != "" && callIDs[callID] {
				out = append(out, raw)
				continue
			}
			out = append(out, orphanToolOutputAsMessage(callID, item["output"]))
			orphanOutputs++
		case isCodexToolCallContextType(typ):
			out = append(out, raw)
			if callID == "" || outputIDs[callID] {
				continue
			}
			outputType := codexToolCallOutputTypeForCall(typ)
			if outputType == "" {
				continue
			}
			out = append(out, map[string]any{
				"type":    outputType,
				"call_id": callID,
				"output":  "[tool output was not recorded]",
			})
			// 标记已补齐，同 call_id 重复出现时不再重复合成
			outputIDs[callID] = true
			orphanCalls++
		default:
			out = append(out, raw)
		}
	}

	if orphanOutputs == 0 && orphanCalls == 0 {
		return false
	}
	body["input"] = out
	log.Printf("已修复 input 工具调用配对: 孤儿输出转消息 %d 条, 孤儿调用补占位输出 %d 条", orphanOutputs, orphanCalls)
	return true
}

// orphanToolOutputAsMessage 把无法配对的工具输出项改写为 user message，
// 保留输出文本供模型继续参考。
func orphanToolOutputAsMessage(callID string, output any) map[string]any {
	label := "[Tool output from an earlier turn]"
	if callID != "" {
		label = "[Tool output from an earlier turn, call_id " + callID + "]"
	}
	return map[string]any{
		"type": "message",
		"role": "user",
		"content": []any{
			map[string]any{
				"type": "input_text",
				"text": label + "\n" + flattenToolOutputText(output),
			},
		},
	}
}

// flattenToolOutputText 把 *_call_output 的 output 字段拍平成纯文本。
// output 可能是 string，也可能是 [{type:"output_text",text:"..."}] 形式的内容数组。
func flattenToolOutputText(output any) string {
	switch v := output.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, raw := range v {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text := firstNonEmptyAnyString(part["text"]); text != "" {
				if sb.Len() > 0 {
					sb.WriteString("\n")
				}
				sb.WriteString(text)
			}
		}
		if sb.Len() > 0 {
			return sb.String()
		}
	}
	if encoded, err := json.Marshal(output); err == nil {
		return string(encoded)
	}
	return ""
}

// codexToolCallOutputTypeForCall 返回可安全合成占位输出的调用项对应的输出项类型。
func codexToolCallOutputTypeForCall(callType string) string {
	switch callType {
	case "function_call":
		return "function_call_output"
	case "custom_tool_call":
		return "custom_tool_call_output"
	default:
		return ""
	}
}

func normalizeResponsesInputMessageContent(body map[string]any) bool {
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok || !isResponsesMessageInputItem(itemMap) {
			continue
		}
		if content, exists := itemMap["content"]; !exists || content == nil {
			itemMap["content"] = ""
			modified = true
		}
	}
	return modified
}

func isResponsesMessageInputItem(item map[string]any) bool {
	itemType := strings.TrimSpace(firstNonEmptyAnyString(item["type"]))
	if itemType == "message" {
		return true
	}
	if itemType != "" {
		return false
	}

	switch strings.TrimSpace(firstNonEmptyAnyString(item["role"])) {
	case "user", "assistant", "developer", "system":
		return true
	default:
		return false
	}
}

// Tool declarations and references can span turns. Preserve only Codex's
// typed tool IDs until the actual upstream transport is selected.
func codexAdditionalToolsID(kind, id string) bool {
	if (kind != "additional_tools" && kind != "item_reference") || !strings.HasPrefix(id, "at_") || (len(id) != 39 && len(id) != 35) {
		return false
	}
	return uuid.Validate(id[3:]) == nil
}

func compactHTTPToolIDs(body []byte) []byte {
	if !bytes.Contains(body, []byte("at_")) || PreserveCodexOfficialRequestFields(body) {
		return body
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body
	}
	var items []json.RawMessage
	for i, item := range input.Array() {
		id := item.Get("id").String()
		if len(id) != 39 || !codexAdditionalToolsID(item.Get("type").String(), id) {
			continue
		}
		if items == nil {
			if err := json.Unmarshal([]byte(input.Raw), &items); err != nil {
				return body
			}
		}
		updated, err := sjson.SetBytes(items[i], "id", strings.ReplaceAll(id, "-", ""))
		if err != nil {
			return body
		}
		items[i] = updated
	}
	if items != nil {
		if out, err := sjson.SetBytes(body, "input", items); err == nil {
			return out
		}
	}
	return body
}

func normalizeResponsesInputItemIDs(body map[string]any) bool {
	if preserveCodexOfficialInputFields(body) {
		return false
	}
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if id, exists := itemMap["id"]; exists {
			kind, _ := itemMap["type"].(string)
			value, _ := id.(string)
			if codexAdditionalToolsID(kind, value) {
				continue
			}
			delete(itemMap, "id")
			modified = true
		}
	}
	return modified
}

// responsesInputInternalMetadataField 是 Codex CLI 在自定义 provider 名为 "OpenAI"
// 时附在 input 项顶层的内部元数据，ChatGPT 后端不接受该字段直接 400。
const responsesInputInternalMetadataField = "internal_chat_message_metadata_passthrough"

// stripResponsesInputInternalMetadata 只删 input[] 顶层项上的内部元数据字段，
// 不碰 content/arguments 里恰好同名的用户内容。
func stripResponsesInputInternalMetadata(body map[string]any) bool {
	if preserveCodexOfficialInputFields(body) {
		return false
	}
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if _, exists := itemMap[responsesInputInternalMetadataField]; exists {
			delete(itemMap, responsesInputInternalMetadataField)
			modified = true
		}
	}
	return modified
}

// responsesPromptCacheBreakpointField 是公开 Responses API 的显式缓存断点提示，
// ChatGPT 后端对所有模型都回 400，缓存只由 prompt_cache_key 决定。
const responsesPromptCacheBreakpointField = "prompt_cache_breakpoint"

// stripResponsesPromptCacheBreakpoints 删除 input[] 项及其 content/output 分片上的
// 缓存断点。只看这几层的字段名，不碰文本或工具参数里恰好同名的用户内容；顶层字段
// 由不支持字段列表统一删除。中转账号不经过此处，断点会原样保留。
func stripResponsesPromptCacheBreakpoints(body map[string]any) {
	inputItems, _ := body["input"].([]any)
	for _, raw := range inputItems {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		delete(item, responsesPromptCacheBreakpointField)
		for _, field := range []string{"content", "output"} {
			parts, _ := item[field].([]any)
			for _, rawPart := range parts {
				if part, ok := rawPart.(map[string]any); ok {
					delete(part, responsesPromptCacheBreakpointField)
				}
			}
		}
	}
}

func normalizeResponsesContentPartTypes(body map[string]any) bool {
	inputItems, ok := body["input"].([]any)
	if !ok {
		return false
	}

	modified := false
	for _, raw := range inputItems {
		itemMap, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.TrimSpace(firstNonEmptyAnyString(itemMap["role"]))
		if normalizeResponsesContentItemType(itemMap, role) {
			modified = true
		}
		contentItems, ok := itemMap["content"].([]any)
		if !ok {
			continue
		}
		for _, rawContent := range contentItems {
			contentMap, ok := rawContent.(map[string]any)
			if !ok {
				continue
			}
			if normalizeResponsesContentItemType(contentMap, role) {
				modified = true
			}
		}
	}
	return modified
}

func normalizeResponsesContentItemType(item map[string]any, role string) bool {
	itemType := strings.TrimSpace(firstNonEmptyAnyString(item["type"]))
	modified := false

	switch itemType {
	case "file":
		item["type"] = "input_file"
		itemType = "input_file"
		modified = true
	case "image", "image_url":
		item["type"] = "input_image"
		itemType = "input_image"
		modified = true
	case "text":
		if strings.TrimSpace(role) == "assistant" {
			item["type"] = "output_text"
		} else {
			item["type"] = "input_text"
		}
		itemType = firstNonEmptyAnyString(item["type"])
		modified = true
	case "input_text":
		if strings.TrimSpace(role) == "assistant" {
			item["type"] = "output_text"
			itemType = "output_text"
			modified = true
		}
	case "output_text":
		if strings.TrimSpace(role) != "assistant" {
			item["type"] = "input_text"
			itemType = "input_text"
			modified = true
		}
	}

	if itemType == "input_file" {
		if normalizeResponsesInputFileFields(item) {
			modified = true
		}
	}
	if itemType == "input_image" || itemType == "computer_screenshot" {
		if normalizeResponsesImageURLField(item) {
			modified = true
		}
	}
	return modified
}

func isInvalidEncryptedContentError(statusCode int, body []byte) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	if isMissingEncryptedContentError(body) {
		return true
	}
	for _, path := range []string{"error.code", "detail.code", "code"} {
		if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, path).String()), "invalid_encrypted_content") {
			return true
		}
	}
	msgParts := []string{
		gjson.GetBytes(body, "error.message").String(),
		gjson.GetBytes(body, "detail").String(),
		string(body),
	}
	for _, msg := range msgParts {
		msg = strings.ToLower(msg)
		if strings.Contains(msg, "invalid_encrypted_content") {
			return true
		}
		if strings.Contains(msg, "encrypted content") &&
			(strings.Contains(msg, "could not be verified") || strings.Contains(msg, "could not be decrypted")) {
			return true
		}
	}
	return false
}

func isMissingEncryptedContentError(body []byte) bool {
	code := strings.TrimSpace(gjson.GetBytes(body, "error.code").String())
	param := strings.TrimSpace(gjson.GetBytes(body, "error.param").String())
	if !strings.EqualFold(code, "missing_required_parameter") || !strings.HasSuffix(param, ".encrypted_content") {
		return false
	}
	msg := strings.ToLower(gjson.GetBytes(body, "error.message").String())
	return strings.Contains(msg, "encrypted_content")
}

func stripInvalidEncryptedContentFromResponsesBody(body []byte) ([]byte, bool) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return body, false
	}
	input, ok := root["input"]
	if !ok {
		return body, false
	}
	strippedInput, changed, keep := stripInvalidEncryptedContentValue(input, false)
	if !changed {
		return body, false
	}
	if keep {
		root["input"] = strippedInput
	} else {
		delete(root, "input")
	}
	stripped, err := json.Marshal(root)
	if err != nil {
		return body, false
	}
	return stripped, true
}

// isEncryptedCompactionItemType 报告该 input 项类型是否属于「密文即必填」的压缩项。
// 与 gjsonResultIsCompactionHistory 同口径，另含响应侧回灌的 compaction_summary。
func isEncryptedCompactionItemType(itemType string) bool {
	switch strings.ToLower(strings.TrimSpace(itemType)) {
	case "compaction", "context_compaction", "compaction_summary":
		return true
	default:
		return false
	}
}

func stripInvalidEncryptedContentValue(value any, arrayItem bool) (any, bool, bool) {
	switch v := value.(type) {
	case []any:
		changed := false
		out := make([]any, 0, len(v))
		for _, item := range v {
			stripped, itemChanged, keep := stripInvalidEncryptedContentValue(item, true)
			if itemChanged {
				changed = true
			}
			if !keep {
				changed = true
				continue
			}
			out = append(out, stripped)
		}
		return out, changed, true
	case map[string]any:
		changed := false
		itemType := strings.TrimSpace(firstNonEmptyAnyString(v["type"]))
		_, hasEncrypted := v["encrypted_content"]
		switch {
		case itemType == "reasoning":
			if arrayItem {
				return nil, true, false
			}
			if hasEncrypted {
				delete(v, "encrypted_content")
			}
			if len(v) == 1 {
				return nil, true, false
			}
			changed = true
		case hasEncrypted && isEncryptedCompactionItemType(itemType):
			// 压缩项的 encrypted_content 是必填字段：只摘掉字段会留下
			// {"type":"compaction"} 空壳继续上行，上游转而以
			// missing_required_parameter 再拒一次，而单次重试闸此时已经用掉。
			// 带密文时整项丢弃，与上面的 reasoning 分支对称；不带密文的压缩项
			// 本就没有账号绑定，原样保留。
			return nil, true, false
		case hasEncrypted:
			delete(v, "encrypted_content")
			changed = true
		}
		for key, child := range v {
			stripped, childChanged, keep := stripInvalidEncryptedContentValue(child, false)
			if childChanged {
				changed = true
			}
			if keep {
				v[key] = stripped
			} else {
				delete(v, key)
			}
		}
		return v, changed, true
	default:
		return value, false, true
	}
}

func responsesInputRaw(body []byte) string {
	input := gjson.GetBytes(body, "input")
	if !input.Exists() {
		return ""
	}
	return input.Raw
}

func dropBareReasoningInputItems(body map[string]any) bool {
	input, ok := body["input"]
	if !ok {
		return false
	}
	cleaned, changed, keep := dropBareReasoningInputValue(input)
	if !changed {
		return false
	}
	if keep {
		body["input"] = cleaned
	} else {
		delete(body, "input")
	}
	return true
}

// codexEncryptedContentPrefix 是 Codex 上游 reasoning.encrypted_content 的
// Fernet 令牌前缀：版本字节 0x80 使 base64 编码恒以 "gAAAA" 开头。其他渠道
// （如 Grok）的密文是裸 base64，不含此前缀，可据此区分血统。
const codexEncryptedContentPrefix = "gAAAA"

func dropBareReasoningInputValue(value any) (any, bool, bool) {
	switch v := value.(type) {
	case []any:
		changed := false
		out := make([]any, 0, len(v))
		for _, item := range v {
			cleaned, itemChanged, keep := dropBareReasoningInputValue(item)
			if itemChanged {
				changed = true
			}
			if !keep {
				changed = true
				continue
			}
			out = append(out, cleaned)
		}
		return out, changed, true
	case map[string]any:
		if strings.TrimSpace(firstNonEmptyAnyString(v["type"])) == "reasoning" {
			// 无密文、或外渠道血统密文（非 Fernet 前缀）的 reasoning 项整项
			// 丢弃：Codex 上游要求 reasoning 必带自家可解的 encrypted_content，
			// 缺失报 missing_required_parameter，外来密文报
			// invalid_encrypted_content（issue #565）。
			ec := firstNonEmptyAnyString(v["encrypted_content"])
			if ec == "" || !strings.HasPrefix(ec, codexEncryptedContentPrefix) {
				return nil, true, false
			}
			// Codex reasoning schema 不认 status 字段（400 unknown_parameter），
			// 自家输出也从不携带；跨渠道会话中客户端可能裸回灌带 status 的
			// 外渠道 reasoning 输出（issue #565）。
			changed := false
			// Responses accepts encrypted reasoning and summary; display-only
			// content is not accepted when replayed as input.
			for _, field := range []string{"status", "content"} {
				if _, has := v[field]; has {
					delete(v, field)
					changed = true
				}
			}
			return v, changed, true
		}
		return v, false, true
	default:
		return value, false, true
	}
}

func normalizeResponsesInputFileFields(item map[string]any) bool {
	rawFile, hasFile := item["file"]
	if !hasFile {
		return false
	}

	if fileMap, ok := rawFile.(map[string]any); ok {
		for _, key := range []string{"file_id", "file_data", "file_url", "filename"} {
			if _, exists := item[key]; exists {
				continue
			}
			if value, exists := fileMap[key]; exists && value != nil {
				item[key] = value
			}
		}
	} else if fileID := strings.TrimSpace(firstNonEmptyAnyString(rawFile)); fileID != "" {
		if _, exists := item["file_id"]; !exists {
			item["file_id"] = fileID
		}
	}
	delete(item, "file")
	return true
}

func normalizeResponsesImageURLField(item map[string]any) bool {
	rawImageURL, ok := item["image_url"]
	if !ok {
		return false
	}
	imageURLMap, ok := rawImageURL.(map[string]any)
	if !ok {
		return false
	}
	if url := strings.TrimSpace(firstNonEmptyAnyString(imageURLMap["url"])); url != "" {
		item["image_url"] = url
		return true
	}
	return false
}

// compactionSummaryText extracts a usable summary string from a compaction
// item's summary field. Strings pass through trimmed; non-string values are
// JSON-serialized so the model still receives the original payload as text.
func compactionSummaryText(raw any) string {
	if raw == nil {
		return ""
	}
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s)
	}
	if b, err := json.Marshal(raw); err == nil {
		return strings.TrimSpace(string(b))
	}
	return ""
}

func truncateToolsPreservingImageGeneration(tools []any) []any {
	if len(tools) <= maxTools {
		return tools
	}
	imageIndex := -1
	for i, rawTool := range tools {
		toolMap, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(toolMap["type"])) == "image_generation" {
			imageIndex = i
			break
		}
	}
	if imageIndex < 0 || imageIndex < maxTools {
		return tools[:maxTools]
	}
	truncated := append([]any(nil), tools[:maxTools]...)
	truncated[maxTools-1] = tools[imageIndex]
	return truncated
}

func (c *requestCache) ttlValue() time.Duration {
	if c.ttl > 0 {
		return c.ttl
	}
	return requestCacheTTL
}

func (c *requestCache) maxBytesValue() int {
	if c.maxBytes > 0 {
		return c.maxBytes
	}
	return requestCacheMaxBytes
}

func (c *requestCache) maxEntryBytesValue() int {
	if c.maxEntryBytes > 0 {
		return c.maxEntryBytes
	}
	return requestCacheMaxEntryBytes
}

func (c *requestCache) removeElementLocked(elem *list.Element) {
	entry := elem.Value.(*requestCacheEntry)
	c.order.Remove(elem)
	delete(c.items, entry.key)
	c.bytes -= entry.size
	if c.bytes < 0 {
		c.bytes = 0
	}
}

func (c *requestCache) pruneExpiredLocked(now time.Time) {
	for _, elem := range c.items {
		entry := elem.Value.(*requestCacheEntry)
		if !entry.expiresAt.IsZero() && now.After(entry.expiresAt) {
			c.removeElementLocked(elem)
		}
	}
}

func (c *requestCache) get(key [32]byte) (openAIRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return openAIRequest{}, false
	}
	entry := elem.Value.(*requestCacheEntry)
	if !entry.expiresAt.IsZero() && time.Now().After(entry.expiresAt) {
		c.removeElementLocked(elem)
		return openAIRequest{}, false
	}
	c.order.MoveToFront(elem)
	return entry.req, true
}

func (c *requestCache) put(key [32]byte, req openAIRequest, size int) {
	if size <= 0 || size > c.maxEntryBytesValue() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.pruneExpiredLocked(now)
	expiresAt := now.Add(c.ttlValue())
	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*requestCacheEntry)
		c.bytes -= entry.size
		entry.req = req
		entry.size = size
		entry.expiresAt = expiresAt
		c.bytes += size
		c.order.MoveToFront(elem)
	} else {
		elem := c.order.PushFront(&requestCacheEntry{key: key, req: req, size: size, expiresAt: expiresAt})
		c.items[key] = elem
		c.bytes += size
	}
	for c.order.Len() > requestCacheSize || c.bytes > c.maxBytesValue() {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		c.removeElementLocked(tail)
	}
}

// 解析后常驻堆的开销估算：除原始 JSON 外，还需计入切片本身。
// 20000 条短消息的 JSON 只有约 60KB，但 []openAIMessage 的后备数组就占 ~1.5MB。
const (
	parsedRequestSizeCeiling = requestCacheMaxEntryBytes + 1
	parsedMessageOverhead    = 128 // openAIMessage 结构体 + 切片增长余量
	parsedToolCallOverhead   = 128 // openAIToolCall 结构体 + 切片增长余量
	parsedRawJSONOverhead    = 32  // json.RawMessage 头部
)

func estimateParsedRequestSize(rawJSON []byte, req *openAIRequest) int {
	size := int64(len(rawJSON)) * 3
	size += int64(cap(req.Messages)) * parsedMessageOverhead
	for i := range req.Messages {
		size += int64(cap(req.Messages[i].ToolCalls)) * parsedToolCallOverhead
	}
	size += int64(cap(req.Tools)) * parsedRawJSONOverhead
	if size > parsedRequestSizeCeiling {
		return parsedRequestSizeCeiling
	}
	return int(size)
}

// cachedOrParse 从缓存获取或解析请求，返回结构体（Unmarshal 至多一次）
func cachedOrParse(rawJSON []byte) openAIRequest {
	if len(rawJSON) == 0 {
		return openAIRequest{}
	}
	key := sha256.Sum256(rawJSON)
	if req, ok := globalRequestCache.get(key); ok {
		return req
	}
	var req openAIRequest
	_ = json.Unmarshal(rawJSON, &req)
	// The parsed request retains more than the raw JSON (message slices,
	// RawMessage copies, tool structs). Charge a conservative multiplier plus
	// per-slice overhead so the byte budget bounds retained heap, not just wire
	// bytes.
	globalRequestCache.put(key, req, estimateParsedRequestSize(rawJSON, &req))
	return req
}

// ==================== 请求翻译: OpenAI Chat Completions → Codex Responses ====================

// TranslateRequest 将 OpenAI Chat Completions 请求转换为 Codex Responses 格式
// 采用 Unmarshal→构造 map→Marshal 模式，只做一次 JSON 序列化
func TranslateRequest(rawJSON []byte) ([]byte, error) {
	parsed := cachedOrParse(rawJSON)
	req := sanitizeChatCompletionToolHistory(parsed)
	if err := validateChatCompletionFunctionNames(req); err != nil {
		return nil, err
	}
	out, err := buildChatResponsesRequest(req)
	if err != nil {
		return nil, err
	}
	if access := gjson.GetBytes(rawJSON, "access_programs"); access.Exists() {
		out["access_programs"] = json.RawMessage(access.Raw)
	}
	// 工具名净化映射从净化历史前的解析结果推导，与响应侧 ChatToolNameRestoreMap
	// 使用同一份输入，保证去重后缀两边一致。
	applyCodexToolNameMap(out, buildCodexToolNameMap(collectChatToolNames(parsed)))
	return json.Marshal(out)
}

// TranslateChatToResponsesForGrok converts a Chat Completions request into a
// canonical Responses request for Grok routing. Unlike TranslateRequest, which
// remains Codex-safe, this entry point retains request controls that a real
// Responses backend can express (sampling, output limit, stop, penalties and
// tool selection). Keeping the two entry points separate prevents those fields
// from reaching the Codex backend, where they are unsupported.
func TranslateChatToResponsesForGrok(rawJSON []byte) ([]byte, error) {
	req := sanitizeChatCompletionToolHistory(cachedOrParse(rawJSON))
	if err := validateChatCompletionFunctionNames(req); err != nil {
		return nil, err
	}
	out, err := buildChatResponsesRequest(req)
	if err != nil {
		return nil, err
	}
	// Rebuild tools and structured output without Codex-only schema cleanup.
	if len(req.Tools) > 0 {
		if tools := convertChatToolsToResponsesForGrok(req.Tools); len(tools) > 0 {
			out["tools"] = tools
		}
	}
	if format := chatResponseFormatToResponses(req.ResponseFormat); format != nil {
		out["text"] = map[string]any{"format": format}
	}
	if err := copyChatResponsesControls(out, req); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// sanitizeChatCompletionToolHistory removes truncated ordinary function calls
// together with their matching tool outputs before converting historical Chat
// messages to Responses input. Empty arguments are the common provider shorthand
// for an empty object and are normalized to {}. Custom/provider tool shapes are
// left untouched because their input is not required to be JSON.
func sanitizeChatCompletionToolHistory(req openAIRequest) openAIRequest {
	if len(req.Messages) == 0 {
		return req
	}

	invalidCallIDs := make(map[string]struct{})
	validCallIDs := make(map[string]struct{})
	invalidEmptyCalls := 0
	filtered := make([]openAIMessage, 0, len(req.Messages))
	modified := false

	for _, message := range req.Messages {
		if message.Role != "assistant" || len(message.ToolCalls) == 0 {
			filtered = append(filtered, message)
			continue
		}
		calls := make([]openAIToolCall, 0, len(message.ToolCalls))
		for _, toolCall := range message.ToolCalls {
			if toolCall.Type != "" && toolCall.Type != "function" {
				calls = append(calls, toolCall)
				continue
			}
			arguments := strings.TrimSpace(toolCall.Function.Arguments)
			if arguments == "" {
				toolCall.Function.Arguments = "{}"
				arguments = "{}"
				modified = true
			}
			if !json.Valid([]byte(arguments)) {
				modified = true
				if callID := strings.TrimSpace(toolCall.ID); callID != "" {
					invalidCallIDs[callID] = struct{}{}
				} else {
					invalidEmptyCalls++
				}
				continue
			}
			if callID := strings.TrimSpace(toolCall.ID); callID != "" {
				validCallIDs[callID] = struct{}{}
			}
			calls = append(calls, toolCall)
		}
		for callID := range validCallIDs {
			delete(invalidCallIDs, callID)
		}
		message.ToolCalls = calls
		if len(calls) == 0 && strings.TrimSpace(rawMessageToString(message.Content)) == "" {
			continue
		}
		filtered = append(filtered, message)
	}

	if len(invalidCallIDs) > 0 || invalidEmptyCalls > 0 {
		withoutOutputs := filtered[:0]
		for _, message := range filtered {
			if message.Role == "tool" {
				callID := strings.TrimSpace(message.ToolCallID)
				if callID == "" && invalidEmptyCalls > 0 {
					invalidEmptyCalls--
					modified = true
					continue
				}
				if _, invalid := invalidCallIDs[callID]; invalid {
					modified = true
					continue
				}
			}
			withoutOutputs = append(withoutOutputs, message)
		}
		filtered = withoutOutputs
	}
	if modified {
		req.Messages = filtered
	}
	return req
}

func buildChatResponsesRequest(req openAIRequest) (map[string]any, error) {
	// 构建输出 map（只包含 Codex 需要的字段）
	out := map[string]any{
		"model":   req.Model,
		"stream":  true,
		"store":   false,
		"include": []string{"reasoning.encrypted_content"},
	}

	// 1. messages → input
	input, err := convertMessagesToInputSlice(req.Messages)
	if err != nil {
		return nil, err
	}
	out["input"] = input
	normalizeResponsesContentPartTypes(out)
	normalizeResponsesInputMessageContent(out)
	normalizeResponsesInputItemIDs(out)
	stripResponsesInputInternalMetadata(out)

	// 2. reasoning effort + summary
	// 显式向 Codex 请求 summary,否则上游不会发 response.reasoning_summary_text.delta,
	// chat/completions 客户端就拿不到思考内容(issue #156)。
	if effort := normalizeReasoningEffortForModel(req.ReasoningEffort, req.Model); effort != "" {
		out["reasoning"] = map[string]any{
			"effort":  effort,
			"summary": "auto",
		}
	} else {
		out["reasoning"] = map[string]any{"summary": "auto"}
	}

	// 3. service tier（兼容客户端字段；只有 fast/priority 会显式传给 Codex 上游）
	tier := req.ServiceTier
	if tier == "" {
		tier = req.ServiceTierAlt
	}
	tier = strings.TrimSpace(tier)
	if isAllowedServiceTier(tier) {
		if upstreamTier, ok := upstreamServiceTier(tier); ok {
			out["service_tier"] = upstreamTier
		}
	}

	// 4. tools 格式转换 + schema 清理
	if len(req.Tools) > 0 {
		if tools := convertToolsToCodexFormat(req.Tools); len(tools) > 0 {
			out["tools"] = tools
		}
	}

	if choice := gjson.ParseBytes(req.ToolChoice); choice.Get("type").String() == "custom" {
		name := choice.Get("custom.name").String()
		if name == "" {
			name = choice.Get("name").String()
		}
		out["tool_choice"] = map[string]any{"type": "custom", "name": name}
	}

	// 5. response_format → Responses text.format，并清理结构化输出 schema
	if len(req.ResponseFormat) > 0 && string(req.ResponseFormat) != "null" {
		var responseFormat map[string]any
		if json.Unmarshal(req.ResponseFormat, &responseFormat) == nil && responseFormat != nil {
			out["response_format"] = responseFormat
			normalizeResponsesStructuredOutputFormat(out)
			delete(out, "response_format")
		}
	}

	return out, nil
}

func copyRawJSONField(out map[string]any, name string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	var value any
	if json.Unmarshal(raw, &value) == nil {
		out[name] = value
	}
}

func copyChatResponsesControls(out map[string]any, req openAIRequest) error {
	copyRawJSONField(out, "temperature", req.Temperature)
	copyRawJSONField(out, "top_p", req.TopP)
	copyRawJSONField(out, "stop", req.Stop)
	copyRawJSONField(out, "seed", req.Seed)
	copyRawJSONField(out, "presence_penalty", req.PresencePenalty)
	copyRawJSONField(out, "frequency_penalty", req.FrequencyPenalty)
	copyRawJSONField(out, "parallel_tool_calls", req.ParallelToolCalls)

	// max_completion_tokens is the newer Chat spelling and therefore wins when
	// both aliases are supplied.
	maxOutputTokens := req.MaxTokens
	if len(req.MaxCompletionTokens) > 0 && strings.TrimSpace(string(req.MaxCompletionTokens)) != "null" {
		maxOutputTokens = req.MaxCompletionTokens
	}
	copyRawJSONField(out, "max_output_tokens", maxOutputTokens)

	if len(req.ToolChoice) == 0 || strings.TrimSpace(string(req.ToolChoice)) == "null" {
		return nil
	}
	var choice any
	if json.Unmarshal(req.ToolChoice, &choice) != nil {
		return fmt.Errorf("tool_choice must be a valid Chat Completions tool selection")
	}
	// Chat names a selected function under tool_choice.function.name whereas
	// Responses expects {type:"function",name:"..."}.
	switch typed := choice.(type) {
	case string:
		switch strings.TrimSpace(typed) {
		case "auto", "none", "required":
			out["tool_choice"] = typed
			return nil
		default:
			return fmt.Errorf("Chat Completions tool_choice %q cannot be represented by Responses", typed)
		}
	case map[string]any:
		toolType := strings.TrimSpace(firstNonEmptyAnyString(typed["type"]))
		if toolType != "function" && toolType != "custom" {
			return fmt.Errorf("Chat Completions tool_choice type %q cannot be represented by Responses", firstNonEmptyAnyString(typed["type"]))
		}
		name := strings.TrimSpace(firstNonEmptyAnyString(typed["name"]))
		if function, ok := typed[toolType].(map[string]any); ok && name == "" {
			name = strings.TrimSpace(firstNonEmptyAnyString(function["name"]))
		}
		if name == "" {
			return fmt.Errorf("Chat Completions function tool_choice requires function.name")
		}
		out["tool_choice"] = map[string]any{"type": toolType, "name": name}
		return nil
	default:
		return fmt.Errorf("Chat Completions tool_choice cannot be represented by Responses")
	}
}

func convertChatToolsToResponsesForGrok(rawTools []json.RawMessage) []any {
	tools := make([]any, 0, len(rawTools))
	for _, raw := range rawTools {
		var source map[string]any
		if json.Unmarshal(raw, &source) != nil || source == nil {
			continue
		}
		function, isFunction := source["function"].(map[string]any)
		toolType := strings.TrimSpace(firstNonEmptyAnyString(source["type"]))
		if function != nil && (toolType == "" || toolType == "function") {
			item := map[string]any{"type": "function"}
			for _, field := range []string{"name", "description", "parameters", "strict"} {
				if value, ok := function[field]; ok {
					item[field] = value
				}
			}
			tools = append(tools, item)
			continue
		}
		// A provider extension already using a Responses-shaped tool object can
		// be carried into the canonical request without reinterpretation.
		tools = append(tools, lowerChatCustomTool(source))
		_ = isFunction
	}
	return tools
}

func chatResponseFormatToResponses(raw json.RawMessage) map[string]any {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	var responseFormat map[string]any
	if json.Unmarshal(raw, &responseFormat) != nil || responseFormat == nil {
		return nil
	}
	return responsesTextFormatFromResponseFormat(responseFormat)
}

func invalidFunctionNameError(path string) error {
	return fmt.Errorf("Invalid '%s': empty string. Expected a string with minimum length 1, but got an empty string instead.", path)
}

func validateChatCompletionFunctionNames(req openAIRequest) error {
	knownCalls := make(map[string]struct{})
	for msgIdx, msg := range req.Messages {
		if msg.Role == "tool" {
			callID := strings.TrimSpace(msg.ToolCallID)
			if callID == "" {
				return fmt.Errorf("messages[%d] orphan tool message without tool_call_id", msgIdx)
			}
			if _, ok := knownCalls[callID]; !ok {
				return fmt.Errorf("messages[%d] orphan tool message for unknown tool_call_id %q", msgIdx, callID)
			}
		}
		for callIdx, toolCall := range msg.ToolCalls {
			name, field := toolCall.Function.Name, "function.name"
			if toolCall.Type == "custom" {
				name, field = "", "custom.name"
				if toolCall.Custom != nil {
					name = toolCall.Custom.Name
				}
			}
			if strings.TrimSpace(name) == "" {
				return invalidFunctionNameError(fmt.Sprintf("messages[%d].tool_calls[%d].%s", msgIdx, callIdx, field))
			}
			if callID := strings.TrimSpace(toolCall.ID); msg.Role == "assistant" && callID != "" {
				knownCalls[callID] = struct{}{}
			}
		}
	}
	for toolIdx, rawTool := range req.Tools {
		if tool := gjson.ParseBytes(rawTool); tool.Get("type").String() == "custom" {
			name, field := tool.Get("name").String(), "name"
			if tool.Get("custom").IsObject() {
				name, field = tool.Get("custom.name").String(), "custom.name"
			}
			if strings.TrimSpace(name) == "" {
				return invalidFunctionNameError(fmt.Sprintf("tools[%d].%s", toolIdx, field))
			}
			continue
		}
		var parsed openAIToolParsed
		if err := json.Unmarshal(rawTool, &parsed); err != nil || parsed.Type != "function" || parsed.Function == nil {
			continue
		}
		if strings.TrimSpace(parsed.Function.Name) == "" {
			return invalidFunctionNameError(fmt.Sprintf("tools[%d].function.name", toolIdx))
		}
	}
	return nil
}

// ValidateResponsesFunctionNames rejects malformed tool-call names before they
// reach the upstream Responses API. The upstream reports these as HTTP 400
// empty_string errors; local validation makes the bad client field obvious.
// ValidateResponsesFunctionNames 校验 input[] 中 function_call 与 tools[] 中
// function 工具的 name 非空。采用 gjson 惰性遍历，只走 input/tools 两个数组，
// 不把整份请求体反序列化成 map[string]any——大请求体(曾 16MB)上全量 Unmarshal
// 会带来秒级开销且随后 prepare 阶段还会再解析一次(issue #417)。
func ValidateResponsesFunctionNames(rawBody []byte) error {
	// 无效 JSON 时 gjson 查询返回空结果、校验直接通过（与旧版 Unmarshal 失败即
	// 放行一致），无需先做一次全量 ValidBytes 扫描。
	var funcErr error
	jsonbody.GetView(rawBody, "input").ForEach(func(idx, item gjson.Result) bool {
		if strings.TrimSpace(item.Get("type").String()) != "function_call" {
			return true
		}
		if strings.TrimSpace(item.Get("name").String()) == "" {
			funcErr = invalidFunctionNameError(fmt.Sprintf("input[%d].name", idx.Int()))
			return false
		}
		return true
	})
	if funcErr != nil {
		return funcErr
	}

	gjson.GetBytes(rawBody, "tools").ForEach(func(idx, tool gjson.Result) bool {
		if strings.TrimSpace(tool.Get("type").String()) != "function" {
			return true
		}
		name := strings.TrimSpace(tool.Get("name").String())
		if name == "" {
			name = strings.TrimSpace(tool.Get("function.name").String())
		}
		if name == "" {
			path := fmt.Sprintf("tools[%d].name", idx.Int())
			if tool.Get("function").IsObject() {
				path = fmt.Sprintf("tools[%d].function.name", idx.Int())
			}
			funcErr = invalidFunctionNameError(path)
			return false
		}
		return true
	})
	return funcErr
}

func normalizeResponsesFunctionTools(body map[string]any) bool {
	tools, ok := body["tools"].([]any)
	if !ok {
		return false
	}
	kept, modified := normalizeFunctionToolsInArray(tools)
	if modified {
		body["tools"] = kept
	}
	return modified
}

// normalizeFunctionToolsInArray 处理一组工具声明的「形态」问题：补全缺失的 type、
// 把 Chat 形态的 function 子对象摊平到顶层、剔除无法识别的项。必须在
// normalizeResponsesToolSchema 之前跑——后者靠顶层 type 判断是不是 function 工具，
// 缺 type 就拿不到 parameters 根节点的 object 兜底。
func normalizeFunctionToolsInArray(tools []any) ([]any, bool) {
	modified := false
	kept := make([]any, 0, len(tools))
	for _, rawTool := range tools {
		tool, ok := rawTool.(map[string]any)
		if !ok {
			kept = append(kept, rawTool)
			continue
		}
		// 保留工具原样透传，不摊平 function 子对象、不改写字段（issue #342）。
		if isReservedCodexTool(tool) {
			kept = append(kept, tool)
			continue
		}
		toolType := strings.TrimSpace(firstNonEmptyAnyString(tool["type"]))
		if toolType == "" {
			// 上游对缺失或为 null 的工具 type 返回 400 "Unsupported tool
			// type: None"（issue #219）。带 function 形态（function 子对象
			// 或顶层 name）的工具按 OpenAI SDK 惯例视为 function；无法识别
			// 形态的工具直接剔除，避免整个请求被上游拒绝。
			function, _ := tool["function"].(map[string]any)
			if function == nil &&
				strings.TrimSpace(firstNonEmptyAnyString(tool["name"])) == "" {
				modified = true
				continue
			}
			tool["type"] = "function"
			modified = true
		} else if toolType != "function" {
			kept = append(kept, tool)
			continue
		}
		kept = append(kept, tool)
		function, _ := tool["function"].(map[string]any)
		if function == nil {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(tool["name"])) == "" {
			if name := strings.TrimSpace(firstNonEmptyAnyString(function["name"])); name != "" {
				tool["name"] = name
				modified = true
			}
		}
		if _, ok := tool["description"]; !ok {
			if desc := strings.TrimSpace(firstNonEmptyAnyString(function["description"])); desc != "" {
				tool["description"] = desc
				modified = true
			}
		}
		if _, ok := tool["parameters"]; !ok {
			if params, ok := function["parameters"]; ok {
				tool["parameters"] = params
				modified = true
			}
		}
		if _, ok := tool["strict"]; !ok {
			if strict, ok := function["strict"]; ok {
				tool["strict"] = strict
			} else {
				// Chat 形态（带 function 子对象）的工具按 Chat 默认：strict=false。
				tool["strict"] = false
			}
			modified = true
		}
		delete(tool, "function")
		modified = true
	}
	return kept, modified
}

func normalizeResponsesToolChoice(body map[string]any) bool {
	rawChoice, ok := body["tool_choice"]
	if !ok {
		return false
	}
	choice, ok := rawChoice.(map[string]any)
	if !ok {
		return false
	}

	modified := false
	toolType := strings.TrimSpace(firstNonEmptyAnyString(choice["type"]))
	if toolType == "custom" {
		if nested, ok := choice["custom"].(map[string]any); ok {
			if _, exists := choice["name"]; !exists {
				choice["name"] = nested["name"]
			}
			delete(choice, "custom")
			return true
		}
		return false
	}
	function, _ := choice["function"].(map[string]any)
	name := strings.TrimSpace(firstNonEmptyAnyString(choice["name"]))
	if toolType == "" && (function != nil || name != "") {
		choice["type"] = "function"
		toolType = "function"
		modified = true
	}
	if toolType != "function" {
		return modified
	}
	if name == "" && function != nil {
		if nestedName := strings.TrimSpace(firstNonEmptyAnyString(function["name"])); nestedName != "" {
			choice["name"] = nestedName
			modified = true
		}
	}
	if function != nil {
		delete(choice, "function")
		modified = true
	}
	return modified
}

type responsesBodyPrepareOptions struct {
	forceStoreFalse              bool
	expandPreviousResponse       bool
	preservePreviousResponseID   bool
	deferStructuredStringLengths bool
	skipExpandedInput            bool
	naturalImageIntent           *bool
	cachedResponseItems          []json.RawMessage
	// cacheOwner 是 previous_response_id 展开时使用的缓存归属命名空间
	//（见 responseCacheOwner）。owner 不匹配的缓存按未命中处理，防跨用户注入。
	cacheOwner string
}

// PrepareResponsesBody 将 Responses API 原始请求转换为上游可接受的格式
// 采用 Unmarshal→map 操作→Marshal 模式，替代逐字段 sjson 操作
// 返回: (处理后的 body, 展开后的 input JSON 原始文本)
func PrepareResponsesBody(rawBody []byte) ([]byte, string) {
	return PrepareResponsesBodyForOwner(rawBody, "")
}

// PrepareResponsesBodyForOwner 同 PrepareResponsesBody，但 previous_response_id
// 展开限定在 owner 的缓存命名空间内（owner 见 responseCacheOwner）。
func PrepareResponsesBodyForOwner(rawBody []byte, owner string) ([]byte, string) {
	prepared := prepareResponsesBodyForOwnerDetailed(rawBody, owner)
	return prepared.Body, prepared.ExpandedInputRaw
}

type responsesBodyPreparation struct {
	Body                 []byte
	ExpandedInputRaw     string
	PreviousResponseID   string
	CacheLookup          responseCacheLookupResult
	RequiresLocalContext bool
	Bypassed             bool
	InputReplayConflict  bool
}

func prepareResponsesBodyForOwnerDetailed(rawBody []byte, owner string) responsesBodyPreparation {
	return prepareResponsesBodyWithHistory(rawBody, owner, "")
}

func prepareResponsesBodyWithHistory(rawBody []byte, owner, persistentOwner string) responsesBodyPreparation {
	prevID := gjson.GetBytes(rawBody, "previous_response_id").String()
	preparation := responsesBodyPreparation{PreviousResponseID: prevID}
	if prevID != "" {
		// Codex HTTP removes previous_response_id before sending upstream. Every
		// reference therefore needs an owner-scoped snapshot, even when the new
		// input is plain text or also contains complete tool call/result pairs.
		// Otherwise a cache miss silently turns a continuation into a new turn.
		preparation.RequiresLocalContext = true
		preparation.CacheLookup = lookupCodexHTTPHistory(owner, persistentOwner, prevID)
		if preparation.CacheLookup.Kind == responseCacheLookupHit {
			// A new tool pair is not a replay of the parent. Skip expansion only
			// when overlapping call IDs prove an exact, complete parent prefix.
			input := gjson.GetBytes(rawBody, "input")
			preparation.Bypassed, preparation.InputReplayConflict = responsesHTTPClientReplaysParent(preparation.CacheLookup.Items, input)
			if preparation.CacheLookup.nativeProvenance != nil && !preparation.Bypassed && !persistentHTTPReplayFits(preparation.CacheLookup.Items, input) {
				preparation.CacheLookup.Kind = responseCacheLookupReconstructionTooLarge
				preparation.CacheLookup.Items = nil
			}
		}
	}
	cachedItems := preparation.CacheLookup.Items
	if preparation.Bypassed {
		cachedItems = nil
	}
	preparedBody, expandedInputRaw := prepareResponsesBodyWithOptions(rawBody, responsesBodyPrepareOptions{
		forceStoreFalse:        true,
		expandPreviousResponse: false,
		cacheOwner:             owner,
		cachedResponseItems:    cachedItems,
	})
	preparation.Body = preparedBody
	preparation.ExpandedInputRaw = expandedInputRaw
	return preparation
}

// PrepareResponsesWebSocketBody keeps upstream response storage linkage for
// native Responses WebSocket sessions. ExecuteRequest applies the final schema
// policy once payload rules, account capabilities, and transport are known.
func PrepareResponsesWebSocketBody(rawBody []byte) ([]byte, string) {
	return prepareResponsesBodyWithOptions(rawBody, responsesBodyPrepareOptions{
		preservePreviousResponseID:   true,
		deferStructuredStringLengths: true,
	})
}

// The native turn only needs the outbound body. Preserve the public preparation
// function's replay-input result for callers that actually consume it.
func prepareResponsesWebSocketTurnBody(rawBody []byte) ([]byte, bool) {
	var naturalImageIntent bool
	body, _ := prepareResponsesBodyWithOptions(rawBody, responsesBodyPrepareOptions{
		preservePreviousResponseID:   true,
		deferStructuredStringLengths: true,
		skipExpandedInput:            true,
		naturalImageIntent:           &naturalImageIntent,
	})
	return body, naturalImageIntent
}

const codexReasoningEncryptedContentInclude = "reasoning.encrypted_content"

func ensureDefaultCodexInclude(body map[string]any) {
	if body == nil {
		return
	}
	if _, ok := body["include"]; !ok {
		body["include"] = []string{codexReasoningEncryptedContentInclude}
	}
}

func ensureCodexReasoningInclude(body map[string]any) {
	if body == nil {
		return
	}
	if _, ok := body["reasoning"]; !ok {
		return
	}
	ensureEncryptedReasoningInclude(body)
}

func ensureEncryptedReasoningInclude(body map[string]any) {
	if _, ok := body["include"]; !ok {
		body["include"] = []string{codexReasoningEncryptedContentInclude}
		return
	}

	switch includes := body["include"].(type) {
	case []any:
		for _, item := range includes {
			if s, ok := item.(string); ok && s == codexReasoningEncryptedContentInclude {
				return
			}
		}
		body["include"] = append(includes, codexReasoningEncryptedContentInclude)
	case []string:
		for _, item := range includes {
			if item == codexReasoningEncryptedContentInclude {
				return
			}
		}
		body["include"] = append(includes, codexReasoningEncryptedContentInclude)
	}
}

func prepareResponsesBodyWithOptions(rawBody []byte, opts responsesBodyPrepareOptions) ([]byte, string) {
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil {
		return rawBody, ""
	}
	if background, present := body["background"]; present && (background == nil || background == false) {
		// Codex executes synchronously; these nullable/default values request
		// the same behavior and need no unsupported background parameter.
		delete(body, "background")
	}
	if opts.naturalImageIntent != nil {
		// Inspect the original prompt before compatibility rewrites or automatic
		// image-tool injection. Reuse this parse when selecting the transport.
		*opts.naturalImageIntent = promptTextRequestsImageGeneration(extractResponsesPromptText(body))
	}

	// 1. 强制设置 Codex 必需字段
	body["stream"] = true
	if opts.forceStoreFalse {
		body["store"] = false
	}
	ensureDefaultCodexInclude(body)

	normalizeResponsesImageOnlyModel(body)
	normalizeResponsesPromptCompat(body)

	// 2. 字符串 input → 数组包装（Codex 要求 input 为 list）
	if inputStr, ok := body["input"].(string); ok {
		body["input"] = []any{
			map[string]any{"role": "user", "content": inputStr},
		}
	}
	promptText := extractResponsesPromptText(body)

	// 3. reasoning_effort → reasoning.effort 自动转换 + 钳位（max 按模型放行）
	effortModel := firstNonEmptyAnyString(body["model"])
	if re, ok := body["reasoning_effort"].(string); ok {
		if normalized := normalizeReasoningEffortForModel(re, effortModel); normalized != "" {
			reasoning, _ := body["reasoning"].(map[string]any)
			if reasoning == nil {
				reasoning = map[string]any{}
			}
			if _, hasEffort := reasoning["effort"]; !hasEffort {
				reasoning["effort"] = normalized
				body["reasoning"] = reasoning
			}
		}
	}
	if reasoning, ok := body["reasoning"].(map[string]any); ok {
		if effort, ok := reasoning["effort"].(string); ok {
			if normalized := normalizeReasoningEffortForModel(effort, effortModel); normalized != "" {
				reasoning["effort"] = normalized
			} else {
				delete(reasoning, "effort")
			}
		}
	}
	ensureCodexReasoningInclude(body)

	// 4. service tier 清理（兼容客户端字段；只有 fast/priority 会显式传给 Codex 上游）
	delete(body, "serviceTier")
	if tier, ok := body["service_tier"].(string); ok {
		tier = strings.TrimSpace(tier)
		if !isAllowedServiceTier(tier) {
			delete(body, "service_tier")
		} else if upstreamTier, ok := upstreamServiceTier(tier); ok {
			body["service_tier"] = upstreamTier
		} else {
			delete(body, "service_tier")
		}
	}
	// Native WS payload rules may enable Lite after this preparation step.
	// Keep length constraints until ExecuteRequest can decide whether they apply.
	normalizeResponsesStructuredOutputFormatWithPolicy(body, schemaNormalizationPolicy{
		preserveStringLengths: opts.deferStructuredStringLengths,
	})
	normalizeResponsesFunctionTools(body)
	normalizeResponsesToolChoice(body)
	normalizeResponsesWebSearchTools(body)

	// 5. 工具描述补充 + schema 清理 + 上游数量限制
	if tools, ok := body["tools"].([]any); ok {
		if len(tools) > maxTools {
			tools = truncateToolsPreservingImageGeneration(tools)
			body["tools"] = tools
		}
		toolDescDefaults := map[string]string{
			"tool_search": "Search through available tools to find the most relevant one for the task.",
		}
		for _, t := range tools {
			normalizeResponsesToolSchema(t, toolDescDefaults)
		}
	}
	// Responses Lite 把工具声明搬进 input[] 的 additional_tools 载体项；顶层
	// tools[] 的清洗必须同样覆盖那里，否则坏 schema 绕过全部修正直达上游。
	normalizeResponsesAdditionalToolSchemas(body)
	// Official clients supply their own tool declarations. Avoid inventing a
	// default image tool and its bridge instructions for the preserved shape.
	// Explicit tools still receive the normal schema and transport handling.
	hasImageTool := normalizeResponsesImageTools(body)
	if !hasImageTool && !preserveCodexOfficialInputFields(body) && shouldAutoInjectResponsesImageGenerationTool(body) {
		ensureResponsesImageGenerationTool(body)
	}
	moveTopLevelResponsesImageOptions(body)
	normalizeResponsesImageGenerationTools(body, promptText)
	applyResponsesImageGenerationBridgeInstructions(body)

	// 6. 展开 previous_response_id（限定在请求归属的缓存命名空间，防跨用户注入）
	prevID, _ := body["previous_response_id"].(string)
	if prevID != "" {
		cached := opts.cachedResponseItems
		if opts.expandPreviousResponse && cached == nil {
			cached = getResponseCache(opts.cacheOwner, prevID)
		}
		if cached != nil {
			var cachedItems []any
			for _, item := range cached {
				var v any
				if json.Unmarshal(item, &v) == nil {
					cachedItems = append(cachedItems, v)
				}
			}
			currentInput, _ := body["input"].([]any)
			body["input"] = append(cachedItems, currentInput...)
		}
	}
	// 6b. 把 input[] 中的 compaction 项翻译为 developer message（上游不识别 compaction）
	normalizeResponsesCompactionItems(body)
	// system 角色消息 → developer（上游不接受 system 角色，issue #409）
	normalizeResponsesSystemRoleMessages(body)
	normalizeResponsesContentPartTypes(body)
	normalizeResponsesInputMessageContent(body)
	normalizeResponsesToolCallArgumentTypes(body)
	sanitizeMalformedResponsesFunctionCalls(body)
	normalizeResponsesInputItemIDs(body)
	stripResponsesInputInternalMetadata(body)
	stripResponsesPromptCacheBreakpoints(body)
	dropBareReasoningInputItems(body)
	// 6c. 修复工具调用/输出的 call_id 配对（issue #414）。
	// previous_response_id 保留给上游的原生续链场景跳过：历史存于上游服务端，
	// 本地看似孤儿的输出项是合法续链，不能改写。
	// Persistent histories can contain pending calls. Never invent a result
	// or convert a real tool output to a user message in an ordered replay.
	persistent := isGPT63AstraModel(effortModel) && (isPersistentResponsesRequest(rawBody) || hasPersistentTimingItems(opts.cachedResponseItems))
	if !persistent && !(opts.preservePreviousResponseID && prevID != "") {
		repairResponsesToolCallPairing(body)
	}

	// 7. 删除 Codex 不支持的字段
	// stream_options.reasoning_summary_delivery 是 Codex 客户端已知选项
	// (sequential_cutoff，openai/codex#31306)，剥离后按子字段原样转发 (issue #905)。
	delivery := takeResponsesReasoningSummaryDelivery(body)
	// 注意：prompt_cache_retention 上游(HTTP 与 WS 路径)均不接受，会返回
	// 400 Unsupported parameter，因此在此一并剥离，executor / wsrelay 层也各自兜底删除。
	// 顶层 type 是 Responses WS 事件信封字段(response.create)，native WS ingress 会
	// 注入/保留它，HTTP /responses 上游不接受(400 Unsupported parameter: type)；
	// WS 出站由 wsrelay 统一重设该字段，此处删除对 WS 路径无影响(issue #548)。
	// map 上的 delete 只作用于顶层，input[]/tools 等嵌套对象里的合法 type 不受影响。
	for _, field := range []string{
		"max_output_tokens", "max_tokens", "max_completion_tokens",
		"temperature", "top_p", "frequency_penalty", "presence_penalty",
		"logprobs", "top_logprobs", "n", "seed", "stop", "user",
		"logit_bias", "response_format", "serviceTier", "metadata",
		"stream_options", "reasoning_effort", "truncation", "context_management",
		"disable_response_storage", "verbosity",
		"prompt_cache_retention", "prompt_cache_options", responsesPromptCacheBreakpointField,
		"safety_identifier", "type",
	} {
		delete(body, field)
	}
	if delivery != "" {
		body["stream_options"] = map[string]any{"reasoning_summary_delivery": delivery}
	}
	if !opts.preservePreviousResponseID {
		delete(body, "previous_response_id")
	}

	result, err := json.Marshal(body)
	if err != nil {
		if opts.skipExpandedInput {
			return rawBody, ""
		}
		var expandedInputRaw string
		if input, ok := body["input"]; ok {
			if encoded, inputErr := json.Marshal(input); inputErr == nil {
				expandedInputRaw = string(encoded)
			}
		}
		return rawBody, expandedInputRaw
	}
	result = normalizeCompactionTriggerFinal(result, false)
	if opts.skipExpandedInput {
		return result, ""
	}
	// Reuse the serialized input, including any final compaction adjustment.
	// Serializing the same input tree separately doubles work on long histories.
	return result, gjson.GetBytes(result, "input").Raw
}

// PrepareOpenAIResponsesBody keeps native OpenAI Responses requests compatible
// without applying Codex-specific fields such as store/include/tool injection.
func PrepareOpenAIResponsesBody(rawBody []byte) []byte {
	return prepareRelayResponsesBody(rawBody, true)
}

func prepareRelayResponsesBody(rawBody []byte, allowImageInjection bool) []byte {
	var body map[string]any
	// Native schema constraints and future provider fields can contain integers
	// beyond float64's exact range. Shape-only compatibility must preserve them.
	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.UseNumber()
	if !json.Valid(rawBody) || decoder.Decode(&body) != nil {
		return rawBody
	}

	effortModel := firstNonEmptyAnyString(body["model"])
	if re, ok := body["reasoning_effort"].(string); ok {
		if normalized := normalizeReasoningEffortForModel(re, effortModel); normalized != "" {
			reasoning, _ := body["reasoning"].(map[string]any)
			if reasoning == nil {
				reasoning = map[string]any{}
			}
			if _, hasEffort := reasoning["effort"]; !hasEffort {
				reasoning["effort"] = normalized
				body["reasoning"] = reasoning
			}
			delete(body, "reasoning_effort")
		}
	}

	// Codex's structured-output sanitizer is deliberately confined to a
	// translated legacy alias. A native Responses text.format is authoritative:
	// retain its constraints and let its provider validate JSON-mode prompting.
	if legacy, ok := body["response_format"].(map[string]any); ok && responsesTextFormatFromResponseFormat(legacy) != nil {
		text, _ := body["text"].(map[string]any)
		if _, nativeFormat := text["format"]; !nativeFormat {
			normalizeResponsesStructuredOutputFormat(body)
		}
		delete(body, "response_format")
	}
	normalizeResponsesFunctionTools(body)
	normalizeResponsesToolChoice(body)
	normalizeResponsesContentPartTypes(body)
	normalizeResponsesInputMessageContent(body)
	if allowImageInjection && !normalizeResponsesImageTools(body) && shouldInjectOpenAIResponsesImageGenerationTool(body) {
		ensureResponsesImageGenerationTool(body)
	}
	moveTopLevelResponsesImageOptions(body)
	normalizeResponsesImageGenerationTools(body, extractResponsesPromptText(body))

	result, err := json.Marshal(body)
	if err != nil {
		return rawBody
	}
	result = normalizeCompactionTriggerFinal(result, false)
	return result
}

// PrepareCompactResponsesBody 将 /responses/compact 请求转换为上游可接受的格式。
// 它复用通用 Responses 预处理，但会移除 compact 端点不接受的自动注入字段。
func PrepareCompactResponsesBody(rawBody []byte) ([]byte, string) {
	return PrepareCompactResponsesBodyForOwner(rawBody, "")
}

// PrepareCompactResponsesBodyForOwner 同 PrepareCompactResponsesBody，但
// previous_response_id 展开限定在 owner 的缓存命名空间内。
func PrepareCompactResponsesBodyForOwner(rawBody []byte, owner string) ([]byte, string) {
	prepared := prepareCompactResponsesBodyForOwnerDetailed(rawBody, owner)
	return prepared.Body, prepared.ExpandedInputRaw
}

func prepareCompactResponsesBodyForOwnerDetailed(rawBody []byte, owner string) responsesBodyPreparation {
	prepared := prepareResponsesBodyForOwnerDetailed(rawBody, owner)
	prepared.Body, _ = sjson.DeleteBytes(prepared.Body, "include")
	prepared.Body, _ = sjson.DeleteBytes(prepared.Body, "store")
	prepared.Body, _ = sjson.DeleteBytes(prepared.Body, "stream")
	// 普通 /responses 请求携带的客户端指纹元数据,compact 端点不认识该参数
	// (Unknown parameter: 'client_metadata')——body-signal 压缩提升会把普通
	// 请求形状的 body 送进本函数,须在此剥除。
	prepared.Body, _ = sjson.DeleteBytes(prepared.Body, "client_metadata")
	return prepared
}

// PrepareOpenAIResponsesCompactBody 为中转（OpenAI Responses API）账号准备
// /responses/compact 请求体。它复用 OpenAI Responses 预处理，并移除 compact
// 端点不接受的自动注入字段（include/store/stream/client_metadata）。
func PrepareOpenAIResponsesCompactBody(rawBody []byte) []byte {
	body := PrepareOpenAIResponsesBody(rawBody)
	body, _ = sjson.DeleteBytes(body, "include")
	body, _ = sjson.DeleteBytes(body, "store")
	body, _ = sjson.DeleteBytes(body, "stream")
	body, _ = sjson.DeleteBytes(body, "client_metadata")
	return body
}

// normalizeReasoningEffort 将 reasoning_effort 钳位到上游支持的值。
// max 仅 gpt-5.6 起的模型支持(旧模型上游 400),无模型上下文时安全钳到 xhigh;
// 有模型上下文的调用方用 normalizeReasoningEffortForModel。
func normalizeReasoningEffort(effort string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" {
		return ""
	}
	switch effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "ultra":
		return effort
	case "max":
		return "xhigh"
	default:
		return "high"
	}
}

// A Codex CLI persistent turn uses "disabled" on the wire. Retain the UI
// spellings until the final model check so they produce an actionable 400
// instead of silently becoming "high".
func normalizeReasoningEffortForModel(effort, model string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "max":
		if modelSupportsMaxReasoningEffort(model) {
			return effort
		}
	case "disabled", "persistent":
		if isGPT63AstraModel(model) {
			return effort
		}
	}
	return normalizeReasoningEffort(effort)
}

// Keep max for new and custom OpenAI models. Match legacy IDs exactly after
// removing a documented suffix: a similar-looking relay alias is not a GPT-5.
func modelSupportsMaxReasoningEffort(model string) bool {
	id := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(model)), compactOpenAIModelSuffix)
	if id == "" || id == "daybreak" || strings.HasPrefix(id, "grok-") || strings.HasPrefix(id, "claude-") || strings.HasPrefix(id, "gemini-") {
		return false
	}
	if i := strings.LastIndexByte(id, '-'); i > 0 && isGPT63FixedReasoningEffort(id[i+1:]) {
		id = id[:i]
	}
	if n := len(id); n > 11 && id[n-11] == '-' {
		if _, err := time.Parse(time.DateOnly, id[n-10:]); err == nil {
			id = id[:n-11]
		}
	}
	switch id {
	case "gpt-5", "gpt-5-mini", "gpt-5-nano", "gpt-5-codex", "codex-mini-latest",
		"gpt-5.1", "gpt-5.1-codex", "gpt-5.1-codex-mini", "gpt-5.1-codex-max",
		"gpt-5.2", "gpt-5.2-codex", "gpt-5.2-pro",
		"gpt-5.3", "gpt-5.3-codex", "gpt-5.3-codex-spark",
		"gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.4-pro", "gpt-5.4-chat-latest", "gpt-5.4-daybreak",
		"gpt-5.5", "gpt-5.5-pro":
		return false
	}
	return true
}

// isAllowedServiceTier 判断 service_tier 是否在上游允许的范围内
func isAllowedServiceTier(tier string) bool {
	switch tier {
	case "auto", "default", "flex", "priority", "scale", "fast", "ultrafast":
		return true
	default:
		return false
	}
}

// upstreamServiceTier 将客户端 service_tier 映射为上游接受的值。
// priority/ultrafast 保留档位；auto/default/flex/scale 沿用现有省略策略。
func upstreamServiceTier(tier string) (string, bool) {
	switch tier {
	case "fast", "priority":
		return "priority", true
	case "ultrafast":
		return "ultrafast", true
	case "auto", "default", "flex", "scale":
		return "", false
	default:
		return "", false
	}
}

// convertMessagesToInputSlice 将 OpenAI messages 转换为 Codex input 数组（纯内存操作，零中间序列化）
func convertMessagesToInputSlice(messages []openAIMessage) ([]any, error) {
	input := make([]any, 0, len(messages))
	customCalls := make(map[string]bool)
	for _, message := range messages {
		for _, call := range message.ToolCalls {
			if call.Type == "custom" {
				customCalls[call.ID] = true
			}
		}
	}
	for i, m := range messages {
		var parts []any
		if m.Role != "tool" && !(m.Role == "assistant" && len(m.ToolCalls) > 0) {
			var err error
			parts, err = buildContentPartsSlice(m.Role, m.Content)
			if err != nil {
				return nil, fmt.Errorf("messages[%d]: %w", i, err)
			}
		}
		switch m.Role {
		case "tool":
			output, images := toolMessageOutputAndImages(m.Content)
			outputType := "function_call_output"
			if customCalls[m.ToolCallID] {
				outputType = "custom_tool_call_output"
			}
			input = append(input, map[string]any{
				"type":    outputType,
				"call_id": m.ToolCallID,
				"output":  output,
			})
			// function_call_output 只能是文本；数组 content 里的图片抽出来放进
			// 紧随其后的合成 user 消息，附带 call 归属说明。
			if len(images) > 0 {
				mediaParts := []any{map[string]any{
					"type": "input_text",
					"text": fmt.Sprintf(toolResultImageAttribution, m.ToolCallID),
				}}
				for _, url := range images {
					mediaParts = append(mediaParts, map[string]any{"type": "input_image", "image_url": url})
				}
				input = append(input, map[string]any{
					"type":    "message",
					"role":    "user",
					"content": mediaParts,
				})
			}

		case "assistant":
			if len(m.ToolCalls) > 0 {
				// 有 tool_calls 的 assistant 消息
				if text := rawMessageToString(m.Content); text != "" {
					input = append(input, map[string]any{
						"type": "message",
						"role": "assistant",
						"content": []any{
							map[string]any{"type": "output_text", "text": text},
						},
					})
				}
				for _, tc := range m.ToolCalls {
					if tc.Type == "custom" && tc.Custom != nil {
						item := map[string]any{"type": "custom_tool_call", "call_id": tc.ID, "name": tc.Custom.Name, "input": tc.Custom.Input}
						if tc.Namespace != "" {
							item["namespace"] = tc.Namespace
						}
						input = append(input, item)
						continue
					}
					input = append(input, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      tc.Function.Name,
						"arguments": tc.Function.Arguments,
					})
				}
			} else {
				input = append(input, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": parts,
				})
			}

		case "system", "developer":
			input = append(input, map[string]any{
				"type":    "message",
				"role":    "developer",
				"content": parts,
			})

		default:
			input = append(input, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": parts,
			})
		}
	}
	return input, nil
}

// buildContentPartsSlice 将 content（string 或 []contentPart）转为 []any
func buildContentPartsSlice(role string, raw json.RawMessage) ([]any, error) {
	parts := make([]any, 0)
	if len(raw) == 0 {
		return parts, nil
	}

	contentType := "input_text"
	if role == "assistant" {
		contentType = "output_text"
	}

	first := firstNonSpace(raw)
	switch first {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || s == "" {
			return parts, nil
		}
		return append(parts, map[string]any{"type": contentType, "text": s}), nil
	case '[':
		var arr []openAIContentPart
		if json.Unmarshal(raw, &arr) != nil {
			return nil, fmt.Errorf("invalid message content parts")
		}
		for _, item := range arr {
			switch item.Type {
			case "text":
				parts = append(parts, map[string]any{"type": contentType, "text": item.Text})
			case "input_audio":
				if role != "user" || item.InputAudio == nil || item.InputAudio.Data == "" {
					return nil, fmt.Errorf("input_audio requires a user message with non-empty data")
				}
				mime := ""
				switch strings.ToLower(strings.TrimSpace(item.InputAudio.Format)) {
				case "wav":
					mime = "audio/wav"
				case "mp3":
					mime = "audio/mpeg"
				default:
					return nil, fmt.Errorf("input_audio format must be wav or mp3")
				}
				// Validate without allocating another buffer the size of the recording.
				data := item.InputAudio.Data
				if n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data))); err != nil || n == 0 {
					return nil, fmt.Errorf("invalid input_audio base64 data")
				}
				parts = append(parts, map[string]any{"type": "input_audio", "audio_url": "data:" + mime + ";base64," + data})
			case "image_url":
				if item.ImageURL != nil && item.ImageURL.URL != "" {
					parts = append(parts, map[string]any{"type": "input_image", "image_url": item.ImageURL.URL})
				}
			case "file":
				if item.File != nil && (strings.TrimSpace(item.File.FileID) != "" || strings.TrimSpace(item.File.FileData) != "") {
					part := map[string]any{"type": "input_file"}
					if filename := strings.TrimSpace(item.File.Filename); filename != "" {
						part["filename"] = filename
					}
					if fileData := strings.TrimSpace(item.File.FileData); fileData != "" {
						part["file_data"] = fileData
					}
					if fileID := strings.TrimSpace(item.File.FileID); fileID != "" {
						part["file_id"] = fileID
					}
					parts = append(parts, part)
				}
			}
		}
		return parts, nil
	default:
		return parts, nil
	}
}

// toolMessageOutputAndImages 计算 tool 消息的 function_call_output 文本，并抽出
// 数组 content 里的图片 URL。无图片时 output 与 rawMessageToString 完全一致（含数组
// 原始字节），保证无图请求的 prompt-cache 前缀不变。
func toolMessageOutputAndImages(raw json.RawMessage) (string, []string) {
	if firstNonSpace(raw) != '[' {
		return rawMessageToString(raw), nil
	}
	var arr []openAIContentPart
	if json.Unmarshal(raw, &arr) != nil {
		return rawMessageToString(raw), nil
	}
	var images []string
	for _, item := range arr {
		if item.Type == "image_url" && item.ImageURL != nil && item.ImageURL.URL != "" {
			images = append(images, item.ImageURL.URL)
		}
	}
	if len(images) == 0 {
		// 无图片：保持原字节路径，不改写。
		return rawMessageToString(raw), nil
	}
	var textParts []string
	for _, item := range arr {
		if item.Type == "text" && item.Text != "" {
			textParts = append(textParts, item.Text)
		}
	}
	output := strings.Join(textParts, "\n")
	if output == "" {
		output = toolResultImageMovedMarker
	}
	return output, images
}

// rawMessageToString 安全地将 json.RawMessage 转为 Go string
func rawMessageToString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func firstNonSpace(raw json.RawMessage) byte {
	for _, b := range raw {
		if b != ' ' && b != '\n' && b != '\r' && b != '\t' {
			return b
		}
	}
	return 0
}

// convertToolsToCodexFormat 将 OpenAI 工具格式转为 Codex 格式（纯内存操作）
// OpenAI: {type:"function", function:{name, description, parameters}}
// Codex:  {type:"function", name, description, parameters}
// 上游限制最多 128 个工具，超出部分静默截断
func convertToolsToCodexFormat(rawTools []json.RawMessage) []any {
	cap := len(rawTools)
	if cap > maxTools {
		cap = maxTools
		rawTools = rawTools[:maxTools]
	}
	tools := make([]any, 0, cap)
	for _, raw := range rawTools {
		var parsed openAIToolParsed
		if json.Unmarshal(raw, &parsed) != nil {
			continue
		}

		// type 缺失或为 null 时按 OpenAI SDK 惯例视为 function（前提是带
		// function 对象）；上游对空 type 一律返回 400 "Unsupported tool
		// type: None"（issue #219），无法识别形态的工具直接丢弃。
		isFunction := parsed.Function != nil &&
			(parsed.Type == "function" || parsed.Type == "")
		if !isFunction {
			if parsed.Type == "" {
				// 无 function 对象但有顶层 name（Codex 格式缺 type）→ 补全
				// type 后保留；其余直接丢弃。
				var toolMap map[string]any
				if json.Unmarshal(raw, &toolMap) == nil &&
					strings.TrimSpace(firstNonEmptyAnyString(toolMap["name"])) != "" {
					toolMap["type"] = "function"
					normalizeFunctionToolParameters(toolMap)
					tools = append(tools, toolMap)
				}
				continue
			}
			// 非 function 类型 → 透传原始 JSON
			// 例外：把 web_search_preview 等变体归一为 web_search，
			// Codex 上游只认裸 "web_search"。归一时保留白名单字段，
			// 与 PrepareResponsesBody 路径行为一致。
			if strings.HasPrefix(parsed.Type, "web_search") {
				var toolMap map[string]any
				if json.Unmarshal(raw, &toolMap) == nil && toolMap != nil {
					tools = append(tools, normalizeCodexWebSearchTool(toolMap))
				} else {
					tools = append(tools, map[string]any{"type": "web_search"})
				}
				continue
			}
			var passThrough any
			_ = json.Unmarshal(raw, &passThrough)
			if tool, ok := passThrough.(map[string]any); ok {
				passThrough = lowerChatCustomTool(tool)
			}
			tools = append(tools, passThrough)
			continue
		}

		// function 类型 → 提升 function 内字段到顶层
		item := map[string]any{
			"type": "function",
			"name": parsed.Function.Name,
		}
		if parsed.Function.Description != "" {
			item["description"] = parsed.Function.Description
		}
		if len(parsed.Function.Parameters) > 0 {
			var params map[string]any
			if json.Unmarshal(parsed.Function.Parameters, &params) == nil && params != nil {
				item["parameters"] = params
			}
		}
		normalizeFunctionToolParameters(item)
		if parsed.Function.Strict != nil {
			item["strict"] = *parsed.Function.Strict
		} else {
			// Chat Completions 的 strict 默认 false，Responses 默认 true。省略时
			// 必须显式带 false，否则上游按 strict 校验 schema（可选属性、缺
			// additionalProperties:false 等）直接 400。Codex CLI 自身的工具也全发 false。
			item["strict"] = false
		}
		tools = append(tools, item)
	}
	return tools
}

// ==================== 向后兼容: 辅助函数 ====================

func normalizeServiceTierField(body []byte) []byte {
	tier := strings.TrimSpace(gjson.GetBytes(body, "service_tier").String())
	if tier == "" {
		tier = strings.TrimSpace(gjson.GetBytes(body, "serviceTier").String())
	}
	if tier == "" {
		return body
	}
	body = jsonbody.SetString(body, "service_tier", tier)
	body = jsonbody.DeletePath(body, "serviceTier")
	return body
}

func sanitizeServiceTierForUpstream(body []byte) []byte {
	tier := strings.TrimSpace(gjson.GetBytes(body, "service_tier").String())
	if tier == "" {
		return jsonbody.DeletePath(body, "serviceTier")
	}
	switch tier {
	case "auto", "default", "flex", "priority", "scale", "fast", "ultrafast":
		body = jsonbody.DeletePath(body, "serviceTier")
		if upstreamTier, ok := upstreamServiceTier(tier); ok {
			body = jsonbody.SetString(body, "service_tier", upstreamTier)
		} else {
			body = jsonbody.DeletePath(body, "service_tier")
		}
		return body
	default:
		body = jsonbody.DeletePath(body, "service_tier")
		body = jsonbody.DeletePath(body, "serviceTier")
		return body
	}
}

type usageServiceTiers struct {
	ServiceTier          string
	RequestedServiceTier string
	ActualServiceTier    string
	BillingServiceTier   string
}

func normalizeServiceTierValue(tier string) string {
	return strings.ToLower(strings.TrimSpace(tier))
}

func normalizeDisplayServiceTier(tier string) string {
	tier = normalizeServiceTierValue(tier)
	if tier == "priority" {
		return "fast"
	}
	return tier
}

func normalizeBillingServiceTier(tier string) string {
	tier = normalizeServiceTierValue(tier)
	if tier == "priority" || tier == "fast" {
		return "priority"
	}
	return tier
}

// resolveServiceTier is the legacy service_tier field for usage logs.
// It now prefers the upstream actual tier so response.service_tier="default"
// is not masked by a requested fast/priority intent.
func resolveServiceTier(actualTier, requestedTier string) string {
	if actual := normalizeDisplayServiceTier(actualTier); actual != "" {
		return actual
	}
	return normalizeDisplayServiceTier(requestedTier)
}

func resolveUsageServiceTiers(actualTier, requestedTier string) usageServiceTiers {
	return usageServiceTiers{
		ServiceTier:          resolveServiceTier(actualTier, requestedTier),
		RequestedServiceTier: normalizeServiceTierValue(requestedTier),
		ActualServiceTier:    normalizeServiceTierValue(actualTier),
		BillingServiceTier:   resolveBillingServiceTier(actualTier, requestedTier),
	}
}

// resolveBillingServiceTier selects the tier used for money. The default policy
// treats the requested tier as a ceiling: an upstream observation may lower the
// bill, but it must never raise it. requested policy ignores observations and
// preserves the explicit client intent.
func resolveBillingServiceTier(actualTier, requestedTier string) string {
	return resolveBillingServiceTierForPolicy(actualTier, requestedTier, CurrentRuntimeSettings().BillingTierPolicy)
}

func resolveBillingServiceTierForPolicy(actualTier, requestedTier, policy string) string {
	actualTier = normalizeBillingServiceTier(actualTier)
	requestedTier = normalizeBillingServiceTier(requestedTier)

	if NormalizeBillingTierPolicy(policy) == BillingTierPolicyRequested {
		return requestedTier
	}

	if actualTier == "" || actualTier == requestedTier {
		return requestedTier
	}
	actualRank, actualKnown := billingServiceTierCostRank(actualTier)
	requestedRank, requestedKnown := billingServiceTierCostRank(requestedTier)
	if !actualKnown || !requestedKnown || actualRank >= requestedRank {
		return requestedTier
	}
	return actualTier
}

// billingServiceTierCostRank orders known tiers by relative price. Empty is the
// ordinary base tier: an unsolicited priority observation therefore cannot turn
// an untiered request into a Fast charge. Unknown tiers are never trusted to
// change billing in either direction.
func billingServiceTierCostRank(tier string) (int, bool) {
	switch normalizeBillingServiceTier(tier) {
	case "flex":
		return 0, true
	case "", "default", "standard", "auto", "scale":
		return 1, true
	case "priority":
		return 2, true
	case "ultrafast":
		return 3, true
	default:
		return 1, false
	}
}

// 上游不支持的 JSON Schema 验证约束关键字
var unsupportedSchemaKeys = map[string]bool{
	"uniqueItems":      true,
	"minItems":         true,
	"maxItems":         true,
	"minimum":          true,
	"maximum":          true,
	"exclusiveMinimum": true,
	"exclusiveMaximum": true,
	"multipleOf":       true,
	"pattern":          true,
	"minLength":        true,
	"maxLength":        true,
	"format":           true,
	"minProperties":    true,
	"maxProperties":    true,
}

// 值为「名称 → 子 schema」映射的关键字。`definitions` 是 draft-07 的写法，
// pydantic v1 和旧版 zod-to-json-schema 都生成它而不是 `$defs`。
var schemaSubSchemaMapKeys = []string{
	"properties",
	"patternProperties",
	"dependentSchemas",
	"$defs",
	"definitions",
}

// 值为子 schema 数组的关键字。`prefixItems` 是 draft 2020-12 的 tuple 写法。
var schemaSubSchemaListKeys = []string{"allOf", "anyOf", "oneOf", "prefixItems"}

// 值为单个子 schema 的关键字。
var schemaSubSchemaKeys = []string{
	"additionalProperties",
	"not",
	"if",
	"then",
	"else",
	"propertyNames",
	"contains",
}

// forEachSubSchema 遍历 schema 的全部直接子 schema。所有递归清洗函数都必须走
// 这里，而不是各自复制一份下钻逻辑——否则新增一种 schema 关键字要改多处，漏一处
// 就静默放行坏 schema（`definitions` 与 tuple 形态的 `items` 就是这么漏的）。
func forEachSubSchema(schema map[string]interface{}, visit func(map[string]interface{})) {
	for _, key := range schemaSubSchemaMapKeys {
		entries, ok := schema[key].(map[string]interface{})
		if !ok {
			continue
		}
		for _, v := range entries {
			if sub, ok := v.(map[string]interface{}); ok {
				visit(sub)
			}
		}
	}
	for _, key := range schemaSubSchemaListKeys {
		arr, ok := schema[key].([]interface{})
		if !ok {
			continue
		}
		for _, item := range arr {
			if sub, ok := item.(map[string]interface{}); ok {
				visit(sub)
			}
		}
	}
	for _, key := range schemaSubSchemaKeys {
		if sub, ok := schema[key].(map[string]interface{}); ok {
			visit(sub)
		}
	}
	// items 有两种合法形态：单个 schema，或 draft-07 tuple 校验的 schema 数组。
	switch items := schema["items"].(type) {
	case map[string]interface{}:
		visit(items)
	case []interface{}:
		for _, item := range items {
			if sub, ok := item.(map[string]interface{}); ok {
				visit(sub)
			}
		}
	}
}

// stripUnsupportedSchemaKeys 递归删除 schema 中上游不支持的关键字
func stripUnsupportedSchemaKeys(schema map[string]interface{}) {
	stripUnsupportedSchemaKeysWithPolicy(schema, schemaNormalizationPolicy{})
}

func stripUnsupportedSchemaKeysWithPolicy(schema map[string]interface{}, policy schemaNormalizationPolicy) {
	for key := range unsupportedSchemaKeys {
		if policy.preserveStringLengths && (key == "minLength" || key == "maxLength") {
			continue
		}
		delete(schema, key)
	}
	// 显式写成 null 的 type 上游一律拒收（Codex Desktop 的 automation_update
	// 会这么发）。删掉即退回「未声明类型」的合法 schema；function 工具的根节点
	// 随后还会被 ensureFunctionParametersRootObject 补成 object。坏 schema 一旦
	// 沉进多轮历史，不修就每轮必 400。
	if rawType, exists := schema["type"]; exists && rawType == nil {
		delete(schema, "type")
	}
	forEachSubSchema(schema, func(child map[string]any) { stripUnsupportedSchemaKeysWithPolicy(child, policy) })
}

func sanitizeSchemaForUpstream(schema map[string]interface{}) {
	simplifyConstUnionSchemas(schema)
	stripUnsupportedSchemaKeys(schema)
	normalizeSchemaRequiredFields(schema)
	ensureArrayItems(schema)
}

func sanitizeStructuredOutputSchemaForUpstream(schema map[string]interface{}) {
	sanitizeStructuredOutputSchemaWithPolicy(schema, schemaNormalizationPolicy{})
}

func sanitizeStructuredOutputSchemaWithPolicy(schema map[string]interface{}, policy schemaNormalizationPolicy) {
	stripUnsupportedSchemaKeysWithPolicy(schema, policy)
	normalizeSchemaRequiredFields(schema)
	ensureArrayItems(schema)
	ensureObjectAdditionalPropertiesFalse(schema)
	alignRequiredWithProperties(schema)
}

func normalizeResponsesStructuredOutputFormat(body map[string]any) bool {
	return normalizeResponsesStructuredOutputFormatWithPolicy(body, schemaNormalizationPolicy{})
}

func normalizeResponsesStructuredOutputFormatWithPolicy(body map[string]any, policy schemaNormalizationPolicy) bool {
	if len(body) == 0 {
		return false
	}

	modified := false
	if responseFormat, ok := body["response_format"].(map[string]any); ok {
		if textFormat := responsesTextFormatFromResponseFormat(responseFormat); textFormat != nil {
			text, _ := body["text"].(map[string]any)
			if text == nil {
				text = map[string]any{}
				body["text"] = text
			}
			if _, hasFormat := text["format"]; !hasFormat {
				text["format"] = textFormat
				modified = true
			}
		}
		if sanitizeStructuredOutputFormatWithPolicy(responseFormat, policy) {
			modified = true
		}
	}

	text, ok := body["text"].(map[string]any)
	if !ok {
		return modified
	}
	format, ok := text["format"].(map[string]any)
	if !ok {
		return modified
	}
	if sanitizeStructuredOutputFormatWithPolicy(format, policy) {
		modified = true
	}
	if ensureJSONModeInputMentionsJSON(body, format) {
		modified = true
	}
	return modified
}

func ensureJSONModeInputMentionsJSON(body map[string]any, format map[string]any) bool {
	if strings.TrimSpace(firstNonEmptyAnyString(format["type"])) != "json_object" {
		return false
	}
	input, ok := body["input"]
	if !ok || responsesInputContainsJSON(input) {
		return false
	}

	switch inputValue := input.(type) {
	case string:
		body["input"] = jsonObjectFormatInputHint + "\n\n" + inputValue
		return true
	case []any:
		body["input"] = append([]any{jsonObjectDeveloperMessage()}, inputValue...)
		return true
	case []map[string]string:
		inputItems := make([]any, 0, len(inputValue)+1)
		inputItems = append(inputItems, jsonObjectDeveloperMessage())
		for _, item := range inputValue {
			inputItems = append(inputItems, item)
		}
		body["input"] = inputItems
		return true
	case []map[string]any:
		inputItems := make([]any, 0, len(inputValue)+1)
		inputItems = append(inputItems, jsonObjectDeveloperMessage())
		for _, item := range inputValue {
			inputItems = append(inputItems, item)
		}
		body["input"] = inputItems
		return true
	default:
		return false
	}
}

func jsonObjectDeveloperMessage() map[string]any {
	return map[string]any{
		"type": "message",
		"role": "developer",
		"content": []any{
			map[string]any{"type": "input_text", "text": jsonObjectFormatInputHint},
		},
	}
}

func responsesInputContainsJSON(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(strings.ToLower(v), "json")
	case []any:
		for _, item := range v {
			if responsesInputContainsJSON(item) {
				return true
			}
		}
	case []map[string]string:
		for _, item := range v {
			if responsesInputContainsJSON(item) {
				return true
			}
		}
	case []map[string]any:
		for _, item := range v {
			if responsesInputContainsJSON(item) {
				return true
			}
		}
	case map[string]any:
		for _, key := range []string{"content", "text", "output"} {
			if child, ok := v[key]; ok && responsesInputContainsJSON(child) {
				return true
			}
		}
	case map[string]string:
		for _, key := range []string{"content", "text", "output"} {
			if child, ok := v[key]; ok && responsesInputContainsJSON(child) {
				return true
			}
		}
	}
	return false
}

func responsesTextFormatFromResponseFormat(responseFormat map[string]any) map[string]any {
	formatType := strings.TrimSpace(firstNonEmptyAnyString(responseFormat["type"]))
	switch formatType {
	case "json_schema":
		if jsonSchema, ok := responseFormat["json_schema"].(map[string]any); ok && jsonSchema != nil {
			out := make(map[string]any, len(jsonSchema)+1)
			for key, value := range jsonSchema {
				out[key] = value
			}
			out["type"] = "json_schema"
			return out
		}
		out := make(map[string]any, len(responseFormat))
		for key, value := range responseFormat {
			if key == "json_schema" {
				continue
			}
			out[key] = value
		}
		out["type"] = "json_schema"
		return out
	case "json_object", "text":
		return map[string]any{"type": formatType}
	default:
		return nil
	}
}

func sanitizeStructuredOutputSchema(format map[string]any) bool {
	return sanitizeStructuredOutputFormatWithPolicy(format, schemaNormalizationPolicy{})
}

func sanitizeStructuredOutputFormatWithPolicy(format map[string]any, policy schemaNormalizationPolicy) bool {
	modified := false
	if schema, ok := format["schema"].(map[string]any); ok && schema != nil {
		sanitizeStructuredOutputSchemaWithPolicy(schema, policy)
		modified = true
	}
	if jsonSchema, ok := format["json_schema"].(map[string]any); ok && jsonSchema != nil {
		if schema, ok := jsonSchema["schema"].(map[string]any); ok && schema != nil {
			sanitizeStructuredOutputSchemaWithPolicy(schema, policy)
			modified = true
		}
	}
	return modified
}

func isFunctionTool(tool map[string]any) bool {
	toolType, _ := tool["type"].(string)
	return strings.TrimSpace(toolType) == "function"
}

// reservedCodexToolNamePrefixes 列出上游为模型保留的工具命名空间。这类工具
// （如 gpt-5.6 multi-agent v2 的 collaboration.spawn_agent）要求 schema 与上游
// 官方配置逐字匹配，代理的通用 schema 清洗（stripUnsupportedSchemaKeys 等）会破坏
// 匹配，导致上游 400 "reserved for use by this model and must match the configured
// schema"（issue #342）。这类工具必须原样透传，不补描述、不清洗、不摊平。
var reservedCodexToolNamePrefixes = []string{"collaboration."}

// isReservedCodexTool 判断工具名是否落在上游保留命名空间。
// 兼容 Responses 扁平形态（顶层 name）与 Chat Completions 嵌套形态（function.name）。
func isReservedCodexTool(tool map[string]any) bool {
	if tool == nil {
		return false
	}
	name := strings.TrimSpace(firstNonEmptyAnyString(tool["name"]))
	if name == "" {
		if fn, ok := tool["function"].(map[string]any); ok {
			name = strings.TrimSpace(firstNonEmptyAnyString(fn["name"]))
		}
	}
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	for _, prefix := range reservedCodexToolNamePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// normalizeResponsesToolSchema 清洗单个工具声明：补默认描述，递归清理 JSON Schema
// 里上游不支持的关键字，并修正 function 工具要求的根结构。保留工具
// （collaboration.* 等）原样透传——上游要求其 schema 逐字匹配官方配置，
// 任何补描述/清洗都会破坏匹配并被拒（issue #342）。
func normalizeResponsesToolSchema(rawTool any, descDefaults map[string]string) {
	toolMap, ok := rawTool.(map[string]any)
	if !ok || isReservedCodexTool(toolMap) {
		return
	}
	// Defaults describe user-defined tools by name. Builtin tool types have
	// their own wire schemas (server-executed tool_search forbids description).
	// Explicit fields, including empty or invalid values, belong to the client.
	toolType, _ := toolMap["type"].(string)
	if toolType == "function" || toolType == "custom" {
		if _, exists := toolMap["description"]; !exists {
			if defaultDesc, ok := descDefaults[strings.TrimSpace(firstNonEmptyAnyString(toolMap["name"]))]; ok {
				toolMap["description"] = defaultDesc
			}
		}
	}
	if isFunctionTool(toolMap) {
		normalizeFunctionToolParameters(toolMap)
	} else if params, ok := toolMap["parameters"].(map[string]any); ok {
		sanitizeSchemaForUpstream(params)
	}
}

// normalizeResponsesAdditionalToolSchemas 对 input[] 里 type=additional_tools
// 载体项内嵌的工具列表套用与顶层 tools[] 相同的清洗（Responses Lite 格式）。
func normalizeResponsesAdditionalToolSchemas(body map[string]any) {
	input, ok := body["input"].([]any)
	if !ok {
		return
	}
	for _, rawItem := range input {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(firstNonEmptyAnyString(item["type"])) != "additional_tools" {
			continue
		}
		tools, ok := item["tools"].([]any)
		if !ok {
			continue
		}
		tools, _ = normalizeFunctionToolsInArray(tools)
		item["tools"] = tools
		for _, rawTool := range tools {
			normalizeResponsesToolSchema(rawTool, nil)
		}
	}
}

func normalizeFunctionToolParameters(tool map[string]any) {
	params, ok := tool["parameters"].(map[string]any)
	if !ok || params == nil {
		tool["parameters"] = defaultFunctionParametersSchema()
		return
	}
	sanitizeSchemaForUpstream(params)
	ensureFunctionParametersRootObject(params)
}

func defaultFunctionParametersSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

func ensureFunctionParametersRootObject(schema map[string]any) {
	if schemaType, ok := schema["type"].(string); !ok || strings.TrimSpace(schemaType) != "object" {
		schema["type"] = "object"
	}
	if props, ok := schema["properties"].(map[string]any); !ok || props == nil {
		schema["properties"] = map[string]any{}
	}
}

func normalizeSchemaRequiredFields(schema map[string]interface{}) {
	if rawRequired, exists := schema["required"]; exists {
		required, ok := rawRequired.([]interface{})
		if !ok {
			delete(schema, "required")
		} else {
			cleaned := make([]interface{}, 0, len(required))
			for _, item := range required {
				if name, ok := item.(string); ok && strings.TrimSpace(name) != "" {
					cleaned = append(cleaned, name)
				}
			}
			if len(cleaned) == 0 {
				delete(schema, "required")
			} else {
				schema["required"] = cleaned
			}
		}
	}
	forEachSubSchema(schema, normalizeSchemaRequiredFields)
}

// ensureArrayItems 递归为缺失 items 的数组 schema 补上空 schema，
// 兼容上游对 array 必须声明 items 的校验。
func ensureArrayItems(schema map[string]interface{}) {
	if schemaDeclaresArray(schema) {
		if _, ok := schema["items"]; !ok {
			schema["items"] = map[string]interface{}{}
		}
	}
	forEachSubSchema(schema, ensureArrayItems)
}

func ensureObjectAdditionalPropertiesFalse(schema map[string]interface{}) {
	if schemaDeclaresObject(schema) {
		schema["additionalProperties"] = false
	}
	forEachSubSchema(schema, ensureObjectAdditionalPropertiesFalse)
}

// alignRequiredWithProperties 让每个带 properties 的对象节点满足上游严格模式的
// 校验：required 必须恰好等于 properties 的全部 key。多出来的 required 项直接
// 剔除（strict 模式下 additionalProperties=false，声明一个不存在的必填字段只会
// 被上游 400 拒收），缺失的 key 按字典序补齐。
func alignRequiredWithProperties(schema map[string]interface{}) {
	if props, ok := schema["properties"].(map[string]interface{}); ok {
		required := make([]interface{}, 0, len(props))
		seen := make(map[string]bool, len(props))
		if existing, ok := schema["required"].([]interface{}); ok {
			for _, item := range existing {
				name, ok := item.(string)
				if !ok || seen[name] {
					continue
				}
				if _, exists := props[name]; !exists {
					continue
				}
				seen[name] = true
				required = append(required, name)
			}
		}
		missing := make([]string, 0, len(props))
		for name := range props {
			if !seen[name] {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		for _, name := range missing {
			required = append(required, name)
		}
		if len(required) == 0 {
			delete(schema, "required")
		} else {
			schema["required"] = required
		}
	} else {
		pruneRequiredWithoutProperties(schema)
	}
	forEachSubSchema(schema, alignRequiredWithProperties)
}

// schemaCompositionKeys 是可能替同级 required 提供字段的组合关键字。allOf 的分支
// 必定生效，anyOf/oneOf/then/else 只在部分实例上生效，但它们声明的字段名同样属于
// 「这个节点可能拥有的字段」，足以判断某个 required 项是否有来源。not 不在其中：
// 它描述被禁止的形态，不提供字段。
var schemaCompositionKeys = []string{"allOf", "anyOf", "oneOf", "then", "else"}

// schemaReferencesExternalDefinition 报告节点是否通过引用把自己的字段定义放在别处。
// 这类节点的 properties 在引用目标里（目标本身会作为 $defs/definitions 的子 schema
// 被独立清洗），本函数看不到，因此不能据此裁剪它的 required。
func schemaReferencesExternalDefinition(schema map[string]interface{}) bool {
	for _, key := range []string{"$ref", "$dynamicRef"} {
		if ref, ok := schema[key].(string); ok && strings.TrimSpace(ref) != "" {
			return true
		}
	}
	return false
}

// collectSchemaPropertyNames 收集节点自身及其组合分支声明的字段名。
func collectSchemaPropertyNames(schema map[string]interface{}, names map[string]bool) {
	if props, ok := schema["properties"].(map[string]interface{}); ok {
		for name := range props {
			names[name] = true
		}
	}
	collectCompositionPropertyNames(schema, names)
}

// collectCompositionPropertyNames 递归收集组合分支（含嵌套组合）里声明的字段名并集。
// 只用于判断「同级 required 里的名字是否有来源」，不做 $ref 解析。
func collectCompositionPropertyNames(schema map[string]interface{}, names map[string]bool) {
	for _, key := range schemaCompositionKeys {
		switch branch := schema[key].(type) {
		case map[string]interface{}:
			collectSchemaPropertyNames(branch, names)
		case []interface{}:
			for _, item := range branch {
				if sub, ok := item.(map[string]interface{}); ok {
					collectSchemaPropertyNames(sub, names)
				}
			}
		}
	}
}

// pruneRequiredWithoutProperties 处理「声明了 required 但自身没有 properties」的节点。
// alignRequiredWithProperties 原先只在节点自带 properties 时对齐 required，于是这类
// 节点的多余项被原样发往上游，触发 strict 校验的
// `'required' is required to be supplied and to be an array including every key in
// properties. Extra required key 'x' supplied.`
//
// 三种处置，按能拿到的证据强弱排列：
//   - 字段名藏在 allOf/anyOf/oneOf/then/else 分支里时，按分支并集裁掉无来源的项；
//     不补齐缺失项——组合语义下补齐会改变 schema 的含义。
//   - 完全找不到来源、且节点自称 object 时，required 在 additionalProperties=false
//     下永远无法被满足，整个删除。
//   - 节点带 $ref/$dynamicRef 时字段定义在别处，保持原样以免误删。
func pruneRequiredWithoutProperties(schema map[string]interface{}) {
	existing, ok := schema["required"].([]interface{})
	if !ok || len(existing) == 0 {
		return
	}
	if schemaReferencesExternalDefinition(schema) {
		return
	}
	names := make(map[string]bool)
	collectCompositionPropertyNames(schema, names)
	if len(names) == 0 {
		if schemaDeclaresObject(schema) {
			delete(schema, "required")
		}
		return
	}
	kept := make([]interface{}, 0, len(existing))
	seen := make(map[string]bool, len(existing))
	for _, item := range existing {
		name, ok := item.(string)
		if !ok || seen[name] || !names[name] {
			continue
		}
		seen[name] = true
		kept = append(kept, name)
	}
	if len(kept) == 0 {
		delete(schema, "required")
		return
	}
	schema["required"] = kept
}

func schemaDeclaresArray(schema map[string]interface{}) bool {
	switch t := schema["type"].(type) {
	case string:
		return t == "array"
	case []interface{}:
		for _, item := range t {
			if s, ok := item.(string); ok && s == "array" {
				return true
			}
		}
	}
	return false
}

func schemaDeclaresObject(schema map[string]interface{}) bool {
	switch t := schema["type"].(type) {
	case string:
		return t == "object"
	case []interface{}:
		for _, item := range t {
			if s, ok := item.(string); ok && s == "object" {
				return true
			}
		}
	}
	return false
}

// ==================== 响应翻译: Codex SSE → OpenAI SSE ====================

// UsageInfo token 使用统计
type TokenDetails struct {
	CachedTokens int `json:"cached_tokens,omitempty"`
}

type CompletionTokenDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
}

type UsageInfo struct {
	ImageInputTokens       int `json:"image_input_tokens,omitempty"`
	ImageOutputTokens      int `json:"image_output_tokens,omitempty"`
	CachedImageInputTokens int `json:"cached_image_input_tokens,omitempty"`
	PromptTokens           int `json:"prompt_tokens"`
	CompletionTokens       int `json:"completion_tokens"`
	TotalTokens            int `json:"total_tokens"`
	InputTokens            int `json:"input_tokens,omitempty"`
	OutputTokens           int `json:"output_tokens,omitempty"`
	ReasoningTokens        int `json:"reasoning_tokens,omitempty"`
	CachedTokens           int `json:"cached_tokens,omitempty"`
	// CacheWrite* 存放短、长两档缓存写入。Anthropic 为 5m/1h，OpenAI 为 30m/12h。
	CacheWriteTokens   int `json:"cache_write_tokens,omitempty"`
	CacheWrite5mTokens int `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens int `json:"cache_write_1h_tokens,omitempty"`
	// anthropicTotalApplied 标记 InputTokens 已转换为 Anthropic 总输入口径，避免重复累加。
	anthropicTotalApplied   bool
	PromptTokensDetails     *TokenDetails           `json:"prompt_tokens_details,omitempty"`
	InputTokensDetails      *TokenDetails           `json:"input_tokens_details,omitempty"`
	CompletionTokensDetails *CompletionTokenDetails `json:"completion_tokens_details,omitempty"`
}

func newUsageInfo(inputTokens, outputTokens, reasoningTokens, cachedTokens int) *UsageInfo {
	usage := &UsageInfo{
		PromptTokens:     inputTokens,
		CompletionTokens: outputTokens,
		TotalTokens:      inputTokens + outputTokens,
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		ReasoningTokens:  reasoningTokens,
		CachedTokens:     cachedTokens,
	}
	if cachedTokens > 0 {
		details := &TokenDetails{CachedTokens: cachedTokens}
		usage.PromptTokensDetails = details
		usage.InputTokensDetails = details
	}
	return usage
}

// newContentChunk 构建文本内容流式块
func newContentChunk(id, model string, created int64, content string) []byte {
	chunk := openAIStreamChunk{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
		Choices: []streamChoice{{
			Index: 0,
			Delta: &streamDelta{Content: &content},
		}},
	}
	b, _ := json.Marshal(chunk)
	return b
}

// newReasoningChunk 构建推理内容流式块。
// 同时填入 reasoning 与 reasoning_content,兼容 OpenAI/DeepSeek 两套客户端风格。
func newReasoningChunk(id, model string, created int64, reasoning string) []byte {
	chunk := openAIStreamChunk{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
		Choices: []streamChoice{{
			Index: 0,
			Delta: &streamDelta{
				Reasoning:        &reasoning,
				ReasoningContent: &reasoning,
			},
		}},
	}
	b, _ := json.Marshal(chunk)
	return b
}

func isCodexToolCallItemType(itemType string) bool {
	switch itemType {
	case "function_call", "custom_tool_call":
		return true
	default:
		return false
	}
}

func isCodexToolInputDeltaEvent(eventType string) bool {
	switch eventType {
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return true
	default:
		return false
	}
}

func isCodexToolInputDoneEvent(eventType string) bool {
	switch eventType {
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done":
		return true
	default:
		return false
	}
}

// newToolCallAnnouncementChunk 构建 tool call 首块（含 id、type、function.name）
func newToolCallAnnouncementChunk(id, model string, created int64, tcIndex int, callID, funcName string) []byte {
	chunk := openAIStreamChunk{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
		Choices: []streamChoice{{
			Index: 0,
			Delta: &streamDelta{
				Role: "assistant",
				ToolCalls: []toolCallDelta{{
					Index: tcIndex,
					ID:    callID,
					Type:  "function",
					Function: &toolCallFuncDelta{
						Name:      funcName,
						Arguments: "",
					},
				}},
			},
		}},
	}
	b, _ := json.Marshal(chunk)
	return b
}

// newToolCallDeltaChunk 构建 tool call 参数增量块
func newToolCallDeltaChunk(id, model string, created int64, tcIndex int, argsDelta string) []byte {
	chunk := openAIStreamChunk{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
		Choices: []streamChoice{{
			Index: 0,
			Delta: &streamDelta{
				ToolCalls: []toolCallDelta{{
					Index:    tcIndex,
					Function: &toolCallFuncDelta{Arguments: argsDelta},
				}},
			},
		}},
	}
	b, _ := json.Marshal(chunk)
	return b
}

// newFinalChunk 构建最终流式块（含 finish_reason 和可选 usage）。
//
// delta 必须显式带上空对象:OpenAI 官方终结块形如
// {"index":0,"delta":{},"finish_reason":"stop"},严格反序列化的客户端
// (Rust/serde 系)把 delta 当必填字段,缺失会直接报
// "missing field `delta`" 并让整轮对话失败。
func newFinalChunk(id, model string, created int64, finishReason string, usage *UsageInfo) []byte {
	return newFinalChunkWithTier(id, model, created, finishReason, usage, "")
}

// newFinalChunkWithTier 在终结块上附带上游实际 service_tier（空则省略）。
func newFinalChunkWithTier(id, model string, created int64, finishReason string, usage *UsageInfo, serviceTier string) []byte {
	chunk := openAIStreamChunk{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
		Choices: []streamChoice{{
			Index:        0,
			Delta:        &streamDelta{},
			FinishReason: &finishReason,
		}},
		Usage:       usage,
		ServiceTier: strings.TrimSpace(serviceTier),
	}
	b, _ := json.Marshal(chunk)
	return b
}

// newErrorResponse 构建错误响应
func newErrorResponse(message string, details ...json.RawMessage) []byte {
	resp := openAIErrorResponse{}
	resp.Error.Message = message
	resp.Error.Type = "upstream_error"
	if len(details) > 0 && len(details[0]) > 0 {
		resp.Error.Details = details[0]
	}
	b, _ := json.Marshal(resp)
	return b
}

// ChatStreamTranslation keeps terminal success and terminal failure distinct.
// Both end the upstream Responses stream, but only a successful completion may
// be followed by Chat Completions' [DONE] sentinel. Treating a response.failed
// as the old undifferentiated done=true result makes a failed generation look
// like a cleanly completed Chat stream to downstream clients.
type ChatStreamTranslation struct {
	Chunk    []byte
	Terminal bool
	Failed   bool
}

func newChatStreamTranslation(eventType string, chunk []byte, terminal bool) ChatStreamTranslation {
	return ChatStreamTranslation{
		Chunk:    chunk,
		Terminal: terminal,
		Failed:   terminal && eventType == "response.failed",
	}
}

// TranslateStreamChunkResult is the terminal-aware form of
// TranslateStreamChunk. Existing callers that only need the historical
// (chunk, done) pair can keep using TranslateStreamChunk.
func TranslateStreamChunkResult(eventData []byte, model string, chunkID string, created int64) ChatStreamTranslation {
	eventType := gjson.GetBytes(eventData, "type").String()
	chunk, terminal := TranslateStreamChunk(eventData, model, chunkID, created)
	return newChatStreamTranslation(eventType, chunk, terminal)
}

// TranslateStreamChunk 将 Codex SSE 数据块翻译为 OpenAI Chat Completions 流式格式（无状态）
func TranslateStreamChunk(eventData []byte, model string, chunkID string, created int64) ([]byte, bool) {
	eventType := gjson.GetBytes(eventData, "type").String()

	switch eventType {
	case "response.output_text.delta":
		delta := gjson.GetBytes(eventData, "delta").String()
		return newContentChunk(chunkID, model, created, delta), false

	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		delta := gjson.GetBytes(eventData, "delta").String()
		return newReasoningChunk(chunkID, model, created, delta), false

	case "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		return nil, false

	case "response.completed":
		usage := extractUsage(eventData)
		return newFinalChunkWithTier(chunkID, model, created, "stop", usage, gjson.GetBytes(eventData, "response.service_tier").String()), true

	// max_output_tokens 截断的正常终态：Chat 侧对应 finish_reason=length。
	case "response.incomplete":
		usage := extractUsage(eventData)
		reason := gjson.GetBytes(eventData, "response.incomplete_details.reason").String()
		return newFinalChunkWithTier(chunkID, model, created, responsesIncompleteFinishReason(eventType, reason), usage, gjson.GetBytes(eventData, "response.service_tier").String()), true

	case "response.failed":
		errMsg := gjson.GetBytes(eventData, "response.error.message").String()
		if errMsg == "" {
			errMsg = "Codex upstream error"
		}
		var details json.RawMessage
		if raw := gjson.GetBytes(eventData, "response.error.details"); raw.Exists() && raw.IsObject() {
			details = json.RawMessage(raw.Raw)
		}
		return newErrorResponse(errMsg, details), true

	case "response.content_part.done", "response.output_item.done",
		"response.created", "response.in_progress",
		"response.output_item.added", "response.content_part.added",
		"response.reasoning_summary_text.done",
		"response.reasoning.encrypted_content.delta", "response.reasoning.encrypted_content.done",
		"response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		return nil, false

	default:
		if delta := gjson.GetBytes(eventData, "delta"); delta.Exists() && delta.Type == gjson.String {
			return newContentChunk(chunkID, model, created, delta.String()), false
		}
		return nil, false
	}
}

// ==================== 有状态流式转换器（支持 Function Calling） ====================

// ToolCallResult 表示一个完整的工具调用结果
type ToolCallResult struct {
	ID        string
	Name      string
	Arguments string
	Type      string
	Namespace string
}

// StreamTranslator 有状态的流式响应翻译器，跟踪 function_call 索引映射
type StreamTranslator struct {
	Model                 string
	ChunkID               string
	Created               int64
	HasToolCalls          bool
	toolCallMap           map[string]int // Codex item.id/call_id → OpenAI tool_calls index
	toolCallOutputIndexes map[int]int    // Responses output_index → OpenAI tool_calls index
	toolCallTypes         map[int]string
	toolCallNames         map[int]string
	toolCallArguments     map[int]string
	customToolInputs      map[int]*strings.Builder
	toolCallFinalized     map[int]bool
	invalidToolArguments  error
	nextIdx               int
	// toolNameRestore 上游名 → 客户端原名（codex_tool_names.go），nil 表示无改写。
	toolNameRestore map[string]string
}

// SetToolNameRestore 注册工具名还原映射；请求侧未改写任何名字时可传 nil。
func (st *StreamTranslator) SetToolNameRestore(restore map[string]string) {
	if st == nil {
		return
	}
	st.toolNameRestore = restore
}

// NewStreamTranslator 创建流式翻译器实例
func NewStreamTranslator(chunkID, model string, created int64) *StreamTranslator {
	return &StreamTranslator{
		Model:                 model,
		ChunkID:               chunkID,
		Created:               created,
		toolCallMap:           make(map[string]int),
		toolCallOutputIndexes: make(map[int]int),
		toolCallTypes:         make(map[int]string),
		toolCallNames:         make(map[int]string),
		toolCallArguments:     make(map[int]string),
		customToolInputs:      make(map[int]*strings.Builder),
		toolCallFinalized:     make(map[int]bool),
	}
}

// Translate 将单个 Codex SSE 事件翻译为 OpenAI Chat Completions 流式格式
func (st *StreamTranslator) Translate(eventData []byte) ([]byte, bool) {
	return st.TranslateParsed(gjson.ParseBytes(eventData))
}

// TranslateParsedResult exposes whether a terminal translation represents a
// successful completion or a failure. This lets the HTTP handler terminate a
// failed stream without appending the success-only [DONE] sentinel.
func (st *StreamTranslator) TranslateParsedResult(parsed gjson.Result) ChatStreamTranslation {
	chunk, terminal := st.TranslateParsed(parsed)
	result := newChatStreamTranslation(parsed.Get("type").String(), chunk, terminal)
	if terminal && st.invalidToolArguments != nil {
		result.Failed = true
	}
	return result
}

// ToolArgumentsError reports an upstream protocol failure detected while
// rebuilding a streamed ordinary function call. The handler uses this to make
// the failure retryable before any private buffered attempt is committed.
func (st *StreamTranslator) ToolArgumentsError() error {
	if st == nil {
		return nil
	}
	return st.invalidToolArguments
}

func (st *StreamTranslator) toolCallIndex(parsed gjson.Result) (int, bool) {
	itemID := parsed.Get("item_id").String()
	if itemID == "" {
		itemID = parsed.Get("call_id").String()
	}
	if itemID == "" {
		itemID = parsed.Get("item.id").String()
	}
	if itemID == "" {
		itemID = parsed.Get("item.call_id").String()
	}
	if itemID != "" {
		if idx, ok := st.toolCallMap[itemID]; ok {
			return idx, true
		}
	}
	if outputIndex := parsed.Get("output_index"); outputIndex.Exists() {
		idx, ok := st.toolCallOutputIndexes[int(outputIndex.Int())]
		return idx, ok
	}
	return 0, false
}

func (st *StreamTranslator) failToolArguments(idx int, reason string) ([]byte, bool) {
	if st.invalidToolArguments == nil {
		name := strings.TrimSpace(st.toolCallNames[idx])
		if name == "" {
			name = "unknown"
		}
		if st.toolCallTypes[idx] == "custom_tool_call" {
			st.invalidToolArguments = fmt.Errorf("upstream custom tool call %q input %s", name, reason)
		} else {
			st.invalidToolArguments = fmt.Errorf("upstream function call %q arguments %s", name, reason)
		}
	}
	return newErrorResponse(st.invalidToolArguments.Error()), true
}

// finalizeOrdinaryToolArguments reconciles streamed deltas with the canonical
// arguments carried by the done item. A canonical suffix may be emitted when a
// provider omitted the final delta; divergent or invalid JSON fails the attempt
// instead of producing a completed poisoned tool call.
func (st *StreamTranslator) finalizeOrdinaryToolArguments(idx int, finalArguments string) ([]byte, bool) {
	current := st.toolCallArguments[idx]
	candidate := finalArguments
	if strings.TrimSpace(candidate) == "" && current != "" {
		candidate = current
	}
	normalized, valid := normalizeOrdinaryFunctionCallArguments(candidate)
	if !valid {
		return st.failToolArguments(idx, "contain invalid JSON")
	}
	if current == normalized {
		st.toolCallFinalized[idx] = true
		return nil, false
	}
	if !strings.HasPrefix(normalized, current) {
		return st.failToolArguments(idx, "do not match the streamed deltas")
	}
	st.toolCallArguments[idx] = normalized
	st.toolCallFinalized[idx] = true
	return newToolCallDeltaChunk(st.ChunkID, st.Model, st.Created, idx, normalized[len(current):]), false
}

func isOutputTokenLimitTerminal(event gjson.Result) bool {
	return event.Get("type").String() == "response.incomplete" &&
		event.Get("response.incomplete_details.reason").String() == "max_output_tokens"
}

func (st *StreamTranslator) validateTerminalFunctionCalls(parsed gjson.Result) {
	if st.invalidToolArguments != nil {
		return
	}
	atLimit := isOutputTokenLimitTerminal(parsed)
	output := parsed.Get("response.output")
	if output.IsArray() {
		output.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() != "function_call" {
				return true
			}
			if atLimit && item.Get("status").String() != "completed" {
				return true
			}
			if _, valid := normalizeOrdinaryFunctionCallArguments(item.Get("arguments").String()); !valid {
				name := strings.TrimSpace(item.Get("name").String())
				if name == "" {
					name = "unknown"
				}
				st.invalidToolArguments = fmt.Errorf("upstream function call %q arguments contain invalid JSON", name)
				return false
			}
			return true
		})
	}
	// A length stop can leave an open call midway through a JSON argument.
	// Explicit done events already validated the calls that actually finished.
	if st.invalidToolArguments != nil || atLimit {
		return
	}
	for idx, itemType := range st.toolCallTypes {
		if itemType != "function_call" || st.toolCallFinalized[idx] {
			continue
		}
		if _, valid := normalizeOrdinaryFunctionCallArguments(st.toolCallArguments[idx]); !valid {
			_, _ = st.failToolArguments(idx, "contain invalid JSON")
			return
		}
	}
}

// TranslateParsed 将已解析的 Codex SSE 事件翻译为 OpenAI Chat Completions 流式格式。
func (st *StreamTranslator) TranslateParsed(parsed gjson.Result) ([]byte, bool) {
	eventType := parsed.Get("type").String()

	switch eventType {
	case "response.output_text.delta":
		delta := parsed.Get("delta").String()
		return newContentChunk(st.ChunkID, st.Model, st.Created, delta), false

	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		delta := parsed.Get("delta").String()
		return newReasoningChunk(st.ChunkID, st.Model, st.Created, delta), false

	case "response.output_item.added":
		itemType := parsed.Get("item.type").String()
		if !isCodexToolCallItemType(itemType) {
			return nil, false
		}
		callID := parsed.Get("item.call_id").String()
		if callID == "" {
			callID = parsed.Get("item.id").String()
		}
		name := restoreCodexToolName(st.toolNameRestore, parsed.Get("item.name").String())
		itemID := parsed.Get("item.id").String()
		if itemID == "" {
			itemID = callID
		}

		tcIdx := st.nextIdx
		st.toolCallMap[itemID] = tcIdx
		if callID != "" && callID != itemID {
			st.toolCallMap[callID] = tcIdx
		}
		if outputIndex := parsed.Get("output_index"); outputIndex.Exists() {
			st.toolCallOutputIndexes[int(outputIndex.Int())] = tcIdx
		}
		st.nextIdx++
		st.HasToolCalls = true
		st.toolCallTypes[tcIdx] = itemType
		st.toolCallNames[tcIdx] = name

		if itemType == "custom_tool_call" {
			return newCustomToolChunk(st.ChunkID, st.Model, st.Created, tcIdx, callID, name, "", parsed.Get("item.namespace").String()), false
		}
		return newToolCallAnnouncementChunk(st.ChunkID, st.Model, st.Created, tcIdx, callID, name), false

	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		tcIdx, ok := st.toolCallIndex(parsed)
		if !ok {
			return nil, false
		}
		delta := parsed.Get("delta").String()
		if st.toolCallTypes[tcIdx] == "custom_tool_call" {
			return st.appendCustomToolInput(tcIdx, delta)
		}
		if eventType == "response.function_call_arguments.delta" && st.toolCallTypes[tcIdx] == "function_call" {
			if st.toolCallFinalized[tcIdx] {
				return st.failToolArguments(tcIdx, "continued after the done event")
			}
			st.toolCallArguments[tcIdx] += delta
		}
		return newToolCallDeltaChunk(st.ChunkID, st.Model, st.Created, tcIdx, delta), false

	case "response.function_call_arguments.done":
		tcIdx, ok := st.toolCallIndex(parsed)
		if !ok || st.toolCallTypes[tcIdx] != "function_call" {
			return nil, false
		}
		return st.finalizeOrdinaryToolArguments(tcIdx, parsed.Get("arguments").String())

	case "response.custom_tool_call_input.done":
		tcIdx, ok := st.toolCallIndex(parsed)
		if !ok || st.toolCallTypes[tcIdx] != "custom_tool_call" {
			return nil, false
		}
		return st.finalizeCustomToolInput(tcIdx, parsed.Get("input"))

	case "response.output_item.done":
		if parsed.Get("item.type").String() == "custom_tool_call" {
			if idx, ok := st.toolCallIndex(parsed); ok {
				return st.finalizeCustomToolInput(idx, parsed.Get("item.input"))
			}
		}
		if parsed.Get("item.type").String() != "function_call" {
			return nil, false
		}
		tcIdx, ok := st.toolCallIndex(parsed)
		if !ok {
			return nil, false
		}
		return st.finalizeOrdinaryToolArguments(tcIdx, parsed.Get("item.arguments").String())

	case "response.completed", "response.incomplete":
		st.validateTerminalFunctionCalls(parsed)
		if st.invalidToolArguments != nil {
			return newErrorResponse(st.invalidToolArguments.Error()), true
		}
		usage := extractUsageFromResult(parsed.Get("response.usage"))
		finishReason := "stop"
		if st.HasToolCalls {
			finishReason = "tool_calls"
		}
		// 截断态覆盖推导值：stop / tool_calls 会把半截输出说成正常收尾。
		if override := responsesIncompleteFinishReason(eventType, parsed.Get("response.incomplete_details.reason").String()); override != "" {
			finishReason = override
		}
		return newFinalChunkWithTier(st.ChunkID, st.Model, st.Created, finishReason, usage, parsed.Get("response.service_tier").String()), true

	case "response.failed":
		errMsg := parsed.Get("response.error.message").String()
		if errMsg == "" {
			errMsg = "Codex upstream error"
		}
		var details json.RawMessage
		if raw := parsed.Get("response.error.details"); raw.Exists() && raw.IsObject() {
			details = json.RawMessage(raw.Raw)
		}
		return newErrorResponse(errMsg, details), true

	case "response.content_part.done",
		"response.created", "response.in_progress",
		"response.content_part.added",
		"response.reasoning_summary_text.done",
		"response.reasoning.encrypted_content.delta", "response.reasoning.encrypted_content.done",
		"response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		return nil, false

	default:
		if delta := parsed.Get("delta"); delta.Exists() && delta.Type == gjson.String {
			return newContentChunk(st.ChunkID, st.Model, st.Created, delta.String()), false
		}
		return nil, false
	}
}

// ==================== 非流式响应翻译 ====================

// TranslateCompactResponse 将 Codex 非流式响应转换为 OpenAI 格式
func TranslateCompactResponse(responseData []byte, model string, id string) []byte {
	var outputText, reasoningText string
	output := gjson.GetBytes(responseData, "output")
	if output.IsArray() {
		output.ForEach(func(_, item gjson.Result) bool {
			switch item.Get("type").String() {
			case "message":
				content := item.Get("content")
				if content.IsArray() {
					content.ForEach(func(_, part gjson.Result) bool {
						if part.Get("type").String() == "output_text" {
							outputText += part.Get("text").String()
						}
						return true
					})
				}
			case "reasoning":
				// Codex 在 response.output 里把思考过程作为 reasoning item,
				// content/summary 数组下每个元素是 {type, text} 形式。
				summary := item.Get("summary")
				if summary.IsArray() {
					summary.ForEach(func(_, part gjson.Result) bool {
						reasoningText += part.Get("text").String()
						return true
					})
				}
				content := item.Get("content")
				if content.IsArray() {
					content.ForEach(func(_, part gjson.Result) bool {
						reasoningText += part.Get("text").String()
						return true
					})
				}
			}
			return true
		})
	}

	usage := extractUsage(responseData)

	msg := compactMessage{
		Role:    "assistant",
		Content: &outputText,
	}
	if reasoningText != "" {
		r := reasoningText
		msg.Reasoning = &r
		msg.ReasoningContent = &r
	}

	resp := openAICompactResponse{
		ID:     id,
		Object: "chat.completion",
		Model:  model,
		Choices: []compactChoice{{
			Index:        0,
			Message:      msg,
			FinishReason: "stop",
		}},
		Usage: usage,
	}
	b, _ := json.Marshal(resp)
	return b
}

// BuildCompactResponse 构建非流式完整响应（供 handler.go 调用，替代内联 sjson）
// 当有 toolCalls 且 content 为空时，content 输出为 JSON null
// reasoning 为思考过程拼接文本,空字符串时 reasoning / reasoning_content 字段被省略。
func BuildCompactResponse(id, model string, created int64, content, reasoning string, toolCalls []ToolCallResult, usage *UsageInfo) []byte {
	return BuildCompactResponseWithFinishReason(id, model, created, content, reasoning, toolCalls, usage, "")
}

// BuildCompactResponseWithFinishReason 同上，额外允许调用方覆盖 finish_reason。
// 上游按 max_output_tokens 截断时终态是 response.incomplete，推导值 stop /
// tool_calls 会把截断响应说成正常收尾，需要覆盖成 length。空串表示不覆盖。
func BuildCompactResponseWithFinishReason(id, model string, created int64, content, reasoning string, toolCalls []ToolCallResult, usage *UsageInfo, finishReasonOverride string) []byte {
	return BuildCompactChatResponse(id, model, created, content, reasoning, toolCalls, usage, finishReasonOverride, "")
}

// BuildCompactChatResponse 在 BuildCompactResponseWithFinishReason 基础上附带上游
// 实际 service_tier（空则省略）。
func BuildCompactChatResponse(id, model string, created int64, content, reasoning string, toolCalls []ToolCallResult, usage *UsageInfo, finishReasonOverride string, serviceTier string) []byte {
	finishReason := "stop"
	msg := compactMessage{
		Role:    "assistant",
		Content: &content,
	}
	if reasoning != "" {
		r := reasoning
		msg.Reasoning = &r
		msg.ReasoningContent = &r
	}

	if len(toolCalls) > 0 {
		finishReason = "tool_calls"
		if content == "" {
			msg.Content = nil // JSON null
		}
		msg.ToolCalls = make([]compactToolCallOut, len(toolCalls))
		for i, tc := range toolCalls {
			msg.ToolCalls[i] = compactToolCallOut{
				ID:   tc.ID,
				Type: "function",
			}
			msg.ToolCalls[i].Namespace = tc.Namespace
			if tc.Type == "custom_tool_call" || tc.Type == "custom" {
				msg.ToolCalls[i].Type = "custom"
				msg.ToolCalls[i].Custom = &customToolCallData{Name: tc.Name, Input: tc.Arguments}
			} else {
				msg.ToolCalls[i].Function = &toolCallFuncDelta{Name: tc.Name, Arguments: tc.Arguments}
			}
		}
	}
	if finishReasonOverride != "" {
		finishReason = finishReasonOverride
	}

	resp := openAICompactResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: created,
		Model:   model,
		Choices: []compactChoice{{
			Index:        0,
			Message:      msg,
			FinishReason: finishReason,
		}},
		Usage:       usage,
		ServiceTier: strings.TrimSpace(serviceTier),
	}
	b, _ := json.Marshal(resp)
	return b
}

// ==================== 公共工具函数 ====================

// extractUsage 从 response.completed 事件提取 usage
func extractUsage(eventData []byte) *UsageInfo {
	return extractUsageFromResult(gjson.GetBytes(eventData, "response.usage"))
}

// extractUsageFromResult 从已解析的 gjson.Result 提取 usage（避免重复解析）
func extractUsageFromResult(usage gjson.Result) *UsageInfo {
	if !usage.Exists() {
		return nil
	}
	inputTokens := int(usage.Get("input_tokens").Int())
	outputTokens := int(usage.Get("output_tokens").Int())
	reasoning := usage.Get("output_tokens_details.reasoning_tokens")
	cachedTokens := int(usage.Get("input_tokens_details.cached_tokens").Int())
	result := newUsageInfo(inputTokens, outputTokens, int(reasoning.Int()), cachedTokens)
	if reasoning.Type == gjson.Number && reasoning.Num >= 0 {
		result.CompletionTokensDetails = &CompletionTokenDetails{ReasoningTokens: result.ReasoningTokens}
	}
	if total := usage.Get("total_tokens"); total.Type == gjson.Number {
		result.TotalTokens = max(result.TotalTokens, int(total.Int()))
	}
	result.ImageInputTokens = min(max(0, int(usage.Get("input_tokens_details.image_tokens").Int())), max(0, inputTokens))
	result.ImageOutputTokens = min(max(0, int(usage.Get("output_tokens_details.image_tokens").Int())), max(0, outputTokens))
	result.CachedImageInputTokens = min(max(0, int(usage.Get("input_tokens_details.cached_tokens_details.image_tokens").Int())), min(result.ImageInputTokens, max(0, cachedTokens)))
	// OpenAI Responses 的缓存写入按保留时长拆分（GPT-6.2 起）：
	// ttl_30m_tokens → 短保留（5m 槽）、ttl_12h_tokens → 长保留（1h 槽）。
	// Anthropic 的 cache_creation 细分走 claude_usage_semantics 路径，互不影响。
	write30m := int(usage.Get("input_tokens_details.cache_write_tokens_details.ttl_30m_tokens").Int())
	write12h := int(usage.Get("input_tokens_details.cache_write_tokens_details.ttl_12h_tokens").Int())
	result.CacheWrite5mTokens = write30m
	result.CacheWrite1hTokens = write12h
	result.CacheWriteTokens = write30m + write12h
	return result
}

// ExtractToolCallsFromOutputValidated validates finished function calls. At a
// token limit, Chat carries unfinished argument strings alongside finish_reason=length.
func ExtractToolCallsFromOutputValidated(eventData []byte) ([]ToolCallResult, error) {
	var toolCalls []ToolCallResult
	output := gjson.GetBytes(eventData, "response.output")
	if !output.IsArray() {
		return nil, nil
	}
	atLimit := isOutputTokenLimitTerminal(jsonbody.View(eventData))
	var validationErr error
	output.ForEach(func(_, item gjson.Result) bool {
		itemType := item.Get("type").String()
		if isCodexToolCallItemType(itemType) {
			callID := item.Get("call_id").String()
			if callID == "" {
				callID = item.Get("id").String()
			}
			arguments := item.Get("arguments").String()
			if itemType == "custom_tool_call" {
				arguments = item.Get("input").String()
			} else if !atLimit || item.Get("status").String() == "completed" {
				normalized, valid := normalizeOrdinaryFunctionCallArguments(arguments)
				if !valid {
					name := strings.TrimSpace(item.Get("name").String())
					if name == "" {
						name = "unknown"
					}
					validationErr = fmt.Errorf("upstream function call %q arguments contain invalid JSON", name)
					return false
				}
				arguments = normalized
			}
			toolCalls = append(toolCalls, ToolCallResult{
				ID:        callID,
				Type:      itemType,
				Namespace: item.Get("namespace").String(),
				Name:      item.Get("name").String(),
				Arguments: arguments,
			})
		}
		return true
	})
	if validationErr != nil {
		return nil, validationErr
	}
	return toolCalls, nil
}

// ExtractToolCallsFromOutput preserves the historical convenience API. New
// response paths should use ExtractToolCallsFromOutputValidated so malformed
// upstream output becomes an explicit failed attempt rather than disappearing.
func ExtractToolCallsFromOutput(eventData []byte) []ToolCallResult {
	toolCalls, _ := ExtractToolCallsFromOutputValidated(eventData)
	return toolCalls
}

func malformedToolArgumentsFailurePayload(err error) []byte {
	message := "upstream function call arguments contain invalid JSON"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		message = err.Error()
	}
	payload := map[string]any{
		"type": "response.failed",
		"response": map[string]any{
			"created_at": time.Now().Unix(),
			"status":     "failed",
			"error": map[string]any{
				"code":        "bad_gateway",
				"type":        "upstream_protocol_error",
				"status_code": http.StatusBadGateway,
				"message":     message,
			},
		},
	}
	encoded, _ := json.Marshal(payload)
	return encoded
}

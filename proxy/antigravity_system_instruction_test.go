package proxy

import (
	"strings"
	"testing"
)

const antigravitySystemInstructionTestBody = `{"model":"gemini-3.8-flash","instructions":"You are Claude Code, Anthropic's official CLI for Claude. Be concise.","input":"hello"}`

func antigravitySystemInstructionTestRequest(t *testing.T, body string) map[string]any {
	t.Helper()
	payload, err := responsesToGeminiInternal([]byte(body), "project", "gemini-3.8-flash")
	if err != nil {
		t.Fatalf("responsesToGeminiInternal: %v", err)
	}
	request, ok := payload["request"].(map[string]any)
	if !ok {
		t.Fatalf("payload has no request envelope: %v", payload)
	}
	return request
}

func antigravityFirstUserParts(t *testing.T, request map[string]any) []any {
	t.Helper()
	contents, _ := request["contents"].([]any)
	if len(contents) == 0 {
		t.Fatal("contents is empty")
	}
	first, _ := contents[0].(map[string]any)
	if role, _ := first["role"].(string); role != "user" {
		t.Fatalf("first content role = %q, want user", role)
	}
	parts, _ := first["parts"].([]any)
	return parts
}

func TestAntigravitySystemInstructionDefaultKeepsSystemInstruction(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	request := antigravitySystemInstructionTestRequest(t, antigravitySystemInstructionTestBody)
	system, ok := request["systemInstruction"].(map[string]any)
	if !ok {
		t.Fatalf("default mode must keep systemInstruction, request=%v", request)
	}
	parts, _ := system["parts"].([]any)
	if len(parts) != 1 {
		t.Fatalf("systemInstruction parts = %d, want 1", len(parts))
	}
	text, _ := parts[0].(map[string]any)["text"].(string)
	if text == "" {
		t.Fatal("default systemInstruction is empty")
	}
	if userParts := antigravityFirstUserParts(t, request); len(userParts) != 1 {
		t.Fatalf("default first user turn parts = %d, want 1", len(userParts))
	}
}

func TestAntigravitySystemInstructionUserTurnMode(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	request := antigravitySystemInstructionTestRequest(t, antigravitySystemInstructionTestBody)
	if _, ok := request["systemInstruction"]; ok {
		t.Fatal("user mode must not send systemInstruction")
	}
	userParts := antigravityFirstUserParts(t, request)
	if len(userParts) < 2 {
		t.Fatalf("first user turn parts = %d, want at least 2", len(userParts))
	}
	systemText, _ := userParts[0].(map[string]any)["text"].(string)
	if strings.TrimSpace(systemText) == "" {
		t.Fatal("moved system prompt is empty")
	}
}

func TestAntigravitySystemInstructionUserTurnWithoutSystem(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	request := antigravitySystemInstructionTestRequest(t, `{"model":"gemini-3.8-flash","input":"hello"}`)
	if _, ok := request["systemInstruction"]; ok {
		t.Fatal("no system prompt should produce no systemInstruction")
	}
	if parts := antigravityFirstUserParts(t, request); len(parts) != 1 {
		t.Fatalf("first user turn parts = %d, want 1", len(parts))
	}
}

func TestAntigravitySystemInstructionNeutralizesBeforeObfuscation(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	request := antigravitySystemInstructionTestRequest(t, `{"model":"gemini-3.8-flash","instructions":"You are a Claude agent, built on Anthropic's Claude Agent SDK.","input":"hello"}`)
	userParts := antigravityFirstUserParts(t, request)
	if len(userParts) < 2 {
		t.Fatalf("first user turn parts = %d, want at least 2", len(userParts))
	}
	text, _ := userParts[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "Claude") || strings.Contains(text, "\u200B") {
		t.Fatalf("identity sentence was not neutralized before obfuscation: %q", text)
	}
	if !strings.Contains(text, "You are an AI agent.") {
		t.Fatalf("neutralized identity missing: %q", text)
	}
}

func TestAntigravitySystemInstructionKeepsIdentityInsideCodeBlocks(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	identity := "You are a Claude agent, built on Anthropic's Claude Agent SDK."
	body := `{"model":"gemini-3.8-flash","instructions":"` + identity + `\n\n` + "```" + `\n` + identity + `\n` + "```" + `","input":"hello"}`
	request := antigravitySystemInstructionTestRequest(t, body)
	userParts := antigravityFirstUserParts(t, request)
	if len(userParts) < 2 {
		t.Fatalf("first user turn parts = %d, want at least 2", len(userParts))
	}
	text, _ := userParts[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "You are an AI agent.") {
		t.Fatalf("identity outside the code block was not neutralized: %q", text)
	}
	if !strings.Contains(text, identity) {
		t.Fatalf("identity inside the fenced code block was rewritten: %q", text)
	}
	if strings.Contains(text, "\u200B") {
		t.Fatalf("code block content was obfuscated: %q", text)
	}
}

func TestAntigravitySystemInstructionSessionSeedIgnoresMovedSystemPrompt(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	body := func(input string) string {
		return `{"model":"gemini-3.8-flash","instructions":"You are an AI agent.","input":"` + input + `"}`
	}
	alpha := antigravitySystemInstructionTestRequest(t, body("alpha"))
	beta := antigravitySystemInstructionTestRequest(t, body("beta"))
	if alpha["sessionId"] == beta["sessionId"] {
		t.Fatalf("unrelated conversations share session id %v", alpha["sessionId"])
	}
}

func TestAntigravityNeutralizeClaudeIdentity(t *testing.T) {
	cases := []string{
		"You are Claude Code, Anthropic's official CLI for Claude.",
		"You are Claude Code, Anthropic's official CLI for Claude, running within the Claude Agent SDK.",
		"You are a Claude agent, built on Anthropic's Claude Agent SDK.",
	}
	for _, input := range cases {
		got := antigravityNeutralizeClaudeIdentity(input)
		if got != "You are an AI agent." {
			t.Fatalf("neutralize(%q) = %q, want %q", input, got, "You are an AI agent.")
		}
	}
}

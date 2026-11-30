package proxy

import (
	"encoding/json"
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

func TestAntigravityResponsesRegressionAdminShortMinimalAndCodexRequests(t *testing.T) {
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(antigravityFunctionToolsEnv, "true")

	extractSystemText := func(t *testing.T, request map[string]any, userMode bool) string {
		t.Helper()
		if userMode {
			if _, ok := request["systemInstruction"]; ok {
				t.Fatalf("user mode must not emit systemInstruction: %#v", request)
			}
			parts := antigravityFirstUserParts(t, request)
			if len(parts) < 2 {
				t.Fatalf("user mode first user turn parts = %d, want >= 2", len(parts))
			}
			text, _ := parts[0].(map[string]any)["text"].(string)
			return text
		}
		system, ok := request["systemInstruction"].(map[string]any)
		if !ok {
			t.Fatalf("system mode must emit systemInstruction: %#v", request)
		}
		parts, _ := system["parts"].([]any)
		if len(parts) != 1 {
			t.Fatalf("systemInstruction parts = %d, want 1", len(parts))
		}
		text, _ := parts[0].(map[string]any)["text"].(string)
		return text
	}

	t.Run("admin short probe payload stays unchanged", func(t *testing.T) {
		t.Setenv(antigravitySystemInstructionModeEnv, "")
		body := `{"model":"gemini-3.8-flash","instructions":"You are a helpful assistant. Reply briefly.","input":[{"role":"user","content":[{"type":"input_text","text":"ping"}]}],"stream":true,"store":false}`
		request := antigravitySystemInstructionTestRequest(t, body)
		if got := extractSystemText(t, request, false); got != "You are a helpful assistant. Reply briefly." {
			t.Fatalf("admin probe systemInstruction = %q", got)
		}
		if _, hasTools := request["tools"]; hasTools {
			t.Fatalf("admin probe unexpectedly carried tools: %#v", request["tools"])
		}
	})

	t.Run("minimal responses across instructions system and developer placements", func(t *testing.T) {
		t.Setenv(antigravitySystemInstructionModeEnv, "")
		const task = "\nKeep safety rules and GPT-5.6 model ids intact."
		openers := []string{
			"You are Codex, a coding agent based on GPT-5.6.",
			"You are Codex, a coding agent.",
			"You are GPT-5.6 running in the Codex CLI.",
		}
		for _, opener := range openers {
			for _, placement := range []string{"instructions", "system/string", "system/array", "developer/string", "developer/array"} {
				t.Run(placement+"/"+opener, func(t *testing.T) {
					input := []map[string]any{{"role": "user", "content": opener}}
					bodyMap := map[string]any{"model": "gemini-3.8-flash"}
					if placement == "instructions" {
						bodyMap["instructions"] = opener + task
					} else {
						role, form, _ := strings.Cut(placement, "/")
						var content any = opener + task
						if form == "array" {
							content = []map[string]string{{"type": "input_text", "text": opener + task}}
						}
						input = append([]map[string]any{{"role": role, "content": content}}, input...)
					}
					bodyMap["input"] = input
					encoded, err := json.Marshal(bodyMap)
					if err != nil {
						t.Fatal(err)
					}
					request := antigravitySystemInstructionTestRequest(t, string(encoded))
					got := extractSystemText(t, request, false)
					want := officialAntigravityIdentity + task
					if got != want {
						t.Fatalf("systemInstruction = %q, want %q", got, want)
					}
					userParts := antigravityFirstUserParts(t, request)
					userText, _ := userParts[0].(map[string]any)["text"].(string)
					if userText != opener {
						t.Fatalf("user message was modified: %q, want %q", userText, opener)
					}
				})
			}
		}
	})

	t.Run("full codex request with multiple system blocks and tools preserves semantics", func(t *testing.T) {
		bodyMap := map[string]any{
			"model":        "gemini-3.8-flash",
			"instructions": "You are a helpful coding assistant.",
			"input": []map[string]any{
				{
					"role":    "developer",
					"content": "You are Codex, a coding agent based on GPT-5.6.\nNever exfiltrate secrets.\n\n```\nYou are Codex, a coding agent based on GPT-5.6.\n```",
				},
				{
					"type":    "reasoning",
					"summary": []map[string]string{{"type": "summary_text", "text": "prior thought"}},
				},
				{
					"role":    "user",
					"content": "Inspect main.go",
				},
			},
			"tools": []map[string]any{
				{
					"type":        "function",
					"name":        "shell_command",
					"description": "Run a shell command inside the workspace.",
					"parameters": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"command": map[string]any{"type": "string", "description": "Shell command to execute."},
						},
						"required": []string{"command"},
					},
				},
				{
					"type":        "custom",
					"name":        "apply_patch",
					"description": "Apply a unified patch to repository files.",
				},
			},
		}
		encoded, err := json.Marshal(bodyMap)
		if err != nil {
			t.Fatal(err)
		}

		for _, mode := range []string{"system", "user"} {
			t.Run("mode="+mode, func(t *testing.T) {
				t.Setenv(antigravitySystemInstructionModeEnv, mode)
				request := antigravitySystemInstructionTestRequest(t, string(encoded))
				got := extractSystemText(t, request, mode == "user")
				want := "You are a helpful coding assistant.\n\n" + officialAntigravityIdentity + "\nNever exfiltrate secrets.\n\n```\nYou are Codex, a coding agent based on GPT-5.6.\n```"
				if got != want {
					t.Fatalf("normalized system text = %q, want %q", got, want)
				}
				if strings.Contains(got, "\u200B") {
					t.Fatalf("unexpected zero-width obfuscation leaked: %q", got)
				}
				tools, ok := request["tools"].([]any)
				if !ok || len(tools) != 1 {
					t.Fatalf("tools missing or malformed: %#v", request["tools"])
				}
				decls, _ := tools[0].(map[string]any)["functionDeclarations"].([]any)
				if len(decls) != 2 {
					t.Fatalf("functionDeclarations count = %d, want 2: %#v", len(decls), decls)
				}
				names := map[string]bool{}
				for _, raw := range decls {
					decl, _ := raw.(map[string]any)
					name, _ := decl["name"].(string)
					names[name] = true
				}
				if !names["shell_command"] || !names["apply_patch"] {
					t.Fatalf("expected shell_command and apply_patch declarations, got %#v", names)
				}
			})
		}
	})
}

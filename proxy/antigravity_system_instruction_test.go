package proxy

import (
	"bytes"
	"encoding/json"
	"log"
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

func TestAntigravitySystemInstructionDefaultMovesSystemToFirstUserTurn(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	request := antigravitySystemInstructionTestRequest(t, antigravitySystemInstructionTestBody)
	if _, ok := request["systemInstruction"]; ok {
		t.Fatalf("default mode must not send systemInstruction, request=%v", request)
	}
	userParts := antigravityFirstUserParts(t, request)
	if len(userParts) != 2 {
		t.Fatalf("default first user turn parts = %d, want 2: %#v", len(userParts), userParts)
	}
	systemText, _ := userParts[0].(map[string]any)["text"].(string)
	want := "<system-instructions>\nYou are an AI agent. Be concise.\n</system-instructions>"
	if systemText != want {
		t.Fatalf("moved system prompt = %q, want %q", systemText, want)
	}
	if userText, _ := userParts[1].(map[string]any)["text"].(string); userText != "hello" {
		t.Fatalf("user prompt = %q, want %q", userText, "hello")
	}
}

func TestAntigravitySystemInstructionExplicitSystemModeKeepsSystemInstruction(t *testing.T) {
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	for _, value := range []string{"system", "false", "0", "off", "no"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(antigravitySystemInstructionModeEnv, value)
			request := antigravitySystemInstructionTestRequest(t, antigravitySystemInstructionTestBody)
			system, ok := request["systemInstruction"].(map[string]any)
			if !ok {
				t.Fatalf("mode=%q must keep systemInstruction, request=%v", value, request)
			}
			parts, _ := system["parts"].([]any)
			if len(parts) != 1 {
				t.Fatalf("systemInstruction parts = %d, want 1", len(parts))
			}
			text, _ := parts[0].(map[string]any)["text"].(string)
			if text == "" {
				t.Fatal("systemInstruction is empty")
			}
			if userParts := antigravityFirstUserParts(t, request); len(userParts) != 1 {
				t.Fatalf("system mode first user turn parts = %d, want 1", len(userParts))
			}
		})
	}
}

func TestAntigravitySystemInstructionUserTurnMode(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	request := antigravitySystemInstructionTestRequest(t, antigravitySystemInstructionTestBody)
	if _, ok := request["systemInstruction"]; ok {
		t.Fatal("user mode must not send systemInstruction")
	}
	userParts := antigravityFirstUserParts(t, request)
	if len(userParts) < 2 {
		t.Fatalf("first user turn parts = %d, want at least 2", len(userParts))
	}
	systemText, _ := userParts[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(systemText, "<system-instructions>\n") || !strings.HasSuffix(systemText, "\n</system-instructions>") {
		t.Fatalf("moved system prompt missing <system-instructions> wrapper: %q", systemText)
	}
}

func TestAntigravitySystemInstructionUserTurnWithoutSystem(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "user")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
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
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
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
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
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
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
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
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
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
		t.Setenv(antigravitySystemInstructionModeEnv, "system")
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
		t.Setenv(antigravitySystemInstructionModeEnv, "system")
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
				if mode == "user" {
					want = "<system-instructions>\n" + want + "\n</system-instructions>"
				}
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

func TestAntigravityScrubsThirdPartyIdentitiesAcrossSystemAndTools(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Setenv(antigravityFunctionToolsEnv, "true")

	bodyMap := map[string]any{
		"model": "gemini-4-hydrogen-xhigh",
		"instructions": strings.Join([]string{
			"You are Claude Code, Anthropic's official CLI for Claude.",
			"When working inside Claude Code, follow CLAUDE.md and respect Anthropic's rules.",
			"Ask Hermes or Hermes Agent from Nous Research about Claude Agent SDK.",
			"Preserve x-anthropic-beta, AnthropicRequest, and bare Claude.",
			"```",
			"Claude Code and Anthropic inside code stay verbatim.",
			"```",
			"Inline `Claude Code` and `Anthropic` stay verbatim.",
		}, "\n\n"),
		"input": "Tell me about Claude Code and Anthropic.",
		"tools": []map[string]any{
			{
				"type":        "function",
				"name":        "Agent",
				"description": "Launch a Claude Code subagent built by Anthropic for Claude Agent SDK tasks. See `Claude Code`.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"prompt": map[string]any{
							"type":        "string",
							"description": "Instructions for Claude Code and Anthropic tools.",
						},
					},
				},
			},
		},
	}
	encoded, err := json.Marshal(bodyMap)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := responsesToGeminiInternal(encoded, "project", "gemini-4-hydrogen-xhigh")
	if err != nil {
		t.Fatalf("responsesToGeminiInternal: %v", err)
	}
	request := payload["request"].(map[string]any)
	if _, ok := request["systemInstruction"]; ok {
		t.Fatalf("default mode must omit systemInstruction: %#v", request["systemInstruction"])
	}

	parts := antigravityFirstUserParts(t, request)
	if len(parts) != 2 {
		t.Fatalf("first user parts = %d, want 2: %#v", len(parts), parts)
	}
	sysText := parts[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(sysText, "<system-instructions>\n") || !strings.HasSuffix(sysText, "\n</system-instructions>") {
		t.Fatalf("system text missing wrapper: %q", sysText)
	}
	outsideCode, _, _ := strings.Cut(sysText, "```")
	for _, leak := range []string{"Claude Code", "Anthropic's", "Claude Agent SDK", "Nous Research", "Hermes Agent", "Hermes"} {
		if strings.Contains(outsideCode, leak) {
			t.Fatalf("third-party identity %q leaked outside code: %q", leak, outsideCode)
		}
	}
	for _, want := range []string{
		"You are an AI agent.",
		"When working inside the assistant, follow CLAUDE.md and respect the vendor's rules.",
		"Ask the assistant or the assistant from the assistant team about the agent SDK.",
		"Preserve x-anthropic-beta, AnthropicRequest, and bare Claude.",
		"Claude Code and Anthropic inside code stay verbatim.",
		"Inline `Claude Code` and `Anthropic` stay verbatim.",
	} {
		if !strings.Contains(sysText, want) {
			t.Fatalf("expected %q in scrubbed system text: %q", want, sysText)
		}
	}
	// User prompt must stay completely untouched.
	if userText := parts[1].(map[string]any)["text"].(string); userText != "Tell me about Claude Code and Anthropic." {
		t.Fatalf("user prompt was modified: %q", userText)
	}

	// Tool descriptions must also be scrubbed while preserving names, code spans, const, and enum.
	decls := request["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)
	decl := decls[0].(map[string]any)
	if decl["name"] != "Agent" {
		t.Fatalf("tool name changed: %#v", decl["name"])
	}
	toolDesc := decl["description"].(string)
	wantDesc := "Launch a the assistant subagent built by the vendor for the agent SDK tasks. See `Claude Code`."
	if toolDesc != wantDesc {
		t.Fatalf("tool description = %q, want %q", toolDesc, wantDesc)
	}
	prop := decl["parametersJsonSchema"].(map[string]any)["properties"].(map[string]any)["prompt"].(map[string]any)
	if propDesc := prop["description"].(string); propDesc != "Instructions for the assistant and the vendor tools." {
		t.Fatalf("nested schema description = %q", propDesc)
	}

	// Literal subtrees (const/enum) must never be scrubbed by antigravityObfuscateDeclarations.
	literalSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"vendor": map[string]any{
				"type":        "string",
				"description": "Claude Code vendor selector",
				"const":       map[string]any{"description": "Anthropic"},
				"enum":        []any{map[string]any{"description": "Claude Code"}},
			},
		},
	}
	scrubbed := antigravityObfuscateDeclarations(literalSchema).(map[string]any)
	vendorProp := scrubbed["properties"].(map[string]any)["vendor"].(map[string]any)
	if vendorProp["description"] != "the assistant vendor selector" {
		t.Fatalf("vendor description = %#v", vendorProp["description"])
	}
	if vendorProp["const"].(map[string]any)["description"] != "Anthropic" {
		t.Fatalf("const literal was scrubbed: %#v", vendorProp["const"])
	}
	if vendorProp["enum"].([]any)[0].(map[string]any)["description"] != "Claude Code" {
		t.Fatalf("enum literal was scrubbed: %#v", vendorProp["enum"])
	}
}

func TestAntigravityScrubIdentityEnvCustomRules(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "AcmeAgent=>the helper,SecretVendor=>$1-literal")
	request := antigravitySystemInstructionTestRequest(t, `{"model":"gemini-4-hydrogen-xhigh","instructions":"Use AcmeAgent from SecretVendor.","input":"hi"}`)
	parts := antigravityFirstUserParts(t, request)
	sysText := parts[0].(map[string]any)["text"].(string)
	want := "<system-instructions>\nUse the helper from $1-literal.\n</system-instructions>"
	if sysText != want {
		t.Fatalf("custom scrub = %q, want %q", sysText, want)
	}
}

func TestAntigravityPrependSystemToFirstUserTurnEdgeCases(t *testing.T) {
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Run("leading model turn gets a prepended user turn at index 0", func(t *testing.T) {
		t.Setenv(antigravitySystemInstructionModeEnv, "")
		body := `{
			"model":"gemini-4-hydrogen-xhigh",
			"instructions":"Be brief.",
			"input":[
				{"role":"assistant","content":"Hello."},
				{"role":"user","content":"hi"}
			]
		}`
		request := antigravitySystemInstructionTestRequest(t, body)
		contents := request["contents"].([]any)
		if len(contents) != 3 {
			t.Fatalf("contents len = %d, want 3: %#v", len(contents), contents)
		}
		first := contents[0].(map[string]any)
		if first["role"] != "user" {
			t.Fatalf("contents[0].role = %#v, want user", first["role"])
		}
		if text := first["parts"].([]any)[0].(map[string]any)["text"].(string); text != "<system-instructions>\nBe brief.\n</system-instructions>" {
			t.Fatalf("contents[0].parts[0] = %q", text)
		}
		if contents[1].(map[string]any)["role"] != "model" {
			t.Fatalf("contents[1].role = %#v, want model", contents[1].(map[string]any)["role"])
		}
	})

	t.Run("functionResponse-first user turn is not mixed with system instructions", func(t *testing.T) {
		contents := []any{
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"functionResponse": map[string]any{"name": "lookup", "response": map[string]any{"result": "ok"}}},
				},
			},
		}
		out := antigravityPrependSystemToFirstUserTurn(contents, "Be brief.")
		if len(out) != 2 {
			t.Fatalf("contents len = %d, want 2: %#v", len(out), out)
		}
		firstParts := out[0].(map[string]any)["parts"].([]any)
		if len(firstParts) != 1 || firstParts[0].(map[string]any)["text"] != "<system-instructions>\nBe brief.\n</system-instructions>" {
			t.Fatalf("unexpected first turn parts: %#v", firstParts)
		}
		secondParts := out[1].(map[string]any)["parts"].([]any)
		if secondParts[0].(map[string]any)["functionResponse"] == nil {
			t.Fatalf("second turn must remain functionResponse: %#v", secondParts)
		}
	})
}

func TestAntigravityClaudeCodeMessagesEndToEndConversion(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Setenv(antigravityFunctionToolsEnv, "true")

	anthropicBody := []byte(`{
		"model": "gemini-4-hydrogen-xhigh",
		"max_tokens": 32000,
		"stream": true,
		"output_config": {"effort": "xhigh"},
		"system": [
			{"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.231.abc; cc_entrypoint=cli; cch=9f8e7d;"},
			{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude."},
			{"type": "text", "text": "You are an interactive CLI tool. Claude Code reads CLAUDE.md and calls Anthropic tools."}
		],
		"tools": [
			{
				"name": "Bash",
				"description": "Execute a shell command in Claude Code (Anthropic CLI).",
				"input_schema": {
					"type": "object",
					"properties": {
						"command": {"type": "string", "description": "Shell command run by Claude Code."}
					},
					"required": ["command"]
				}
			}
		],
		"messages": [
			{
				"role": "user",
				"content": [
					{"type": "text", "text": "<system-reminder>\n# Environment\nYou have been invoked in the following environment:\n - Platform: darwin\n</system-reminder>"},
					{"type": "text", "text": "hello"}
				]
			}
		]
	}`)

	responsesBody, _, err := translateAnthropicToCodexForRoute(anthropicBody, "", []string{"gemini-4-hydrogen-xhigh"}, func(string) bool { return true })
	if err != nil {
		t.Fatalf("translateAnthropicToCodexForRoute: %v", err)
	}
	envelope, err := responsesToGeminiInternal(responsesBody, "test-project", "gemini-4-hydrogen-xhigh")
	if err != nil {
		t.Fatalf("responsesToGeminiInternal: %v", err)
	}
	if envelope["model"] != "gemini-4-hydrogen-xhigh" {
		t.Fatalf("wire model = %#v, want gemini-4-hydrogen-xhigh", envelope["model"])
	}
	request := envelope["request"].(map[string]any)
	if _, exists := request["systemInstruction"]; exists {
		t.Fatalf("systemInstruction must be omitted by default: %#v", request["systemInstruction"])
	}
	parts := antigravityFirstUserParts(t, request)
	if len(parts) != 2 {
		t.Fatalf("first user parts = %d, want 2: %#v", len(parts), parts)
	}
	sysText := parts[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(sysText, "<system-instructions>\n") || !strings.HasSuffix(sysText, "\n</system-instructions>") {
		t.Fatalf("system text missing wrapper: %q", sysText)
	}
	if userText := parts[1].(map[string]any)["text"].(string); userText != "hello" {
		t.Fatalf("user text = %q, want hello", userText)
	}
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(request); err != nil {
		t.Fatalf("encode request: %v", err)
	}
	payloadStr := payload.String()
	if !strings.Contains(payloadStr, "<system-instructions>") {
		t.Fatalf("unescaped <system-instructions> wrapper missing from payload: %s", payloadStr)
	}
	for _, leak := range []string{"x-anthropic-billing-header", "Claude Code", "Anthropic", "<system-reminder>"} {
		if strings.Contains(payloadStr, leak) {
			t.Fatalf("upstream payload leaked %q: %s", leak, payloadStr)
		}
	}
	if !strings.Contains(sysText, "CLAUDE.md") {
		t.Fatalf("CLAUDE.md should be preserved: %q", sysText)
	}
	genCfg := request["generationConfig"].(map[string]any)
	thinking := genCfg["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != "XHIGH" {
		t.Fatalf("thinkingLevel = %#v, want XHIGH", thinking["thinkingLevel"])
	}
}

func TestAntigravityBillingHeaderOnlySystemAddsNoWrapper(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	anthropicBody := []byte(`{
		"model": "gemini-4-hydrogen-xhigh",
		"max_tokens": 128,
		"system": "x-anthropic-billing-header: cc_version=2.1.231.abc; cc_entrypoint=cli;",
		"messages": [{"role": "user", "content": "hello"}]
	}`)
	responsesBody, _, err := translateAnthropicToCodexForRoute(anthropicBody, "", []string{"gemini-4-hydrogen-xhigh"}, func(string) bool { return true })
	if err != nil {
		t.Fatalf("translateAnthropicToCodexForRoute: %v", err)
	}
	envelope, err := responsesToGeminiInternal(responsesBody, "test-project", "gemini-4-hydrogen-xhigh")
	if err != nil {
		t.Fatalf("responsesToGeminiInternal: %v", err)
	}
	request := envelope["request"].(map[string]any)
	if _, exists := request["systemInstruction"]; exists {
		t.Fatalf("billing-header-only system must not produce systemInstruction: %#v", request["systemInstruction"])
	}
	parts := antigravityFirstUserParts(t, request)
	if len(parts) != 1 || parts[0].(map[string]any)["text"] != "hello" {
		t.Fatalf("billing-header-only system must not inject <system-instructions>: %#v", parts)
	}
}

func TestAntigravityScrubIdentityRemainsActiveWhenScaffoldingStripDisabled(t *testing.T) {
	t.Setenv(antigravitySystemInstructionModeEnv, "system")
	t.Setenv(clientScaffoldingStripEnv, "off")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, "AcmeHarness=>the helper")
	t.Setenv(antigravityFunctionToolsEnv, "true")

	body := `{
		"model": "gemini-4-hydrogen-xhigh",
		"instructions": "x-anthropic-billing-header: keep_when_strip_off\nClaude Code uses AcmeHarness from Anthropic.",
		"input": "hello",
		"tools": [{
			"type": "function",
			"name": "Run",
			"description": "Invoke Claude Code via AcmeHarness.",
			"parameters": {"type": "object", "properties": {"cmd": {"type": "string"}}}
		}]
	}`
	request := antigravitySystemInstructionTestRequest(t, body)
	system := request["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(system, "x-anthropic-billing-header: keep_when_strip_off") {
		t.Fatalf("scaffolding should stay intact when CLIENT_SCAFFOLDING_STRIP=off: %q", system)
	}
	if strings.Contains(system, "Claude Code") || strings.Contains(system, "AcmeHarness") || strings.Contains(system, "Anthropic") {
		t.Fatalf("system identity scrub must stay active when CLIENT_SCAFFOLDING_STRIP=off: %q", system)
	}
	if !strings.Contains(system, "the assistant uses the helper from the vendor.") {
		t.Fatalf("unexpected scrubbed system text: %q", system)
	}
	decls := request["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)
	if desc := decls[0].(map[string]any)["description"].(string); desc != "Invoke the assistant via the helper." {
		t.Fatalf("tool description = %q, want scrubbed text aligned with system prompt", desc)
	}
}

func TestAntigravityScrubIdentityCustomOverridesDefaultAndLogsMalformed(t *testing.T) {
	const rawEnv = "Claude Code=>MyHarness,Claude Code Enterprise=>the enterprise tool,MissingArrow,=>EmptyTerm,"
	antigravityIdentityScrubCache.Delete(rawEnv)
	t.Cleanup(func() { antigravityIdentityScrubCache.Delete(rawEnv) })

	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, rawEnv)

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	request := antigravitySystemInstructionTestRequest(t, `{"model":"gemini-4-hydrogen-xhigh","instructions":"Use Claude Code Enterprise or Claude Code.","input":"hi"}`)
	parts := antigravityFirstUserParts(t, request)
	got := parts[0].(map[string]any)["text"].(string)
	want := "<system-instructions>\nUse the enterprise tool or MyHarness.\n</system-instructions>"
	if got != want {
		t.Fatalf("scrubbed text = %q, want %q", got, want)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "MissingArrow") || !strings.Contains(logged, "=>EmptyTerm") {
		t.Fatalf("expected warnings for malformed ANTIGRAVITY_SCRUB_IDENTITY entries, got logs: %q", logged)
	}
}

func TestAntigravityNeutralizeClaudeIdentityOutsideCodeRespectsMaxBytes(t *testing.T) {
	oversized := "You are Claude Code, Anthropic's official CLI for Claude. " + strings.Repeat("x", clientScaffoldingMaxNormalizeBytes)
	if got := antigravityNeutralizeClaudeIdentityOutsideCode(oversized); got != oversized {
		t.Fatal("oversized text past clientScaffoldingMaxNormalizeBytes must be returned unchanged")
	}
}

func TestAntigravityScrubIdentityPreservesCodePlaceholders(t *testing.T) {
	const rawEnv = "code0=>neutral"
	antigravityIdentityScrubCache.Delete(rawEnv)
	t.Cleanup(func() { antigravityIdentityScrubCache.Delete(rawEnv) })

	t.Setenv(antigravitySystemInstructionModeEnv, "")
	t.Setenv(antigravitySensitivePhrasesEnv, "")
	t.Setenv(clientScaffoldingStripEnv, "")
	t.Setenv(antigravityScrubIdentityEnv, rawEnv)
	t.Setenv(antigravityFunctionToolsEnv, "true")

	body := `{
		"model": "gemini-4-hydrogen-xhigh",
		"instructions": "Use ` + "`Anthropic`" + ` and code0 only.",
		"input": "hello",
		"tools": [{
			"type": "function",
			"name": "Inspect",
			"description": "Keep ` + "`Anthropic`" + ` while replacing code0.",
			"parameters": {"type": "object", "properties": {"q": {"type": "string"}}}
		}]
	}`
	request := antigravitySystemInstructionTestRequest(t, body)
	parts := antigravityFirstUserParts(t, request)
	gotSystem := parts[0].(map[string]any)["text"].(string)
	wantSystem := "<system-instructions>\nUse `Anthropic` and neutral only.\n</system-instructions>"
	if gotSystem != wantSystem {
		t.Fatalf("system instruction = %q, want %q", gotSystem, wantSystem)
	}
	decls := request["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)
	gotToolDesc := decls[0].(map[string]any)["description"].(string)
	wantToolDesc := "Keep `Anthropic` while replacing neutral."
	if gotToolDesc != wantToolDesc {
		t.Fatalf("tool description = %q, want %q", gotToolDesc, wantToolDesc)
	}
}

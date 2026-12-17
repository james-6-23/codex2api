package database

import "encoding/json"

// CodexWSFallbackSettings applies to Codex transport only. Durations are in
// seconds. The session cache itself is per process and is never persisted.
type CodexWSFallbackSettings struct {
	Enabled           bool `json:"codex_ws_fallback_enabled"`
	CooldownSeconds   int  `json:"codex_ws_fallback_cooldown_seconds"`
	RespectRetryAfter bool `json:"codex_ws_fallback_respect_retry_after"`
	SessionOn426      bool `json:"codex_ws_fallback_session_on_426"`
}

func DefaultCodexWSFallbackSettings() CodexWSFallbackSettings {
	return CodexWSFallbackSettings{Enabled: true, CooldownSeconds: 300, RespectRetryAfter: true, SessionOn426: true}
}

func (s CodexWSFallbackSettings) Valid() bool {
	return s.CooldownSeconds >= 1 && s.CooldownSeconds <= 86400
}

func ParseCodexWSFallbackSettings(raw string) CodexWSFallbackSettings {
	s := DefaultCodexWSFallbackSettings()
	if raw != "" && (json.Unmarshal([]byte(raw), &s) != nil || !s.Valid()) {
		return DefaultCodexWSFallbackSettings()
	}
	return s
}

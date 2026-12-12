package database

import (
	"encoding/json"
	"errors"
	"strings"
)

// PersistentSettings controls long Responses turns independently of ordinary requests.
type PersistentSettings struct {
	PersistentFirstTokenTimeoutSec int  `json:"persistent_first_token_timeout_seconds"`
	PersistentSilenceExempt        bool `json:"persistent_silence_exempt"`
	BackgroundResponsesEnabled     bool `json:"background_responses_enabled"`
	ResponseBindingTTLHours        int  `json:"response_binding_ttl_hours"`
}

func DefaultPersistentSettings() PersistentSettings {
	return PersistentSettings{PersistentFirstTokenTimeoutSec: 600, PersistentSilenceExempt: true, ResponseBindingTTLHours: 25}
}

func ParsePersistentSettings(raw string) PersistentSettings {
	s, err := decodePersistentSettings(raw)
	if err != nil {
		return DefaultPersistentSettings()
	}
	return s
}

// Reads tolerate legacy or malformed settings. Writes must distinguish invalid
// input from the empty string used to preserve the current value on upsert.
func decodePersistentSettings(raw string) (PersistentSettings, error) {
	s := DefaultPersistentSettings()
	if raw == "" {
		return s, nil
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") || json.Unmarshal([]byte(raw), &s) != nil || !s.Valid() {
		return PersistentSettings{}, errors.New("invalid persistent_settings object or value")
	}
	return s, nil
}

func (s PersistentSettings) Valid() bool {
	return s.PersistentFirstTokenTimeoutSec >= 0 && s.PersistentFirstTokenTimeoutSec <= 86400 && s.ResponseBindingTTLHours >= 25 && s.ResponseBindingTTLHours <= 168
}

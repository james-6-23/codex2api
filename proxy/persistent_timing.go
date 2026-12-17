package proxy

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/codex2api/proxy/internal/jsonbody"
	"github.com/tidwall/gjson"
)

// The public object is provider-extensible. Only Astra interprets CLI
// "disabled" as persistent. Never grant an exemption based on a prompt,
// arbitrary metadata, a clock tool alone, or a scalar "persistent" effort.
func publicPersistentResponsesRequest(body []byte) bool {
	if !bytes.Contains(body, []byte("persistent")) && !bytes.Contains(body, []byte(`\u`)) {
		return false
	}
	fields, ok := jsonbody.TopLevel(body, "reasoning", "input")
	if !ok {
		return false
	}
	mode, _ := activeResponsesReasoningMode(fields[0], fields[1], func(reasoning gjson.Result) (string, error) {
		if reasoning.Get("experimental.persistent").IsObject() {
			return "persistent", nil
		}
		effort := strings.ToLower(strings.TrimSpace(reasoning.Get("effort").String()))
		if isGPT63FixedReasoningEffort(effort) || effort == "none" || effort == "minimal" {
			return effort, nil
		}
		return "", nil
	})
	return mode == "persistent"
}

// Use the resolved model and the current turn's last effective update.
func isPersistentResponsesRequest(body []byte) bool {
	if !isGPT63AstraModel(jsonbody.GetView(body, "model").String()) {
		return publicPersistentResponsesRequest(body)
	}
	fields, ok := jsonbody.TopLevel(body, "reasoning", "input")
	if !ok {
		return false
	}
	mode, err := astraActiveReasoningMode(fields[0], fields[1])
	return err == nil && mode == "persistent"
}

type responsesTurnModeKey struct{}

type responsesTurnMode struct {
	resolved      bool
	effort        string
	headerWait    time.Duration
	silenceExempt bool
}

func responsesTurnFromContext(ctx context.Context) responsesTurnMode {
	if ctx == nil {
		return responsesTurnMode{}
	}
	turn, _ := ctx.Value(responsesTurnModeKey{}).(responsesTurnMode)
	return turn
}

func withResponsesTurnMode(ctx context.Context, mode string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	turn := responsesTurnMode{resolved: true}
	if mode == "persistent" {
		settings := CurrentRuntimeSettings()
		guard, _ := ctx.Value(firstTokenGuardKey{}).(*firstTokenTimeoutGuard)
		wait := time.Duration(settings.PersistentFirstTokenTimeoutSec) * time.Second
		guard.extendTo(wait)
		turn.headerWait = max(wait, guard.duration())
		turn.silenceExempt = settings.PersistentSilenceExempt
	} else if ctx.Value(responsesTurnModeKey{}) == nil && upstreamTraceFromContext(ctx) == nil {
		return ctx
	}
	// Mode can alias a large request buffer. Store only the short value on
	// this outbound attempt. Neither the connection nor its pool owns it.
	turn.effort = strings.Clone(mode)
	return context.WithValue(ctx, responsesTurnModeKey{}, turn)
}

// IsPersistentResponsesTurn reports the resolved mode of this outbound
// request, after per-account mapping, replay and payload rules.
func IsPersistentResponsesTurn(ctx context.Context) bool {
	return responsesTurnFromContext(ctx).effort == "persistent"
}

// ResponsesTurnSilenceExempt returns the setting captured at dispatch.
// Only the business-frame silence limit is affected, never transport probes.
func ResponsesTurnSilenceExempt(ctx context.Context) bool {
	return responsesTurnFromContext(ctx).silenceExempt
}

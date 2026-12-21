package proxy

import (
	"slices"
	"testing"
)

func TestAntigravityRoleBackingsOfDiscoveredFamiliesAreHidden(t *testing.T) {
	raw := []string{
		"gemini-helium-high", "gemini-helium-low", "gemini-helium-medium", "gemini-helium-xhigh",
		"gemini-helium-tiered-high", "gemini-helium-tiered-xhigh", "gemini-helium-sonar",
		"gemini-future-tiered-high", "gemini-helium-tieredness",
	}
	want := []string{
		"gemini-future-tiered-high", "gemini-helium-high", "gemini-helium-low",
		"gemini-helium-medium", "gemini-helium-tieredness", "gemini-helium-xhigh",
	}
	for name, project := range map[string]func([]string) []string{
		"published": AntigravityPublishedModelIDs, "admin": AntigravityAdminModelIDs,
	} {
		if got := project(raw); !slices.Equal(got, want) {
			t.Errorf("%s models = %v, want %v", name, got, want)
		}
	}
}

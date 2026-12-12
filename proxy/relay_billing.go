package proxy

import "github.com/codex2api/auth"

// Sample the opt-in at dispatch. A retry or a live account edit must not
// change the price of an already dispatched Fast turn.
func relayBillingTier(account *auth.Account, outbound []byte) string {
	if !account.IgnoreDefaultTierDowngrade() {
		return ""
	}
	tier := normalizeBillingServiceTier(extractServiceTier(outbound))
	if tier == "priority" || tier == "ultrafast" {
		return tier
	}
	return ""
}

func resolveRelayUsageTiers(actual, requested, outbound string) usageServiceTiers {
	tiers := resolveUsageServiceTiers(actual, requested)
	// Never replace the displayed or observed tier. An explicit Flex response
	// still goes through the existing global policy.
	if tiers.ActualServiceTier == "default" && outbound != "" && outbound == normalizeBillingServiceTier(requested) {
		tiers.BillingServiceTier = outbound
	}
	return tiers
}

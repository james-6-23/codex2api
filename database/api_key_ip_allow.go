package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

const maxAPIKeyIPAllow = 128

// APIKeyIPAllowInput distinguishes omitted, cleared and malformed lists on
// JSON input. Validate individual rules separately with NormalizeAPIKeyIPAllow.
type APIKeyIPAllowInput []string

func (in *APIKeyIPAllowInput) UnmarshalJSON(data []byte) error {
	var rules []string
	if *in != nil || json.Unmarshal(data, &rules) != nil || rules == nil {
		return errors.New("limits.ip_allow 必须是 IP 或 CIDR 字符串数组，且只能指定一次")
	}
	*in = rules
	return nil
}

// parseAPIKeyIPRule represents individual hosts as full-length prefixes so
// matching and deduplication use the same address family and mask.
func parseAPIKeyIPRule(raw string) (netip.Prefix, bool) {
	value := strings.TrimSpace(raw)
	if !strings.Contains(value, "/") {
		addr, err := netip.ParseAddr(value)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, false
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), true
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return netip.Prefix{}, false
	}
	if prefix.Addr().Is4In6() {
		// Only networks inside ::ffff:0:0/96 have an IPv4 equivalent.
		if prefix.Bits() < 96 {
			return netip.Prefix{}, false
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), true
}

// NormalizeAPIKeyIPAllow preserves nil (omitted on update) versus [] (clear).
// Reject the entire list on an invalid entry so it can never become unrestricted.
func NormalizeAPIKeyIPAllow(input []string) ([]string, error) {
	if len(input) == 0 {
		return input, nil
	}
	if len(input) > maxAPIKeyIPAllow {
		return nil, fmt.Errorf("来源 IP 白名单最多允许 %d 条规则。", maxAPIKeyIPAllow)
	}
	out := make([]string, 0, len(input))
	seen := make(map[netip.Prefix]bool, len(input))
	for i, raw := range input {
		prefix, ok := parseAPIKeyIPRule(raw)
		if !ok {
			return nil, fmt.Errorf("来源 IP 白名单第 %d 条规则无效，请填写 IPv4 地址、IPv6 地址或 CIDR 网段。", i+1)
		}
		if seen[prefix] {
			continue
		}
		seen[prefix] = true
		if prefix.IsSingleIP() {
			out = append(out, prefix.Addr().String())
		} else {
			out = append(out, prefix.String())
		}
	}
	return out, nil
}

// AllowsIP checks a resolved client IP. Even after a match, reject malformed
// entries in a cached or manually edited policy. Never mutate shared limits.
func (l APIKeyLimits) AllowsIP(ip string) bool {
	if len(l.IPAllow) == 0 {
		return true
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil || addr.Zone() != "" || len(l.IPAllow) > maxAPIKeyIPAllow {
		return false
	}
	addr = addr.Unmap()
	matched := false
	for _, raw := range l.IPAllow {
		prefix, ok := parseAPIKeyIPRule(raw)
		if !ok {
			return false
		}
		matched = matched || prefix.Contains(addr)
	}
	return matched
}

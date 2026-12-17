package database

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestNormalizeAPIKeyIPAllow(t *testing.T) {
	for _, input := range [][]string{nil, {}} {
		if got, err := NormalizeAPIKeyIPAllow(input); err != nil || (got == nil) != (input == nil) {
			t.Fatalf("omission and clear must stay distinct: %#v -> %#v, %v", input, got, err)
		}
	}
	input := []string{
		" 192.0.2.8 ", "::ffff:192.0.2.8", "192.0.2.8/32", "::FFFF:C000:0208/128",
		"::ffff:198.51.100.24/120", "198.51.100.1/24",
		"2001:0DB8:0001::1/48", " 2001:db8::ABCD ", "2001:db8::abcd/128",
	}
	original := slices.Clone(input)
	got, err := NormalizeAPIKeyIPAllow(input)
	want := []string{"192.0.2.8", "198.51.100.0/24", "2001:db8:1::/48", "2001:db8::abcd"}
	if err != nil || !slices.Equal(got, want) || !slices.Equal(input, original) {
		t.Fatalf("normalized %v, input %v, err %v", got, input, err)
	}
	for _, invalid := range []string{"", "  ", "*", "localhost", "192.0.2.1:80", "192.0.2.1/33", "2001:db8::1/129", "fe80::1%en0", "fe80::1%en0/64", "::ffff:192.0.2.8/95"} {
		list := []string{"192.0.2.8", invalid}
		if _, err := NormalizeAPIKeyIPAllow(list); err == nil || (APIKeyLimits{IPAllow: list}).AllowsIP("192.0.2.8") {
			t.Errorf("accepted malformed policy containing %q", invalid)
		}
	}
	full := slices.Repeat([]string{"192.0.2.8"}, 128)
	if _, err := NormalizeAPIKeyIPAllow(full); err != nil {
		t.Fatal(err)
	}
	oversized := append(full, "192.0.2.8")
	if _, err := NormalizeAPIKeyIPAllow(oversized); err == nil || (APIKeyLimits{IPAllow: oversized}).AllowsIP("192.0.2.8") {
		t.Fatal("must reject more than 128 entries before deduplication")
	}
}

func TestAPIKeyLimitsAllowsIP(t *testing.T) {
	limits := APIKeyLimits{IPAllow: []string{"192.0.2.1", "::ffff:198.51.100.128/121", "2001:db8:1::123/48", "2001:db8::1"}}
	if limits.IsZero() || !(&APIKeyRow{Enabled: true, Limits: limits}).HasAccessConstraints() {
		t.Fatal("IP restrictions must survive the auth cache fast path")
	}
	for _, ip := range []string{"192.0.2.1", "::ffff:192.0.2.1", "198.51.100.128", "::ffff:198.51.100.255", "2001:db8:1::", "2001:db8:1:ffff::1", "2001:DB8::1"} {
		if !limits.AllowsIP(ip) {
			t.Errorf("denied matching IP %q", ip)
		}
	}
	for _, ip := range []string{"", "unknown", "192.0.2.2", "198.51.100.127", "192.0.2.1:443", "2001:db8:2::", "2001:db8::1%zone", "192.0.2.1, 203.0.113.1"} {
		if limits.AllowsIP(ip) || !(APIKeyLimits{}).AllowsIP(ip) {
			t.Errorf("unexpected decision for %q", ip)
		}
	}
	if (APIKeyLimits{IPAllow: []string{"::/0"}}).AllowsIP("::ffff:192.0.2.1") {
		t.Fatal("IPv6 wildcard accepted an IPv4 client")
	}
}

func TestAPIKeyIPAllowMalformedStorage(t *testing.T) {
	for _, raw := range []string{`{"ip_allow":`, `{"ip_allow":null}`, `{"ip_allow":"192.0.2.1"}`,
		`{"ip_allow":["203.0.113.1"],"ip_allow":[]}`, `{"ip_allow":[],"IP_ALLOW":["192.0.2.1"]}`,
		`{"ip_allow":["192.0.2.1",null]}`, `{"ip_allow":["192.0.2.1","bad"]}`, `{"rpm":"bad","ip_allow":["192.0.2.1"]}`} {
		limits := decodeAPIKeyLimits(raw)
		if limits.IsZero() || limits.AllowsIP("192.0.2.1") {
			t.Errorf("malformed stored rules failed open: %s", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"rpm":7}`, `{"ip_allow":[]}`} {
		if !decodeAPIKeyLimits(raw).AllowsIP("192.0.2.1") {
			t.Errorf("legacy or unrestricted key rejected: %s", raw)
		}
	}
}

func TestAPIKeyIPAllowPersistence(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "ip-allow.db")
			if driver == "postgres" {
				dsn = os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires isolated PostgreSQL")
				}
			}
			db, err := New(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := t.Context()
			key := fmt.Sprintf("sk-ip-allow-test-%d", time.Now().UnixNano())
			if _, err := db.InsertAPIKeyWithOptions(ctx, APIKeyInput{Key: key, Limits: APIKeyLimits{IPAllow: []string{"bad"}}}); err == nil {
				t.Fatal("invalid IP accepted on insert")
			}
			id, err := db.InsertAPIKeyWithOptions(ctx, APIKeyInput{Key: key, Limits: APIKeyLimits{IPAllow: []string{" ::ffff:192.0.2.20/120 ", "192.0.2.1/24"}}})
			if err != nil {
				t.Fatal(err)
			}
			defer db.DeleteAPIKey(ctx, id)
			check := func(rpm int, want ...string) {
				t.Helper()
				row, err := db.GetAPIKeyByValue(ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				if row.Limits.RPM != rpm || !slices.Equal(row.Limits.IPAllow, want) {
					t.Fatalf("rpm=%d ip_allow=%v, want %d %v", row.Limits.RPM, row.Limits.IPAllow, rpm, want)
				}
			}
			check(0, "192.0.2.0/24")
			if err := db.UpdateAPIKey(ctx, id, APIKeyUpdate{LimitsSet: true, Limits: APIKeyLimits{RPM: 10}}); err != nil {
				t.Fatal(err)
			}
			check(10, "192.0.2.0/24")
			for _, bad := range []APIKeyLimits{{IPAllow: []string{""}}, {CostLimit7d: math.NaN()}} {
				if err := db.UpdateAPIKeyLimits(ctx, id, bad); err == nil {
					t.Fatal("accepted invalid limits")
				}
				check(10, "192.0.2.0/24")
			}
			if err := db.UpdateAPIKeyLimits(ctx, id, APIKeyLimits{
				AllowLive: true, RPM: 30, ModelAllow: []string{"gpt-6*"},
				ModelRequestLimits: []APIKeyModelRequestLimit{{Model: "gpt-6*", MaxRequests: 8}},
			}); err != nil {
				t.Fatal(err)
			}
			before, err := db.GetAPIKeyByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			for _, rules := range [][]string{{"203.0.113.2"}, {}} {
				update := APIKeyUpdate{LimitsSet: true, IPAllowOnly: true, Limits: APIKeyLimits{IPAllow: rules}}
				if err := db.UpdateAPIKey(ctx, id, update); err != nil {
					t.Fatal(err)
				}
				check(30, rules...)
				after, err := db.GetAPIKeyByID(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				before.Limits.IPAllow = after.Limits.IPAllow
				if !reflect.DeepEqual(before.Limits, after.Limits) {
					t.Fatal("IP-only update changed existing limits")
				}
			}
			if err := db.UpdateAPIKeyLimits(ctx, id, APIKeyLimits{IPAllow: []string{"2001:DB8::9/64"}}); err != nil {
				t.Fatal(err)
			}
			check(0, "2001:db8::/64")
			if err := db.UpdateAPIKeyLimits(ctx, id, APIKeyLimits{}); err != nil {
				t.Fatal(err)
			}
			check(0, "2001:db8::/64")
			if err := db.UpdateAPIKey(ctx, id, APIKeyUpdate{LimitsSet: true, Limits: APIKeyLimits{IPAllow: []string{}}}); err != nil {
				t.Fatal(err)
			}
			check(0)
		})
	}
}
